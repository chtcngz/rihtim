-- The shop: tables with keys between them (for the diagram), most column types, and enough rows to
-- scroll, filter and sort in. Runs once, when the volume is empty.
SELECT setseed(0.42);
SET synchronous_commit = off;

CREATE EXTENSION IF NOT EXISTS pg_trgm;
CREATE TYPE order_status AS ENUM ('new', 'paid', 'packed', 'shipped', 'delivered', 'cancelled', 'returned');
CREATE TYPE payment_method AS ENUM ('card', 'transfer', 'wallet', 'cash_on_delivery');

CREATE FUNCTION pick(VARIADIC words text[]) RETURNS text LANGUAGE sql VOLATILE AS
$$ SELECT words[1 + floor(random() * array_length(words, 1))::int] $$;

CREATE TABLE countries (
  code char(2) PRIMARY KEY,
  name text NOT NULL,
  currency char(3) NOT NULL
);
INSERT INTO countries VALUES
  ('TR', 'Türkiye', 'TRY'), ('DE', 'Deutschland', 'EUR'), ('FR', 'France', 'EUR'), ('NL', 'Nederland', 'EUR'),
  ('GB', 'United Kingdom', 'GBP'), ('US', 'United States', 'USD'), ('ES', 'España', 'EUR'), ('IT', 'Italia', 'EUR'),
  ('SE', 'Sverige', 'SEK'), ('JP', '日本', 'JPY');

CREATE TABLE customers (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  public_id uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE,
  full_name text NOT NULL,
  email text NOT NULL UNIQUE,
  country char(2) NOT NULL REFERENCES countries,
  birth_date date,
  loyalty_points integer NOT NULL DEFAULT 0 CHECK (loyalty_points >= 0),
  newsletter boolean NOT NULL DEFAULT false,
  tags text[] NOT NULL DEFAULT '{}',
  settings jsonb NOT NULL DEFAULT '{}',
  last_ip inet,
  created_at timestamptz NOT NULL DEFAULT now()
);
COMMENT ON TABLE customers IS 'Everyone who opened an account';
COMMENT ON COLUMN customers.public_id IS 'The id used outside, in links and events';

INSERT INTO customers (full_name, email, country, birth_date, loyalty_points, newsletter, tags, settings, last_ip, created_at)
SELECT f || ' ' || l, lower(translate(f || '.' || l, 'çğıöşüÇĞİÖŞÜ', 'cgiosuCGIOSU')) || n || '@example.com',
  pick('TR', 'TR', 'TR', 'TR', 'DE', 'FR', 'NL', 'GB', 'US', 'ES', 'IT', 'SE', 'JP'),
  CASE WHEN random() < .9 THEN date '1955-01-01' + (random() * 18000)::int END,
  (random() ^ 3 * 12000)::int, random() < .4,
  CASE WHEN random() < .3 THEN ARRAY[pick('vip', 'wholesale', 'student'), pick('early-adopter', 'app', 'store')] ELSE '{}' END,
  jsonb_build_object('theme', pick('dark', 'light', 'system'), 'language', pick('tr', 'en', 'de'),
    'notifications', jsonb_build_object('email', random() < .7, 'push', random() < .5)),
  ('10.' || (random() * 255)::int || '.' || (random() * 255)::int || '.' || (1 + random() * 253)::int)::inet,
  now() - random() * interval '900 days'
FROM (SELECT n, pick('Ayşe', 'Mehmet', 'Zeynep', 'Mustafa', 'Elif', 'Emre', 'Deniz', 'Can', 'Ece', 'Kerem', 'Anna', 'Lukas', 'Marie', 'Tom', 'Sofia', 'Yuki') f,
  pick('Yılmaz', 'Kaya', 'Demir', 'Çelik', 'Şahin', 'Öztürk', 'Aydın', 'Arslan', 'Müller', 'Dubois', 'Smith', 'Garcia', 'Rossi', 'Tanaka') l
  FROM generate_series(1, 20000) n) s;

CREATE TABLE categories (
  id integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  parent_id integer REFERENCES categories,
  name text NOT NULL,
  slug text NOT NULL UNIQUE
);
INSERT INTO categories (parent_id, name, slug) VALUES
  (NULL, 'Electronics', 'electronics'), (NULL, 'Home', 'home'), (NULL, 'Books', 'books'), (NULL, 'Sports', 'sports'),
  (1, 'Computers', 'computers'), (1, 'Audio', 'audio'), (1, 'Accessories', 'accessories'), (2, 'Kitchen', 'kitchen'),
  (2, 'Furniture', 'furniture'), (3, 'Novels', 'novels'), (3, 'Science', 'science'), (4, 'Outdoor', 'outdoor');

CREATE TABLE products (
  id integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  sku text NOT NULL UNIQUE,
  name text NOT NULL,
  category_id integer NOT NULL REFERENCES categories,
  price numeric(10, 2) NOT NULL CHECK (price > 0),
  stock integer NOT NULL DEFAULT 0,
  weight_kg real,
  attributes jsonb NOT NULL DEFAULT '{}',
  active boolean NOT NULL DEFAULT true,
  updated_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO products (sku, name, category_id, price, stock, weight_kg, attributes, active, updated_at)
SELECT 'SKU-' || lpad(n::text, 5, '0'),
  pick('Aero', 'Nova', 'Terra', 'Luna', 'Marmara', 'Ege', 'Atlas', 'Delta') || ' ' ||
    pick('keyboard', 'monitor', 'headset', 'lamp', 'chair', 'desk', 'backpack', 'kettle', 'speaker', 'notebook', 'tent', 'camera') || ' ' || n,
  5 + floor(random() * 8)::int, (5 + random() ^ 2 * 2500)::numeric(10, 2), (random() * 400)::int, (random() * 20)::real,
  jsonb_build_object('color', pick('black', 'white', 'lime', 'navy'), 'warranty_months', pick('12', '24', '36')::int, 'dimensions', jsonb_build_array((random() * 90)::int, (random() * 60)::int, (random() * 40)::int)),
  random() < .95, now() - random() * interval '200 days'
FROM generate_series(1, 2000) n;

CREATE TABLE orders (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  customer_id bigint NOT NULL REFERENCES customers,
  status order_status NOT NULL DEFAULT 'new',
  total numeric(12, 2) NOT NULL DEFAULT 0,
  note text,
  shipping_address jsonb,
  created_at timestamptz NOT NULL DEFAULT now(),
  delivered_at timestamptz
);
INSERT INTO orders (customer_id, status, note, shipping_address, created_at)
SELECT 1 + floor(random() ^ 1.6 * 20000)::int,
  pick('new', 'paid', 'packed', 'shipped', 'delivered', 'delivered', 'delivered', 'delivered', 'cancelled', 'returned')::order_status,
  CASE WHEN random() < .12 THEN pick('Leave it at the door', 'Kapıcıya bırakın', 'Call before delivery', 'Hediye paketi olsun') END,
  jsonb_build_object('city', pick('İstanbul', 'Ankara', 'İzmir', 'Bursa', 'Berlin', 'Paris', 'London'), 'zip', (10000 + random() * 89999)::int::text),
  now() - (random() ^ 1.4) * interval '365 days'
FROM generate_series(1, 60000);
UPDATE orders SET delivered_at = created_at + interval '1 day' + random() * interval '6 days' WHERE status IN ('delivered', 'returned');

CREATE TABLE order_items (
  order_id bigint NOT NULL REFERENCES orders ON DELETE CASCADE,
  line smallint NOT NULL,
  product_id integer NOT NULL REFERENCES products,
  quantity integer NOT NULL CHECK (quantity > 0),
  unit_price numeric(10, 2) NOT NULL,
  PRIMARY KEY (order_id, line)
);
INSERT INTO order_items
SELECT i.order_id, i.line, p.id, i.quantity, p.price
FROM (SELECT o.id AS order_id, l AS line, 1 + floor(random() * 2000)::int AS product_id, 1 + floor(random() ^ 2 * 4)::int AS quantity
  FROM orders o, LATERAL generate_series(1, 1 + (o.id % 4)::int) l) i JOIN products p ON p.id = i.product_id;
UPDATE orders o SET total = s.total FROM (SELECT order_id, sum(quantity * unit_price) total FROM order_items GROUP BY 1) s WHERE s.order_id = o.id;

CREATE TABLE payments (
  id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  order_id bigint NOT NULL REFERENCES orders ON DELETE CASCADE,
  method payment_method NOT NULL,
  amount numeric(12, 2) NOT NULL,
  succeeded boolean NOT NULL,
  failure_reason text,
  paid_at timestamptz NOT NULL
);
INSERT INTO payments (order_id, method, amount, succeeded, failure_reason, paid_at)
SELECT id, pick('card', 'card', 'card', 'transfer', 'wallet', 'cash_on_delivery')::payment_method, total, ok,
  CASE WHEN NOT ok THEN pick('insufficient_funds', 'card_expired', '3ds_failed', 'timeout') END, created_at + random() * interval '20 minutes'
FROM (SELECT *, random() < .93 AS ok FROM orders WHERE status <> 'new') o;

CREATE TABLE shipments (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  order_id bigint NOT NULL UNIQUE REFERENCES orders ON DELETE CASCADE,
  carrier text NOT NULL,
  tracking_no text NOT NULL UNIQUE,
  status text NOT NULL DEFAULT 'preparing' CHECK (status IN ('preparing', 'on_the_way', 'delivered')),
  created_at timestamptz NOT NULL DEFAULT now(),
  delivered_at timestamptz
);
INSERT INTO shipments (order_id, carrier, tracking_no, status, created_at, delivered_at)
SELECT id, pick('Yurtiçi', 'Aras', 'MNG', 'DHL'), 'TR' || lpad(id::text, 10, '0'),
  CASE status WHEN 'packed' THEN 'preparing' WHEN 'shipped' THEN 'on_the_way' ELSE 'delivered' END,
  created_at + interval '6 hours', delivered_at
FROM orders WHERE status IN ('packed', 'shipped', 'delivered', 'returned');
CREATE INDEX ON shipments (created_at) WHERE status <> 'delivered';

CREATE TABLE reviews (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  product_id integer NOT NULL REFERENCES products,
  customer_id bigint NOT NULL REFERENCES customers,
  rating smallint NOT NULL CHECK (rating BETWEEN 1 AND 5),
  comment text,
  created_at timestamptz NOT NULL
);
INSERT INTO reviews (product_id, customer_id, rating, comment, created_at)
SELECT 1 + floor(random() * 2000)::int, 1 + floor(random() * 20000)::int, 5 - floor(random() ^ 2 * 5)::int,
  pick('Çok memnun kaldım, tavsiye ederim.', 'Does what it says.', 'Kargo geç geldi ama ürün iyi.', 'Broke after a week.', 'Fiyatına göre harika!', NULL),
  now() - random() * interval '365 days'
FROM generate_series(1, 20000);

CREATE INDEX ON customers (country);
CREATE INDEX ON customers USING gin (full_name gin_trgm_ops);
CREATE INDEX ON products USING gin (attributes);
CREATE INDEX ON orders (customer_id, created_at DESC);
CREATE INDEX ON orders (status) WHERE status IN ('new', 'paid', 'packed');
CREATE INDEX ON order_items (product_id);
CREATE INDEX ON payments (order_id);
CREATE INDEX ON reviews (product_id);

CREATE VIEW open_orders AS
SELECT o.id, c.full_name, c.country, o.status, o.total, o.created_at
FROM orders o JOIN customers c ON c.id = o.customer_id WHERE o.status IN ('new', 'paid', 'packed');

CREATE FUNCTION customer_total(customer bigint) RETURNS numeric LANGUAGE sql STABLE AS
$$ SELECT coalesce(sum(total), 0) FROM orders WHERE customer_id = customer AND status NOT IN ('cancelled', 'returned') $$;

CREATE FUNCTION touch_updated_at() RETURNS trigger LANGUAGE plpgsql AS
$$ BEGIN NEW.updated_at := now(); RETURN NEW; END $$;
CREATE TRIGGER products_updated BEFORE UPDATE ON products FOR EACH ROW EXECUTE FUNCTION touch_updated_at();

-- A second schema: numbers by day, and raw events partitioned by month.
CREATE SCHEMA analytics;
CREATE MATERIALIZED VIEW analytics.daily_sales AS
SELECT created_at::date AS day, count(*) AS orders, sum(total) AS revenue, round(avg(total), 2) AS average_order
FROM orders WHERE status <> 'cancelled' GROUP BY 1 ORDER BY 1;
CREATE UNIQUE INDEX ON analytics.daily_sales (day);

CREATE TABLE analytics.events (
  id bigint GENERATED ALWAYS AS IDENTITY,
  happened_at timestamptz NOT NULL,
  kind text NOT NULL,
  customer_id bigint,
  duration interval,
  payload jsonb NOT NULL
) PARTITION BY RANGE (happened_at);
DO $$
DECLARE m date;
BEGIN
  FOR i IN 0..3 LOOP
    m := date_trunc('month', now()) - make_interval(months => 2 - i);
    EXECUTE format('CREATE TABLE analytics.events_%s PARTITION OF analytics.events FOR VALUES FROM (%L) TO (%L)', to_char(m, 'YYYY_MM'), m, m + interval '1 month');
  END LOOP;
END $$;
CREATE TABLE analytics.events_other PARTITION OF analytics.events DEFAULT;
INSERT INTO analytics.events (happened_at, kind, customer_id, duration, payload)
SELECT now() - random() * interval '55 days', pick('page_view', 'page_view', 'page_view', 'search', 'add_to_cart', 'checkout'),
  1 + floor(random() * 20000)::int, random() * interval '4 minutes',
  jsonb_build_object('path', '/' || pick('home', 'search', 'cart', 'product/' || (random() * 2000)::int), 'device', pick('mobile', 'desktop', 'tablet'), 'ms', (random() ^ 3 * 3000)::int)
FROM generate_series(1, 80000);
CREATE INDEX ON analytics.events (kind, happened_at);

ANALYZE;
