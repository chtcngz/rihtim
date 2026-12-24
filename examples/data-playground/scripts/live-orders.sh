#!/bin/sh
# An order with its line and payment every second.
while true; do
  psql -qtA -v ON_ERROR_STOP=1 <<'SQL' || echo "live-orders: postgres did not answer, trying again" >&2
WITH o AS (
  INSERT INTO orders (customer_id, status, shipping_address)
  VALUES (1 + floor(random() * 20000)::int, 'paid', jsonb_build_object('city', pick('İstanbul', 'Ankara', 'İzmir'), 'zip', '34000')) RETURNING id
), p AS (SELECT id, price FROM products WHERE id = (SELECT 1 + floor(random() * 2000)::int)),
i AS (INSERT INTO order_items SELECT o.id, 1, p.id, 1, p.price FROM o, p RETURNING order_id, unit_price),
y AS (INSERT INTO payments (order_id, method, amount, succeeded, paid_at) SELECT order_id, 'card', unit_price, true, now() FROM i)
SELECT to_char(now(), 'YYYY-MM-DD"T"HH24:MI:SS') || ' INFO  live-orders  order ' || order_id || ' total=' || unit_price FROM i;
UPDATE orders SET total = (SELECT sum(quantity * unit_price) FROM order_items WHERE order_id = orders.id) WHERE id = (SELECT max(id) FROM orders);
SQL
  sleep 1
done
