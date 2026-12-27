package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"strconv"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/twmb/franz-go/pkg/kgo"
)

const (
	rateKey   = "lab:orders-per-minute"
	viewsEach = 8 // page views an order
)

type pageView struct {
	Page     string `json:"page"`
	Customer int    `json:"customer"`
	Device   string `json:"device"`
	Ms       int    `json:"ms"`
	At       string `json:"at"`
}

// rate is what the lab page set, or ORDERS_PER_MINUTE. 0 pauses the traffic.
func rate(ctx context.Context, rdb *redis.Client) int {
	n, err := rdb.Get(ctx, rateKey).Int()
	if err != nil {
		return envInt("ORDERS_PER_MINUTE", 30)
	}
	return clampRate(n)
}

func clampRate(n int) int { return min(max(n, 0), 1200) }

// runTraffic is the shop's customers: they look at products and order some, all through the gateway.
func runTraffic(ctx context.Context) error {
	rdb := openRedis()
	defer rdb.Close()
	kafka, err := openKafka()
	if err != nil {
		return err
	}
	defer kafka.Close()
	nc, js, err := openNATS()
	if err != nil {
		return err
	}
	defer nc.Close()
	go func() {
		for sleep(ctx, 2*time.Second) {
			city := pick("istanbul", "ankara", "izmir", "berlin")
			data := fmt.Sprintf(`{"city":%q,"celsius":%.1f,"at":%q}`, city, 14+rand.Float64()*12, now())
			if _, err := js.Publish(ctx, "depot.temperature."+city, []byte(data)); err != nil && ctx.Err() == nil {
				slog.Warn("temperature is not sent", "error", err)
			}
		}
	}()
	shop := &shopClient{base: env("GATEWAY_URL", "http://localhost:8180"), http: &http.Client{Timeout: 10 * time.Second}}
	for {
		perMinute := rate(ctx, rdb)
		if perMinute == 0 {
			if !sleep(ctx, 2*time.Second) {
				return nil
			}
			continue
		}
		start := time.Now()
		customer := 1 + rand.IntN(20000)
		for range viewsEach {
			view, _ := json.Marshal(pageView{Page: pick("/", "/search", "/cart", "/product/"+strconv.Itoa(1+rand.IntN(2000))),
				Customer: customer, Device: pick("mobile", "desktop", "tablet"), Ms: int(rand.ExpFloat64() * 300), At: now()})
			if rand.IntN(400) == 0 {
				view = view[:len(view)/2] // cut short: analytics puts it on the dead-letter topic
			}
			kafka.Produce(ctx, &kgo.Record{Topic: "page-views", Key: []byte("customer-" + strconv.Itoa(customer)), Value: view,
				Headers: []kgo.RecordHeader{{Key: "source", Value: []byte(pick("web", "mobile-app"))}}},
				func(_ *kgo.Record, err error) {
					if err != nil && ctx.Err() == nil {
						slog.Warn("page view is not sent", "error", err)
					}
				})
		}
		shop.visit(ctx, customer)
		if !sleep(ctx, max(0, time.Minute/time.Duration(perMinute)-time.Since(start))) {
			return nil
		}
	}
}

type shopClient struct {
	base string
	http *http.Client
}

// visit looks at a few products and orders them; now and then it asks for one that is not there.
func (s *shopClient) visit(ctx context.Context, customer int) {
	type item struct {
		ProductID int `json:"productId"`
		Quantity  int `json:"quantity"`
	}
	var items []item
	for range 1 + rand.IntN(3) {
		id := 1 + rand.IntN(2000)
		if rand.IntN(50) == 0 {
			id += 1_000_000
		}
		if s.call(ctx, "GET", fmt.Sprintf("/api/catalog/products/%d", id), nil) == http.StatusOK {
			items = append(items, item{id, 1 + rand.IntN(4)})
		}
	}
	if len(items) == 0 {
		return
	}
	var note any
	if rand.IntN(8) == 0 {
		note = pick("Kapıcıya bırakın", "Hediye paketi olsun", "Leave it at the door")
	}
	s.call(ctx, "POST", "/api/orders", map[string]any{"customerId": customer, "note": note, "items": items})
}

func (s *shopClient) call(ctx context.Context, method, path string, body any) int {
	var payload io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		payload = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, s.base+path, payload)
	if err != nil {
		slog.Error("bad request", "error", err)
		return 0
	}
	req.Header.Set("Content-Type", "application/json")
	start := time.Now()
	res, err := s.http.Do(req)
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("no answer", "method", method, "path", path, "error", err)
		}
		return 0
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, res.Body)
	level := slog.LevelInfo
	if res.StatusCode >= 500 {
		level = slog.LevelError
	} else if res.StatusCode >= 400 {
		level = slog.LevelWarn
	}
	slog.Log(ctx, level, "request", "method", method, "path", path, "status", res.StatusCode, "ms", time.Since(start).Milliseconds())
	return res.StatusCode
}

func now() string { return time.Now().UTC().Format(time.RFC3339Nano) }
