package main

import (
	"context"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// logPlan is how big the log tables get. rows are all three tables' together: of ten, seven are
// requests, two application logs and one an audit entry.
type logPlan struct{ start, perSecond, max int }

func (p logPlan) shares(rows int) (requests, app, audit int) {
	app, audit = rows*2/10, rows/10
	return rows - app - audit, app, audit
}

// next is how many rows to add in this round and how many to drop first.
func (p logPlan) next(have, seconds int) (add, drop int) {
	add = p.perSecond * seconds
	if have < p.start {
		add = min(p.start-have, 50_000)
	}
	return add, max(0, min(have+add-p.max, 100_000))
}

// runLogWriter fills the log tables up to LOG_ROWS_START as fast as it goes, then adds
// LOG_ROWS_PER_SECOND and drops the oldest rows above LOG_ROWS_MAX.
func runLogWriter(ctx context.Context) error {
	db, err := openDB(ctx)
	if err != nil {
		return err
	}
	defer db.Close()
	plan := logPlan{envInt("LOG_ROWS_START", 3_000_000), envInt("LOG_ROWS_PER_SECOND", 100), envInt("LOG_ROWS_MAX", 10_000_000)}
	plan.max = max(plan.max, plan.start)
	// The rows are counted by their first and last id: count(*) on such a table takes seconds.
	var have int
	if err := db.QueryRow(ctx, `SELECT coalesce((SELECT max(id) - min(id) + 1 FROM logs.request_log), 0)
		+ coalesce((SELECT max(id) - min(id) + 1 FROM logs.app_log), 0)
		+ coalesce((SELECT max(id) - min(id) + 1 FROM logs.audit_log), 0)`).Scan(&have); err != nil {
		return err
	}
	const round = 5
	filling := have < plan.start
	for n := 0; ; n++ {
		add, drop := plan.next(have, round)
		// The first rows are spread over the last 30 days, oldest first.
		var ago time.Duration
		if have < plan.start {
			ago = time.Duration(float64(30*24*time.Hour) * float64(plan.start-have) / float64(plan.start))
		}
		if err := addLogs(ctx, db, plan, add, drop, ago); err != nil {
			return err
		}
		have += add - drop
		if have < plan.start {
			if n%10 == 0 {
				slog.Info("filling the log tables", "rows", have, "of", plan.start)
			}
			continue
		}
		if filling {
			filling = false
			slog.Info("log tables are filled", "rows", have)
		}
		if n%12 == 0 {
			slog.Info("log rows", "rows", have, "added", add, "dropped", drop)
		}
		if !sleep(ctx, round*time.Second) {
			return nil
		}
	}
}

func addLogs(ctx context.Context, db *pgxpool.Pool, plan logPlan, add, drop int, ago time.Duration) error {
	requests, app, audit := plan.shares(add)
	dropRequests, dropApp, dropAudit := plan.shares(drop)
	for _, t := range []struct {
		table, insert string
		add, drop     int
	}{
		{"logs.request_log", insertRequests, requests, dropRequests},
		{"logs.app_log", insertApp, app, dropApp},
		{"logs.audit_log", insertAudit, audit, dropAudit},
	} {
		if t.drop > 0 {
			if _, err := db.Exec(ctx, "DELETE FROM "+t.table+" WHERE id < (SELECT min(id) + $1 FROM "+t.table+")", t.drop); err != nil {
				return err
			}
		}
		if t.add > 0 {
			if _, err := db.Exec(ctx, t.insert, t.add, ago.Seconds()); err != nil {
				return err
			}
		}
	}
	return nil
}

// Rows are made by PostgreSQL itself, $1 of them, $2 seconds ago.
const insertRequests = `
INSERT INTO logs.request_log (at, service, method, path, status, duration_ms, customer_id, ip, user_agent, trace_id)
SELECT now() - $2::float8 * interval '1 second' + n * interval '1 millisecond',
  (ARRAY['catalog-service', 'order-service', 'ui'])[1 + floor(random() * 3)::int],
  (ARRAY['GET', 'GET', 'GET', 'GET', 'POST', 'PUT', 'DELETE'])[1 + floor(random() * 7)::int],
  (ARRAY['/api/catalog/products/', '/api/catalog/customers/', '/api/orders/'])[1 + floor(random() * 3)::int] || (1 + floor(random() * 20000)::int),
  (ARRAY[200, 200, 200, 200, 200, 200, 200, 201, 204, 304, 400, 404, 404, 409, 500, 503])[1 + floor(random() * 16)::int],
  (random() ^ 6 * 8000)::int + 1, CASE WHEN random() < .8 THEN 1 + floor(random() * 20000)::int END,
  ('10.' || (random() * 255)::int || '.' || (random() * 255)::int || '.' || (1 + random() * 253)::int)::inet,
  (ARRAY['Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/143.0', 'Mozilla/5.0 (iPhone; CPU iPhone OS 26_1) Safari/605.1', 'okhttp/5.3.0', NULL])[1 + floor(random() * 4)::int],
  gen_random_uuid()
FROM generate_series(1, $1::int) n`

const insertApp = `
INSERT INTO logs.app_log (at, level, service, logger, message, stack_trace, context)
SELECT now() - $2::float8 * interval '1 second' + n * interval '1 millisecond', level, service, 'com.example.shop.' || logger,
  CASE level WHEN 'ERROR' THEN 'Sipariş ' || ref || ' kaydedilemedi: connection reset' WHEN 'WARN' THEN 'Ödeme yavaş, sipariş ' || ref
    ELSE 'Sipariş ' || ref || ' işlendi' END,
  CASE WHEN level = 'ERROR' THEN E'java.sql.SQLException: connection reset\n\tat com.example.shop.' || logger || '.save(' || logger ||
    E'.java:' || (ref % 300) || E')\n\tat org.springframework.aop.framework.CglibAopProxy.invoke(CglibAopProxy.java:380)\n\tat java.base/java.lang.Thread.run(Thread.java:1583)' END,
  jsonb_build_object('orderId', ref, 'thread', 'exec-' || (ref % 16), 'tenant', jsonb_build_object('id', ref % 5, 'plan', 'pro'))
FROM (SELECT n, 1 + floor(random() * 900000)::int AS ref,
    (ARRAY['DEBUG', 'INFO', 'INFO', 'INFO', 'INFO', 'INFO', 'INFO', 'WARN', 'WARN', 'ERROR'])[1 + floor(random() * 10)::int] AS level,
    (ARRAY['catalog-service', 'order-service', 'payment', 'shipping'])[1 + floor(random() * 4)::int] AS service,
    (ARRAY['OrderRepository', 'PaymentClient', 'StockService'])[1 + floor(random() * 3)::int] AS logger
  FROM generate_series(1, $1::int) n) s`

const insertAudit = `
INSERT INTO logs.audit_log (at, actor, action, entity, entity_id, before, after)
SELECT now() - $2::float8 * interval '1 second' + n * interval '1 millisecond', 'user-' || floor(random() * 300)::int,
  (ARRAY['update', 'update', 'create', 'delete'])[1 + floor(random() * 4)::int], (ARRAY['product', 'customer', 'order'])[1 + floor(random() * 3)::int],
  1 + floor(random() * 60000)::int, jsonb_build_object('price', (random() * 2500)::int, 'stock', (random() * 400)::int, 'active', random() < .9),
  jsonb_build_object('price', (random() * 2500)::int, 'stock', (random() * 400)::int, 'active', random() < .9)
FROM generate_series(1, $1::int) n`
