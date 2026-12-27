package main

import (
	"context"
	"log/slog"
	"math/rand/v2"
	"os"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/redis/go-redis/v9"
	"github.com/twmb/franz-go/pkg/kgo"
)

// The defaults are the ports docker-compose.yml publishes, so a role also runs from an IDE.
func env(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func envInt(key string, def int) int {
	raw := os.Getenv(key)
	if raw == "" {
		return def
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		slog.Warn("not a number, the default is used", "key", key, "value", raw, "default", def)
		return def
	}
	return n
}

func openDB(ctx context.Context) (*pgxpool.Pool, error) {
	db, err := pgxpool.New(ctx, env("DATABASE_URL", "postgres://workers:workers@localhost:15432/shop"))
	if err != nil {
		return nil, err
	}
	return db, db.Ping(ctx)
}

func openRedis() *redis.Client {
	return redis.NewClient(&redis.Options{Addr: env("REDIS_ADDR", "localhost:16379"), Password: env("REDIS_PASSWORD", "shop")})
}

func openKafka(opts ...kgo.Opt) (*kgo.Client, error) {
	return kgo.NewClient(append([]kgo.Opt{
		kgo.SeedBrokers(env("KAFKA_BOOTSTRAP_SERVERS", "localhost:19092")),
		kgo.ClientID("playground"),
	}, opts...)...)
}

func openNATS() (*nats.Conn, jetstream.JetStream, error) {
	nc, err := nats.Connect(env("NATS_URL", "nats://shop:shop@localhost:14222"), nats.MaxReconnects(-1), nats.Name("playground"))
	if err != nil {
		return nil, nil, err
	}
	js, err := jetstream.New(nc)
	return nc, js, err
}

// consume hands each record to handle and commits what was handled. A failed record is tried again:
// the process ends without committing it and Docker starts it anew.
func consume(ctx context.Context, group, topic string, handle func(*kgo.Record) error) error {
	kafka, err := openKafka(kgo.ConsumerGroup(group), kgo.ConsumeTopics(topic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()), kgo.DisableAutoCommit(), kgo.BlockRebalanceOnPoll())
	if err != nil {
		return err
	}
	defer kafka.CloseAllowingRebalance()
	for {
		// Few at a time: the group's offset then moves steadily, also for a slow reader.
		fetches := kafka.PollRecords(ctx, 50)
		if ctx.Err() != nil {
			return nil
		}
		if err := fetches.Err(); err != nil {
			return err
		}
		records := fetches.Records()
		for i, r := range records {
			if err := handle(r); err != nil {
				_ = kafka.CommitRecords(ctx, records[:i]...)
				return err
			}
		}
		if err := kafka.CommitRecords(ctx, records...); err != nil {
			slog.Warn("offsets are not committed", "error", err)
		}
		kafka.AllowRebalance()
	}
}

func pick[T any](from ...T) T { return from[rand.IntN(len(from))] }

// sleep is false when the program is asked to stop meanwhile.
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
