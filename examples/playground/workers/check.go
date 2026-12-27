package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
)

// runCheck waits until every store grows and every page answers, and says which does not:
// docker compose run --rm lab check
func runCheck(ctx context.Context) error {
	db, err := openDB(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	rdb := openRedis()
	defer rdb.Close()
	kafka, err := openKafka()
	if err != nil {
		return err
	}
	defer kafka.Close()
	admin := kadm.NewClient(kafka)
	nc, js, err := openNATS()
	if err != nil {
		return err
	}
	defer nc.Close()

	measures := map[string]func() (int64, error){}
	for name, sql := range map[string]string{
		"orders":      "SELECT max(id) FROM orders",
		"payments":    "SELECT count(*) FROM payments WHERE paid_at > now() - interval '1 hour'",
		"shipments":   "SELECT max(id) FROM shipments",
		"events":      "SELECT max(id) FROM analytics.events",
		"request_log": "SELECT coalesce(max(id), 0) FROM logs.request_log",
		"app_log":     "SELECT coalesce(max(id), 0) FROM logs.app_log",
		"audit_log":   "SELECT coalesce(max(id), 0) FROM logs.audit_log",
	} {
		measures["postgres "+name] = func() (n int64, err error) {
			err = db.QueryRow(ctx, sql).Scan(&n)
			return n, err
		}
	}
	measures["redis views"] = func() (int64, error) { return rdb.Get(ctx, "views:total").Int64() }
	for _, t := range []string{"orders", "payments", "page-views", "inventory"} {
		measures["kafka "+t] = func() (int64, error) {
			ends, err := admin.ListEndOffsets(ctx, t)
			var n int64
			ends.Each(func(o kadm.ListedOffset) { n += o.Offset })
			return n, err
		}
	}
	for _, s := range streams {
		measures["nats "+s.Name] = func() (int64, error) {
			stream, err := js.Stream(ctx, s.Name)
			if err != nil {
				return 0, err
			}
			return int64(stream.CachedInfo().State.LastSeq), nil
		}
	}
	gateway := env("GATEWAY_URL", "http://localhost:8180")
	for _, path := range []string{"/", "/api/catalog/products", "/api/orders", "/api/lab/state", "/mail/"} {
		measures["page "+path] = func() (int64, error) {
			res, err := http.Get(gateway + path)
			if err != nil {
				return 0, err
			}
			res.Body.Close()
			if res.StatusCode != http.StatusOK {
				return 0, fmt.Errorf("status %d", res.StatusCode)
			}
			return time.Now().UnixNano(), nil // an answer is all that is asked for
		}
	}
	return grow(ctx, measures, 2*time.Minute, 2*time.Second)
}

// grow is nil once every measure has gone up, and names those that have not within the limit.
func grow(ctx context.Context, measures map[string]func() (int64, error), limit, every time.Duration) error {
	first := map[string]int64{}
	waiting := map[string]string{}
	for name := range measures {
		waiting[name] = "not read yet"
	}
	for end := time.Now().Add(limit); ; {
		for name := range waiting {
			n, err := measures[name]()
			before, seen := first[name]
			switch {
			case err != nil:
				waiting[name] = err.Error()
			case !seen:
				first[name] = n
				waiting[name] = fmt.Sprintf("stays at %d", n)
			case n > before:
				slog.Info("grows", "what", name, "from", before, "to", n)
				delete(waiting, name)
			}
		}
		if len(waiting) == 0 {
			return nil
		}
		if time.Now().After(end) || !sleep(ctx, every) {
			return fmt.Errorf("these do not grow: %v", waiting)
		}
	}
}
