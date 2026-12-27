package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/twmb/franz-go/pkg/kgo"
)

// runAnalytics reads the page views from Kafka and counts them in Redis, with a type of key for each
// thing it counts; it also writes them into the partitioned table analytics.events.
func runAnalytics(ctx context.Context) error {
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
	read := 0
	return consume(ctx, "analytics", "page-views", func(r *kgo.Record) error {
		v, err := parseView(r.Value)
		if err != nil {
			slog.Error("page view cannot be read, it goes to dead-letter", "partition", r.Partition, "offset", r.Offset, "error", err)
			return kafka.ProduceSync(ctx, &kgo.Record{Topic: "dead-letter", Key: r.Key, Value: r.Value, Headers: []kgo.RecordHeader{
				{Key: "topic", Value: []byte(r.Topic)}, {Key: "error", Value: []byte(err.Error())}}}).FirstErr()
		}
		if err := count(ctx, rdb, v); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `INSERT INTO analytics.events (happened_at, kind, customer_id, duration, payload)
			VALUES (now(), 'page_view', $1, make_interval(secs => $2::float / 1000), $3)`, v.Customer, v.Ms, string(r.Value)); err != nil {
			return err
		}
		if read++; read%50 == 0 {
			slog.Info("page views counted", "count", read, "lag_ms", time.Since(r.Timestamp).Milliseconds())
		}
		return nil
	})
}

func parseView(b []byte) (pageView, error) {
	var v pageView
	err := json.Unmarshal(b, &v)
	return v, err
}

// count uses keys that expire or are trimmed: Redis does not grow without end.
func count(ctx context.Context, rdb *redis.Client, v pageView) error {
	day := time.Now().Format("2006-01-02")
	customer := strconv.Itoa(v.Customer)
	kind, _, _ := strings.Cut(strings.TrimPrefix(v.Page, "/"), "/")
	if kind == "" {
		kind = "home"
	}
	p := rdb.Pipeline()
	p.Incr(ctx, "views:total")
	p.HIncrBy(ctx, "views:by-device:"+day, v.Device, 1)
	p.Expire(ctx, "views:by-device:"+day, 7*24*time.Hour)
	p.PFAdd(ctx, "visitors:"+day, customer)
	p.Expire(ctx, "visitors:"+day, 7*24*time.Hour)
	p.SAdd(ctx, "pages:seen", kind)
	if kind == "product" {
		p.ZIncrBy(ctx, "products:popular", 1, strings.TrimPrefix(v.Page, "/product/"))
	}
	p.LPush(ctx, "customer:"+customer+":last-pages", v.Page)
	p.LTrim(ctx, "customer:"+customer+":last-pages", 0, 9)
	p.Expire(ctx, "customer:"+customer+":last-pages", time.Hour)
	session, _ := json.Marshal(map[string]any{"customer": v.Customer, "device": v.Device, "lastPage": v.Page, "at": v.At})
	p.Set(ctx, "session:"+customer, session, 30*time.Minute)
	p.XAdd(ctx, &redis.XAddArgs{Stream: "stream:page-views", MaxLen: 20000, Approx: true, Values: map[string]any{"page": v.Page, "customer": customer, "ms": v.Ms}})
	p.Publish(ctx, "page-views", session)
	_, err := p.Exec(ctx)
	return err
}
