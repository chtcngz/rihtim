package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

// lab makes trouble on demand, each kind for one of Rıhtım's screens, and ends it by itself.
type lab struct {
	db  *pgxpool.Pool
	rdb *redis.Client

	mu      sync.Mutex
	running map[string]time.Time // until when
	held    [][]byte
}

type scenario struct {
	name    string
	seconds int
	run     func(l *lab, ctx context.Context) error
}

var scenarios = []scenario{
	{"slow-query", 30, (*lab).slowQuery},
	{"lock", 30, (*lab).lock},
	{"connections", 60, (*lab).connections},
	{"errors", 20, (*lab).errors},
	{"log-burst", 10, (*lab).logBurst},
	{"cpu", 30, (*lab).cpu},
	{"memory", 60, (*lab).memory},
	{"crash", 1, (*lab).crash},
}

func runLab(ctx context.Context) error {
	db, err := openDB(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	l := &lab{db: db, rdb: openRedis(), running: map[string]time.Time{}}
	defer l.rdb.Close()
	go l.tidy(ctx)
	server := &http.Server{Addr: ":" + env("PORT", "8083"), Handler: l.routes(ctx), ReadHeaderTimeout: 5 * time.Second}
	go func() {
		<-ctx.Done()
		_ = server.Close()
	}()
	slog.Info("lab is ready", "address", server.Addr)
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (l *lab) routes(ctx context.Context) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, http.StatusOK, map[string]string{"status": "UP"})
	})
	mux.HandleFunc("GET /state", func(w http.ResponseWriter, r *http.Request) {
		answer(w, http.StatusOK, map[string]any{"ordersPerMinute": rate(r.Context(), l.rdb), "running": l.active()})
	})
	mux.HandleFunc("PUT /rate", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			OrdersPerMinute int `json:"ordersPerMinute"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			answer(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		n := clampRate(in.OrdersPerMinute)
		if err := l.rdb.Set(r.Context(), rateKey, n, 0).Err(); err != nil {
			answer(w, http.StatusServiceUnavailable, map[string]string{"error": err.Error()})
			return
		}
		slog.Info("orders a minute", "rate", n)
		answer(w, http.StatusOK, map[string]int{"ordersPerMinute": n})
	})
	mux.HandleFunc("POST /scenarios/{name}", func(w http.ResponseWriter, r *http.Request) {
		s, ok := find(r.PathValue("name"))
		if !ok {
			answer(w, http.StatusNotFound, map[string]string{"error": "no such scenario"})
			return
		}
		if !l.start(ctx, s) {
			answer(w, http.StatusConflict, map[string]string{"error": "it is running already"})
			return
		}
		answer(w, http.StatusAccepted, map[string]any{"name": s.name, "seconds": s.seconds})
	})
	mux.HandleFunc("GET /slow", func(w http.ResponseWriter, r *http.Request) {
		ms, _ := strconv.Atoi(r.URL.Query().Get("ms"))
		ms = min(max(ms, 0), 15000)
		sleep(r.Context(), time.Duration(ms)*time.Millisecond)
		w.Header().Set("Server-Timing", fmt.Sprintf("db;dur=%d", ms))
		answer(w, http.StatusOK, map[string]int{"ms": ms})
	})
	mux.HandleFunc("GET /fail", func(w http.ResponseWriter, _ *http.Request) {
		slog.Error("the lab was asked to fail")
		answer(w, http.StatusInternalServerError, map[string]string{"error": "asked for"})
	})
	return mux
}

func answer(w http.ResponseWriter, code int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(body)
}

func find(name string) (scenario, bool) {
	for _, s := range scenarios {
		if s.name == name {
			return s, true
		}
	}
	return scenario{}, false
}

// start runs a scenario in the background; false when it runs already.
func (l *lab) start(ctx context.Context, s scenario) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, ok := l.running[s.name]; ok {
		return false
	}
	length := time.Duration(s.seconds) * time.Second
	l.running[s.name] = time.Now().Add(length)
	slog.Warn("scenario begins", "scenario", s.name, "seconds", s.seconds)
	go func() {
		ctx, cancel := context.WithTimeout(ctx, length)
		defer cancel()
		err := s.run(l, ctx)
		if err != nil && ctx.Err() == nil {
			slog.Error("scenario failed", "scenario", s.name, "error", err)
		}
		slog.Info("scenario is over", "scenario", s.name)
		l.mu.Lock()
		delete(l.running, s.name)
		l.mu.Unlock()
	}()
	return true
}

// active is each running scenario with the seconds it has left.
func (l *lab) active() map[string]int {
	l.mu.Lock()
	defer l.mu.Unlock()
	left := map[string]int{}
	for name, until := range l.running {
		left[name] = max(0, int(time.Until(until).Seconds()))
	}
	return left
}

// slowQuery reads the whole request log for a customer, over and over: the column has no index.
func (l *lab) slowQuery(ctx context.Context) error {
	for ctx.Err() == nil {
		if _, err := l.db.Exec(ctx, `SELECT path, count(*), avg(duration_ms) FROM logs.request_log
			WHERE customer_id % 7 = 3 AND user_agent LIKE '%Windows%' GROUP BY path ORDER BY 2 DESC LIMIT 20`); err != nil {
			return err
		}
		if _, err := l.db.Exec(ctx, "SELECT pg_sleep(3)"); err != nil {
			return err
		}
	}
	return nil
}

// lock keeps a product's row locked while a second connection waits for it.
func (l *lab) lock(ctx context.Context) error {
	tx, err := l.db.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(context.WithoutCancel(ctx))
	const update = "UPDATE products SET stock = stock WHERE id = 1"
	if _, err := tx.Exec(ctx, update); err != nil {
		return err
	}
	_, err = l.db.Exec(ctx, update) // waits until ctx ends
	return err
}

// connections opens twenty transactions and leaves them idle.
func (l *lab) connections(ctx context.Context) error {
	config := l.db.Config()
	config.MaxConns = 20
	pool, err := pgxpool.NewWithConfig(ctx, config)
	if err != nil {
		return err
	}
	defer pool.Close()
	for range 20 {
		tx, err := pool.Begin(ctx)
		if err != nil {
			return err
		}
		defer tx.Rollback(context.WithoutCancel(ctx))
		if _, err := tx.Exec(ctx, "SELECT count(*) FROM products"); err != nil {
			return err
		}
	}
	<-ctx.Done()
	return nil
}

// errors writes stack traces of a few kinds, as a Java service would.
func (l *lab) errors(ctx context.Context) error {
	for n := 1; ; n++ {
		what := pick("java.lang.NullPointerException: Cannot invoke \"Customer.getName()\"", "java.net.SocketTimeoutException: Read timed out",
			"org.postgresql.util.PSQLException: FATAL: too many connections")
		fmt.Printf("%s ERROR [exec-%d] c.e.shop.OrderService : order %d failed\n%s\n\tat com.example.shop.OrderService.place(OrderService.java:%d)\n"+
			"\tat com.example.shop.OrderController.create(OrderController.java:41)\n\tat java.base/java.lang.Thread.run(Thread.java:1583)\n",
			now(), n%8, n, what, 40+n%5)
		if !sleep(ctx, 500*time.Millisecond) {
			return nil
		}
	}
}

// logBurst writes 100,000 lines, one of them to be found by the log search.
func (l *lab) logBurst(ctx context.Context) error {
	for n := 1; n <= 100_000 && ctx.Err() == nil; n++ {
		if n == 50_000 {
			fmt.Println(now(), "WARN  the needle in the haystack: IGNE-50000")
			continue
		}
		fmt.Println(now(), "INFO  burst line", n)
	}
	return nil
}

func (l *lab) cpu(ctx context.Context) error {
	for x := 1.0; ctx.Err() == nil; {
		for range 1_000_000 {
			x = x*1.0000001 + 1
		}
	}
	return nil
}

func (l *lab) memory(ctx context.Context) error {
	for range 30 {
		block := make([]byte, 10*mb)
		for i := 0; i < len(block); i += 4096 {
			block[i] = 1 // touched, or the memory is not really taken
		}
		l.held = append(l.held, block)
		if !sleep(ctx, time.Second) {
			break
		}
	}
	<-ctx.Done()
	l.held = nil
	return nil
}

func (l *lab) crash(ctx context.Context) error {
	sleep(ctx, 300*time.Millisecond) // the answer goes out first
	slog.Error("the lab was asked to crash")
	os.Exit(1)
	return nil
}

// tidy keeps the shop's own tables from growing without end, and the daily sales up to date.
func (l *lab) tidy(ctx context.Context) {
	orders, events := envInt("KEEP_ORDERS", 200_000), envInt("KEEP_EVENTS", 1_000_000)
	for n := 0; sleep(ctx, time.Minute); n++ {
		// What hangs on an order (items, payments, shipments) goes with it.
		for _, t := range []struct {
			sql  string
			keep int
		}{
			{"DELETE FROM orders WHERE id IN (SELECT id FROM orders WHERE id <= (SELECT id FROM orders ORDER BY id DESC OFFSET $1 LIMIT 1) ORDER BY id LIMIT 5000)", orders},
			{"DELETE FROM analytics.events WHERE id IN (SELECT id FROM analytics.events WHERE id <= (SELECT max(id) FROM analytics.events) - $1 LIMIT 20000)", events},
		} {
			tag, err := l.db.Exec(ctx, t.sql, t.keep)
			if err != nil && ctx.Err() == nil {
				slog.Error("old rows are not dropped", "error", err)
			} else if tag.RowsAffected() > 0 {
				slog.Info("old rows are dropped", "rows", tag.RowsAffected(), "kept", t.keep)
			}
		}
		if n%5 == 0 {
			if _, err := l.db.Exec(ctx, "REFRESH MATERIALIZED VIEW CONCURRENTLY analytics.daily_sales"); err != nil && ctx.Err() == nil {
				slog.Error("daily sales are not refreshed", "error", err)
			}
		}
	}
}
