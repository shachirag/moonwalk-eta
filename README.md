# MoonWalk order countdown service

A server that tells each customer how long their order will take, as a countdown, from the kitchen's
real layout and current queue. It records every estimate and can serve many restaurants.

## Quick start

```sh
go run ./cmd/server          # listens on :8080 and loads configs/moonwalk.json
go test ./...                # unit and end-to-end tests, no external services needed
```

Requires Go 1.27. The database is in-memory SQLite (`modernc.org/sqlite`, pure Go, no cgo).
`postman/MoonWalk-ETA.postman_collection.json` holds every request below, ready to import.

```sh
# place an order: 2 Apollo Burgers + 1 Meteor Fries
curl -X POST localhost:8080/restaurants/1/orders -H 'Content-Type: application/json' \
     -d '{"items":[{"dish_id":1,"quantity":2},{"dish_id":2,"quantity":1}]}'
# -> {"success":true,"data":{"order_id":1,"remaining_seconds":510,"estimated_ready_at":"...","server_time":"...",...}}

curl localhost:8080/restaurants/1/orders/1/eta                       # refresh the countdown
curl -X PATCH localhost:8080/restaurants/1/orders/1/status -d '{"status":"PREPARING"}' -H 'Content-Type: application/json'
curl localhost:8080/restaurants/1/orders/1/estimations               # every recorded estimate
```

## API

| Method | Path | Who | What |
|---|---|---|---|
| GET | `/health` | ops | service and database check |
| GET | `/strategies` | restaurant | estimation strategies an order may name, with the default marked |
| POST | `/restaurants` | restaurant | onboard a restaurant: stations, menu |
| GET | `/restaurants/:rid` | restaurant | its kitchen and menu, with IDs |
| POST | `/restaurants/:rid/orders` | customer | place an order, returns the first countdown |
| GET | `/restaurants/:rid/orders/:oid/eta` | customer | fresh countdown |
| PATCH | `/restaurants/:rid/orders/:oid/status` | kitchen | `PREPARING`, `READY` or `CANCELLED` |
| GET | `/restaurants/:rid/orders/:oid/estimations` | audit | every estimation run for the order |

Every response is `{"success": true, "data": ...}` or
`{"success": false, "error": {"code", "message", "details"}}`. Error codes: `VALIDATION_FAILED` (400),
`NOT_FOUND` (404), `CONFLICT` (409), `TIMEOUT` (503), `INTERNAL_ERROR` (500, details are logged, never
returned).

**Placing an order.** The body is `{"items": [{"dish_id", "quantity"}], "strategy"}`. Up to 50 items, each
dish once, quantity 1 to 50. `strategy` is optional: `simulation` (default) or `bottleneck`; an unknown
name is a 400.

**The countdown.** The client counts down locally from `remaining_seconds` and polls `/eta` now and then
(every 15 to 30 s is enough) to re-sync. `estimated_ready_at` with `server_time` lets it correct for
a wrong device clock. An order keeps the strategy it was placed with, so the timer never jumps
if more strategies are added later.

**Order lifecycle.** `PLACED -> PREPARING -> READY`, and `PLACED` or `PREPARING -> CANCELLED`. `READY`
and `CANCELLED` are final. The kitchen is first-in first-out: an order is only delayed by orders placed
before it.

## How the time is estimated

The kitchen is modelled as **stations** (Grill, Fryer, ...), each with a **capacity** (how many dishes it
can work on at once: two grill cooks = 2). A **dish** is a recipe: steps run in order, each on one
station (Apollo Burger = Grill 420 s, then Assembly 90 s). An order is a list of dishes and quantities.
For an order already `PREPARING`, the time since it started is taken off its steps.

Two strategies are offered. In both, *n* = recipe steps of every dish queued up to and including the
order, and work on stations the order does not use never delays it: 10 burgers waiting on the grill do not
delay a shake.

**`simulation`** (default, `app/service/estimator/simulation.go`), O(n · c), *c* = largest station
capacity. It replays the queue in arrival order on each station's slots: a step starts when a slot on its
station is free **and** the dish's previous step is done.

**`bottleneck`** (`app/service/estimator/bottleneck.go`), O(n). No schedule, only totals: a station is busy
until all work queued on it, divided by its capacity. For each step of the order, add the time the dish
still needs after that station; the estimate is the largest result, and never less than the order's
longest dish alone. It is cheaper and easier to reason about, and exact when one station is the only
bottleneck, but optimistic when dishes queue at several stations in turn, because it does not see the
queue forming at the next station.

Worked example (MoonWalk menu, empty kitchen): order 1 = 2 Apollo Burgers + 1 Meteor Fries is ready after
510 s (grill 420 s, then assembly 90 s) with either strategy. Order 2 = 1 Burger + 1 Shake comes after it:

- `simulation`: the burger waits for a grill slot (420 s), cooks 420 s, then assembles, so 930 s; the shake
  uses the free Drinks station.
- `bottleneck`: the grill holds 3 burgers for 2 slots, 3 × 420 / 2 = 630 s, plus 90 s assembly = 720 s.
  It assumes the third burger's grilling is shared between both cooks, which it cannot be.

Adding a strategy means implementing `estimator.Estimator` (a pure function of a snapshot) and registering
it in `estimator.Default()`. `GET /strategies` then lists it, and orders can name it in their `strategy`
field. Every run records its
strategy, so `estimated_total_ms` against `actual_total_ms` shows which one is more accurate for a kitchen.

## What is recorded

Every estimation run writes one row to `estimations` (schema: `pkg/database/schema.sql`):

| Field | Meaning |
|---|---|
| `created_at` | when it ran |
| `strategy` | algorithm used |
| `trigger` | `placed` (order creation) or `poll` (countdown refresh) |
| `order_status` | order status at that moment |
| `backlog_orders`, `backlog_units` | orders and dishes queued ahead |
| `elapsed_ms` | time since the order was placed |
| `remaining_ms` | predicted time left |
| `estimated_total_ms` | elapsed + remaining = predicted placed-to-ready time |
| `actual_total_ms` | real placed-to-ready time, filled when the order becomes `READY` |
| `compute_us` | how long the algorithm took |

Comparing `estimated_total_ms` with `actual_total_ms` shows how accurate the estimates are.

## Part 2: serving other restaurants

- **Tenant per restaurant.** Every table carries `restaurant_id`, every order URL is scoped by it, and an
  order or dish of one restaurant is invisible to another (tested in `TestTenantIsolation`). Each kitchen
  has its own queue.
- **Configuration, not code.** A restaurant is onboarded with `POST /restaurants` (or a JSON seed file,
  see `configs/moonwalk.json`): its stations, capacities, recipes. Nothing about
  MoonWalk is hard-coded.
- **Choice of algorithm** per order, from the registry (`simulation` or `bottleneck`; more can be added).
- **Swappable storage.** Only `pkg/database` knows it is SQLite. Moving to Postgres for production means a
  new `Open` and the schema's DDL. The repositories use standard SQL (partial indexes work in Postgres too).

## Long-running server concerns

- **One database connection, never recycled.** An in-memory SQLite database exists only while a
  connection to it is open, so the pool is pinned to one connection (`pkg/database/sqlite.go` explains
  why). Writes are therefore serialised, which also keeps queue positions consistent under concurrent
  orders (`TestConcurrentOrders`).
- **Transactions are always closed.** `DB.InTx` commits or rolls back on every path, including panics.
  An order and its first estimate are written atomically.
- **Every request has a deadline** (`REQUEST_TIMEOUT`), and every database call takes the request context,
  so a stuck request cannot hold the connection forever.
- **Errors.** Panics are recovered per request; unexpected errors are logged with their cause and
  returned as a generic 500, so internal details never leak.
- **Bounded memory.** A background janitor deletes finished orders, with their items and estimation
  rows (`ON DELETE CASCADE`), after `RETENTION`. Active orders are never deleted. A failed sweep is
  logged and retried on the next tick. Request bodies are capped at 1 MB, and orders and menus have
  size limits.
- **Graceful shutdown.** On SIGINT or SIGTERM the server stops accepting requests and lets in-flight ones
  finish within `SHUTDOWN_TIMEOUT`, then stops the janitor and closes the database.

## Database performance

The countdown poll is the most frequent request, so it is kept to a fixed, small number of indexed
queries whatever the size of the queue or of the day's history. **No query runs inside a loop.**

| Request | Queries |
|---|---|
| poll an active order | order (1) + backlog (1) + record the run (1) |
| poll a finished order | order (1) |
| place an order | order (1) + all its items (1) + backlog + record |
| change status | order (1) + update (1), + actuals (1) on `READY` |
| list estimations | 1 |
| onboard a restaurant | restaurant (1) + all stations (1) + their IDs (1) + all dishes (1) + their IDs (1) + all steps (1) |

- **Joins, not N+1.** An order and its items, and the whole backlog with every item, are each read in
  one `JOIN` query and regrouped in Go (`app/repository/order_repo.go`).
- **Bulk inserts.** Items, stations, dishes and recipe steps are each written with one multi-row
  `INSERT ... VALUES (...), (...)`; new station and dish IDs are read back with one `SELECT` by name.
  The menu limits keep the largest insert (300 dishes x 20 steps x 4 values) under SQLite's 32,766
  values per statement.
- **Kitchen cache.** A restaurant's stations and menu never change after onboarding, so the order
  usecase keeps each restaurant's indexed kitchen in memory after its first order. That removes three
  queries from every request.
- **Partial index.** `idx_orders_active` holds only `PLACED`/`PREPARING` orders, already sorted by arrival. It
  stays small as history grows and the backlog query needs no sort step. The query repeats the index's
  `WHERE` as literals, which SQLite requires before it uses a partial index.
- **Guarded by a test.** `TestQueryPlans` runs `EXPLAIN QUERY PLAN` on the hot queries and fails on any
  full-table `SCAN` or temporary sort B-tree, so a later change cannot silently drop an index.

## Configuration (environment variables)

| Variable | Default | |
|---|---|---|
| `HTTP_PORT` | 8080 | |
| `DB_NAME` | moonwalk | name of the in-memory database |
| `DB_FILE` | empty | store the database in this file (to inspect it with SQLite tools). Empty = in memory |
| `REQUEST_TIMEOUT` | 5s | per-request deadline |
| `SHUTDOWN_TIMEOUT` | 10s | drain time on stop |
| `RETENTION` | 24h | finished orders older than this are deleted |
| `JANITOR_INTERVAL` | 10m | how often the cleanup runs |
| `SEED_FILE` | configs/moonwalk.json | restaurant created at start. Empty = none |

## Code layout

The code is layered as handler, usecase, service, repository and domain:

```
cmd/server/            entry point: wiring, seed, start, graceful shutdown
app/config/            environment configuration
app/di/                builds the object graph
app/router/            Echo server and middleware (recover, body limit, timeout, request log)
app/handler/rest/      HTTP handlers. dto/ holds request/response shapes and input validation
app/usecase/order/     place order, countdown, status changes, recording estimations
app/usecase/restaurant/ onboarding
app/service/estimator/ the estimation strategies (pure, no I/O)
app/service/retention/ background cleanup
app/repository/        all SQL
app/domain/            core types and the order state machine
pkg/database/          in-memory SQLite and schema
pkg/customErrors/      the error type and client-facing messages
tests/integration/     end-to-end tests over HTTP with a real database and a fake clock
```

## Tests

`go test ./...` runs:

- **Estimators**: both strategies against hand-computed kitchens (parallel slots, a capacity-1 bottleneck,
  idle stations, FIFO, started orders, overdue orders), the cases where they differ, plus error cases and
  the registry.
- **Order state machine and input validation.**
- **End to end over HTTP**: the full lifecycle with exact countdowns and audit rows, listing strategies
  and choosing one per order, status rules,
  tenant isolation, error responses and rollback, retention cleanup with cascade, and 40 concurrent
  orders getting consistent queue positions.
- **Janitor shutdown** never hangs, whether or not it was started.
- **Repositories**: hot query plans use their indexes (no table scan, no sort), the largest allowed menu
  is bulk-inserted and read back intact, and joined order reads regroup items correctly.

## Known limits and next steps

- The simulation is a greedy schedule. It does not let a later dish use a slot while an earlier dish is
  waiting on another station, so in kitchens with very uneven recipes it errs slightly long, which suits
  a countdown.
- A `PLACED` order is assumed to start now. If the kitchen is slow to pick orders up, the estimate is
  optimistic until the order starts.
- In-progress orders assume their dishes ran without waiting. Each refresh corrects this.
- Not modelled: capacity that changes during the day (staff shifts, breaks), a station out of service,
  batch cooking (one fryer basket for several portions), and per-dish progress reported by the kitchen.
  Each fits the current model: time-dependent capacity on `Station`, or a learned correction from the
  recorded `actual_total_ms`.
- `bottleneck` is optimistic when dishes queue at several stations in turn (see the worked example). With
  small station capacities, as in most kitchens, `simulation` costs little more, so it stays the default.
- For a multi-instance deployment: Postgres instead of in-memory SQLite, and server-push (SSE) instead of
  polling for the countdown.
