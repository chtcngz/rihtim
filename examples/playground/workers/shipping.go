package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"mime"
	"net/smtp"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// runShipping reads the payments from NATS, makes a shipment of each and moves it on until it is there.
func runShipping(ctx context.Context) error {
	db, err := openDB(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	nc, js, err := openNATS()
	if err != nil {
		return err
	}
	defer nc.Close()
	status, err := js.KeyValue(ctx, "shipment-status")
	if err != nil {
		return err
	}
	// A request and its reply over NATS: nats req quote '{"kg":3}'
	if _, err := nc.Subscribe("quote", func(m *nats.Msg) {
		_ = m.Respond([]byte(`{"carrier":"Aras","price":89.90}`))
	}); err != nil {
		return err
	}
	consumer, err := js.CreateOrUpdateConsumer(ctx, "SHOP", jetstream.ConsumerConfig{Durable: "shipping",
		Description: "Makes the shipments", FilterSubject: "shop.payment.succeeded", AckWait: 30 * time.Second, MaxAckPending: 100})
	if err != nil {
		return err
	}
	running, err := consumer.Consume(func(m jetstream.Msg) {
		var p payment
		if err := json.Unmarshal(m.Data(), &p); err != nil {
			slog.Error("payment cannot be read", "error", err)
			_ = m.Term()
			return
		}
		if err := ship(ctx, db, js, status, p); err != nil {
			if ctx.Err() == nil {
				slog.Error("not shipped, tried again in 5 s", "order", p.OrderID, "error", err)
			}
			_ = m.NakWithDelay(5 * time.Second)
			return
		}
		_ = m.Ack()
	})
	if err != nil {
		return err
	}
	defer running.Stop()
	step := time.Duration(envInt("SHIPPING_STEP_SECONDS", 60)) * time.Second
	for sleep(ctx, 5*time.Second) {
		if err := moveOn(ctx, db, js, status, step); err != nil && ctx.Err() == nil {
			slog.Error("shipments do not move", "error", err)
		}
	}
	return nil
}

func ship(ctx context.Context, db *pgxpool.Pool, js jetstream.JetStream, status jetstream.KeyValue, p payment) error {
	carrier := pick("Yurtiçi", "Aras", "MNG", "DHL")
	tracking := fmt.Sprintf("TR%010d", p.OrderID)
	var name, email string
	err := db.QueryRow(ctx, `WITH o AS (UPDATE orders SET status = 'packed' WHERE id = $1 AND status = 'paid' RETURNING id, customer_id),
		s AS (INSERT INTO shipments (order_id, carrier, tracking_no) SELECT id, $2, $3 FROM o ON CONFLICT DO NOTHING)
		SELECT c.full_name, c.email FROM o JOIN customers c ON c.id = o.customer_id`, p.OrderID, carrier, tracking).Scan(&name, &email)
	if err == pgx.ErrNoRows {
		return nil // cancelled meanwhile, or shipped before
	}
	if err != nil {
		return err
	}
	tell(ctx, js, status, p.OrderID, "preparing")
	if err := smtp.SendMail(env("SMTP_ADDR", "localhost:11025"), nil, "magaza@example.com", []string{email}, mail(name, email, tracking, carrier, p)); err != nil {
		slog.Warn("e-mail is not sent", "order", p.OrderID, "error", err)
	}
	slog.Info("shipment is made", "order", p.OrderID, "carrier", carrier, "tracking", tracking)
	return nil
}

func mail(name, email, tracking, carrier string, p payment) []byte {
	head := "From: Magaza <magaza@example.com>\r\nTo: " + email + "\r\nSubject: " +
		mime.QEncoding.Encode("utf-8", fmt.Sprintf("Siparişin hazırlanıyor (#%d)", p.OrderID)) +
		"\r\nMIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n"
	return []byte(head + fmt.Sprintf("Merhaba %s,\r\n\r\n%.2f TL tutarındaki siparişini aldık.\r\nKargo: %s\r\nTakip no: %s\r\n", name, p.Amount, carrier, tracking))
}

// moveOn takes each shipment one step further once it has waited for step: preparing, on the way, there.
func moveOn(ctx context.Context, db *pgxpool.Pool, js jetstream.JetStream, status jetstream.KeyValue, step time.Duration) error {
	for _, s := range []struct{ from, to, order, wait string }{
		{"on_the_way", "delivered", "delivered", strconv.Itoa(2 * int(step.Seconds()))},
		{"preparing", "on_the_way", "shipped", strconv.Itoa(int(step.Seconds()))},
	} {
		rows, err := db.Query(ctx, `WITH s AS (UPDATE shipments SET status = $2, delivered_at = CASE WHEN $2 = 'delivered' THEN now() END
				WHERE id IN (SELECT id FROM shipments WHERE status = $1 AND created_at < now() - ($4 || ' seconds')::interval ORDER BY id LIMIT 200)
				RETURNING order_id)
			UPDATE orders o SET status = $3::order_status, delivered_at = CASE WHEN $2 = 'delivered' THEN now() END
			FROM s WHERE o.id = s.order_id RETURNING o.id`, s.from, s.to, s.order, s.wait)
		if err != nil {
			return err
		}
		ids, err := pgx.CollectRows(rows, pgx.RowTo[int64])
		if err != nil {
			return err
		}
		for _, id := range ids {
			tell(ctx, js, status, id, s.to)
		}
		if len(ids) > 0 {
			slog.Info("shipments moved on", "to", s.to, "count", len(ids))
		}
	}
	return nil
}

// tell puts where an order is into the key-value bucket and on the stream.
func tell(ctx context.Context, js jetstream.JetStream, status jetstream.KeyValue, order int64, state string) {
	id := strconv.FormatInt(order, 10)
	if _, err := status.PutString(ctx, "order."+id, state); err != nil && ctx.Err() == nil {
		slog.Warn("status is not written", "order", order, "error", err)
	}
	if _, err := js.Publish(ctx, "shop.shipment."+state, []byte(fmt.Sprintf(`{"orderId":%d,"status":%q,"at":%q}`, order, state, now()))); err != nil && ctx.Err() == nil {
		slog.Warn("shipment is not told", "order", order, "error", err)
	}
}
