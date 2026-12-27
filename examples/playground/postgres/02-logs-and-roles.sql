-- Log tables, empty here: the log-writer service puts LOG_ROWS_START rows into them in the background
-- and never stops adding. They are for looking at tables with millions of rows.
CREATE SCHEMA logs;

CREATE TABLE logs.request_log (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  at timestamptz NOT NULL,
  service text NOT NULL,
  method text NOT NULL,
  path text NOT NULL,
  status smallint NOT NULL,
  duration_ms integer NOT NULL,
  customer_id bigint,
  ip inet,
  user_agent text,
  trace_id uuid NOT NULL
);
CREATE INDEX ON logs.request_log (at);
COMMENT ON TABLE logs.request_log IS 'One row a request. customer_id and trace_id have no index on purpose: a search on them is slow';

CREATE TABLE logs.app_log (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  at timestamptz NOT NULL,
  level text NOT NULL,
  service text NOT NULL,
  logger text NOT NULL,
  message text NOT NULL,
  stack_trace text,
  context jsonb NOT NULL DEFAULT '{}'
);
CREATE INDEX ON logs.app_log (level, at);

CREATE TABLE logs.audit_log (
  id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  at timestamptz NOT NULL,
  actor text NOT NULL,
  action text NOT NULL,
  entity text NOT NULL,
  entity_id bigint NOT NULL,
  before jsonb,
  after jsonb
);
CREATE INDEX ON logs.audit_log (entity, entity_id);

-- Each service has its own login: the Performance screen can then tell whose query is whose.
CREATE ROLE catalog LOGIN PASSWORD 'catalog';
CREATE ROLE orders LOGIN PASSWORD 'orders';
CREATE ROLE workers LOGIN PASSWORD 'workers';
GRANT USAGE ON SCHEMA public, analytics, logs TO catalog, orders, workers;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA public, analytics, logs TO catalog, orders, workers;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA public, analytics, logs TO catalog, orders, workers;
-- Only its owner may refresh a materialized view.
GRANT shop TO workers;
