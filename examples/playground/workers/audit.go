package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
)

// runAudit reads the payments slower than they come: its lag grows, for the consumer group screen.
func runAudit(ctx context.Context) error {
	pause := time.Duration(envInt("AUDIT_PAUSE_SECONDS", 10)) * time.Second
	return consume(ctx, "audit", "payments", func(r *kgo.Record) error {
		slog.Info("payment is checked", "order", string(r.Key), "partition", r.Partition, "offset", r.Offset,
			"behind_seconds", int(time.Since(r.Timestamp).Seconds()))
		sleep(ctx, pause)
		return nil
	})
}
