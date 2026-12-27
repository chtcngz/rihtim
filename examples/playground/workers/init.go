package main

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kerr"
)

const mb = 1 << 20

type topic struct {
	name       string
	partitions int32
	compact    bool
}

// Each partition keeps 32 MB or a day, whichever is less, so Kafka stays below about 700 MB.
var topics = []topic{{"orders", 6, false}, {"payments", 3, false}, {"page-views", 6, false}, {"inventory", 3, true}, {"dead-letter", 1, false}}

var streams = []jetstream.StreamConfig{
	{Name: "SHOP", Description: "Payments and shipments", Subjects: []string{"shop.>"}, MaxBytes: 200 * mb, MaxAge: 7 * 24 * time.Hour},
	{Name: "DEPOT", Description: "Temperatures of the depots", Subjects: []string{"depot.>"}, MaxMsgs: 100_000, MaxAge: 24 * time.Hour},
}

// runInit makes the topics and streams and ends. What is there already is kept.
func runInit(ctx context.Context) error {
	kafka, err := openKafka()
	if err != nil {
		return err
	}
	defer kafka.Close()
	admin := kadm.NewClient(kafka)
	for _, t := range topics {
		config := map[string]*string{"segment.bytes": kadm.StringPtr("8388608")}
		if t.compact {
			config["cleanup.policy"] = kadm.StringPtr("compact")
		} else {
			config["retention.bytes"] = kadm.StringPtr("33554432")
			config["retention.ms"] = kadm.StringPtr("86400000")
		}
		_, err := admin.CreateTopic(ctx, t.partitions, 1, config, t.name)
		if err != nil && !errors.Is(err, kerr.TopicAlreadyExists) {
			return err
		}
		slog.Info("topic is ready", "topic", t.name, "partitions", t.partitions)
	}
	nc, js, err := openNATS()
	if err != nil {
		return err
	}
	defer nc.Close()
	for _, s := range streams {
		if _, err := js.CreateOrUpdateStream(ctx, s); err != nil {
			return err
		}
		slog.Info("stream is ready", "stream", s.Name)
	}
	_, err = js.CreateOrUpdateKeyValue(ctx, jetstream.KeyValueConfig{Bucket: "shipment-status", Description: "Where each order is",
		History: 5, TTL: 24 * time.Hour, MaxBytes: 50 * mb})
	return err
}
