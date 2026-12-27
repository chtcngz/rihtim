package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"math/rand/v2"
	"strconv"
	"time"

	"github.com/twmb/franz-go/pkg/kgo"
)

type order struct {
	ID         int64   `json:"id"`
	CustomerID int64   `json:"customerId"`
	Total      float64 `json:"total"`
}

type payment struct {
	OrderID    int64   `json:"orderId"`
	CustomerID int64   `json:"customerId"`
	Method     string  `json:"method"`
	Amount     float64 `json:"amount"`
	Succeeded  bool    `json:"succeeded"`
	Reason     *string `json:"failureReason"`
	At         string  `json:"at"`
}

// pay decides how a payment ends: failPercent of a hundred fail.
func pay(o order, dice, failPercent int) payment {
	p := payment{OrderID: o.ID, CustomerID: o.CustomerID, Method: pick("card", "card", "transfer", "wallet"), Amount: o.Total,
		Succeeded: dice >= failPercent, At: now()}
	if !p.Succeeded {
		reason := pick("insufficient_funds", "card_expired", "3ds_failed", "timeout")
		p.Reason = &reason
	}
	return p
}

// runPayment reads the orders from Kafka and pays them: PostgreSQL, then Kafka and NATS.
func runPayment(ctx context.Context) error {
	db, err := openDB(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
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
	failPercent := envInt("PAYMENT_FAIL_PERCENT", 7)
	return consume(ctx, "payment", "orders", func(r *kgo.Record) error {
		var o order
		if err := json.Unmarshal(r.Value, &o); err != nil {
			slog.Error("order cannot be read", "offset", r.Offset, "error", err)
			return nil
		}
		sleep(ctx, time.Duration(50+rand.IntN(200))*time.Millisecond) // the bank
		p := pay(o, rand.IntN(100), failPercent)
		status := "paid"
		if !p.Succeeded {
			status = "cancelled"
		}
		// One statement: an order that is paid, cancelled or gone already gets no second payment.
		tag, err := db.Exec(ctx, `WITH o AS (UPDATE orders SET status = $2::order_status WHERE id = $1 AND status = 'new' RETURNING id)
			INSERT INTO payments (order_id, method, amount, succeeded, failure_reason, paid_at)
			SELECT id, $3::payment_method, $4, $5, $6, now() FROM o`, p.OrderID, status, p.Method, p.Amount, p.Succeeded, p.Reason)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			slog.Info("order needs no payment", "order", o.ID)
			return nil
		}
		b, _ := json.Marshal(p)
		if err := kafka.ProduceSync(ctx, &kgo.Record{Topic: "payments", Key: []byte(strconv.FormatInt(o.ID, 10)), Value: b}).FirstErr(); err != nil {
			return err
		}
		subject := "shop.payment.succeeded"
		if p.Succeeded {
			slog.Info("payment taken", "order", o.ID, "amount", o.Total, "method", p.Method)
		} else {
			subject = "shop.payment.failed"
			slog.Warn("payment failed", "order", o.ID, "amount", o.Total, "reason", *p.Reason)
		}
		_, err = js.Publish(ctx, subject, b)
		return err
	})
}
