-- A second database on the same server.
CREATE DATABASE warehouse;
\connect warehouse
CREATE TABLE locations (id integer PRIMARY KEY, city text NOT NULL, capacity integer NOT NULL, opens time NOT NULL);
INSERT INTO locations VALUES (1, 'İstanbul', 90000, '07:00'), (2, 'Ankara', 40000, '08:00'), (3, 'İzmir', 35000, '08:30'), (4, 'Berlin', 60000, '06:00');
CREATE TABLE stock_moves (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  location_id integer NOT NULL REFERENCES locations,
  sku text NOT NULL,
  quantity integer NOT NULL,
  reason text NOT NULL,
  moved_at timestamptz NOT NULL
);
INSERT INTO stock_moves (location_id, sku, quantity, reason, moved_at)
SELECT 1 + floor(random() * 4)::int, 'SKU-' || lpad((1 + floor(random() * 2000))::text, 5, '0'), (random() * 200 - 100)::int,
  (ARRAY['sale', 'return', 'restock', 'count'])[1 + floor(random() * 4)::int], now() - random() * interval '120 days'
FROM generate_series(1, 30000);
CREATE INDEX ON stock_moves (sku);
ANALYZE;
