# playground: a shop that never stands still

One workspace to try every part of Rıhtım on. Customers keep ordering from a small Vue shop; payments, shipments
and e-mails follow, and PostgreSQL, Redis, Kafka and NATS keep filling. It publishes its own ports, so it runs
beside another project.

**In the app:** workspace menu → **Open a ready project…** → this folder, then **Start all**.
**In the terminal:** `rihtim -C examples/playground up`

The first start builds four images and downloads the rest: count on several minutes. Then open
**http://localhost:8180**.

| | Address | Login |
|---|---|---|
| Shop | http://localhost:8180 | |
| E-mails it sends | http://localhost:8180/mail/ | |
| Traefik's dashboard | http://localhost:8190 | |
| PostgreSQL | localhost:15432, databases `shop` and `warehouse` | shop / shop |
| Redis | localhost:16379 | password shop |
| Kafka | localhost:19092 | |
| NATS | localhost:14222 | shop / shop |

## What happens in it

```
traffic ─▶ gateway ─▶ order-service ─▶ PostgreSQL
                          └─▶ Kafka "orders" ─▶ payment ─▶ Kafka "payments" ─▶ audit (always behind)
                                    │                └─▶ NATS "shop.payment.*" ─▶ shipping ─▶ e-mail
                                    └─▶ catalog-service (stock) ─▶ Kafka "inventory"
traffic ─▶ Kafka "page-views" ─▶ analytics ─▶ Redis, PostgreSQL
log-writer ─▶ PostgreSQL logs.* (millions of rows)
```

## What to try where

| Rıhtım | Here |
|---|---|
| Switch to the IDE | `ui`, `catalog-service`, `order-service`: see below. The line under the shop's menu says which copy answers |
| datacc | `postgres` (`logs.request_log` starts with 2.1 million rows), `redis`, `kafka`, `nats` |
| Performance | The shop's page **Sorun üret**: slow query, lock, idle connections. Each service has its own database user |
| Spring | `catalog-service` has Actuator; `order-service` has none, to try adding it |
| Frontend | `ui`: turn watching on, then make errors and slow spots under **Sorun üret** → **Tarayıcı tarafı** |
| Logs | JSON (`payment`), key=value (`shipping`), Spring; **Sorun üret** writes stack traces and 100,000 lines |
| Restart count, resources | **Sorun üret**: crash, processor, memory |
| Broken services | The profile `faults`: one that keeps crashing, one that is never healthy |
| API explorer | `catalog-service` (OpenAPI on `/v3/api-docs`) |
| Chaos test, snapshots, backup, map | Any service; the data can always be made again |

## A service from the IDE

Their settings name the ports above by default, so nothing has to be entered:

- **The shop's page:** `cd ui`, `npm install`, `npm run dev`. Keep using http://localhost:8180: it now comes from Vite, with hot reload.
- **`catalog-service`, `order-service`:** open the folder as a Maven project (Java 21) and run `CatalogApplication` or `OrderApplication`.

The container stops within seconds; stop your copy and it comes back after about 20.

## How much, how fast

The shop takes 30 orders a minute; **Sorun üret** changes that while it runs, 0 pauses it. The log tables get 3 million
rows in the first minutes, then 100 a second, up to 10 million. PostgreSQL takes about 2 GB of disk at first and
an estimated 4 GB at that limit. Everything else has a limit too: old orders, messages and log files are dropped.
[`.env.example`](.env.example) lists the settings; copy it to `.env` to change one.

Is everything filling? `docker compose run --rm lab check` waits until every store has grown and names the ones that have not.

Start over with fresh data: `rihtim -C examples/playground reset`
