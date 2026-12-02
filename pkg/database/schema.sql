-- All timestamps are Unix milliseconds (INTEGER) and all durations are milliseconds, so no driver
-- time parsing is involved and arithmetic in SQL stays exact.

-- A tenant. Every other table is scoped to a restaurant (Part 2: one deployment, many restaurants).
CREATE TABLE IF NOT EXISTS restaurants (
    id               INTEGER PRIMARY KEY AUTOINCREMENT,
    name             TEXT    NOT NULL UNIQUE,
    default_strategy TEXT    NOT NULL,
    created_at       INTEGER NOT NULL
);

-- A kitchen resource (grill, fryer, ...). capacity = how many dishes it can work on at once.
CREATE TABLE IF NOT EXISTS stations (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    restaurant_id INTEGER NOT NULL REFERENCES restaurants(id) ON DELETE CASCADE,
    name          TEXT    NOT NULL,
    capacity      INTEGER NOT NULL CHECK (capacity > 0),
    UNIQUE (restaurant_id, name)
);

CREATE TABLE IF NOT EXISTS dishes (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    restaurant_id INTEGER NOT NULL REFERENCES restaurants(id) ON DELETE CASCADE,
    name          TEXT    NOT NULL,
    UNIQUE (restaurant_id, name)
);

-- The recipe: steps run in seq order, each on one station.
CREATE TABLE IF NOT EXISTS dish_steps (
    dish_id     INTEGER NOT NULL REFERENCES dishes(id) ON DELETE CASCADE,
    seq         INTEGER NOT NULL,
    station_id  INTEGER NOT NULL REFERENCES stations(id),
    duration_ms INTEGER NOT NULL CHECK (duration_ms > 0),
    PRIMARY KEY (dish_id, seq)
);

CREATE TABLE IF NOT EXISTS orders (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    restaurant_id INTEGER NOT NULL REFERENCES restaurants(id) ON DELETE CASCADE,
    status        TEXT    NOT NULL,
    strategy      TEXT    NOT NULL,
    placed_at     INTEGER NOT NULL,
    started_at    INTEGER,
    finished_at   INTEGER  -- set on READY or CANCELLED
);
-- The backlog query: active orders of one restaurant in arrival order. Partial, so it holds only
-- the few active orders, never the finished history, and is already sorted the way the query
-- reads it (no sort step). The query must repeat this WHERE clause literally to use it.
CREATE INDEX IF NOT EXISTS idx_orders_active ON orders (restaurant_id, placed_at, id)
    WHERE status IN ('PLACED', 'PREPARING');
-- The retention janitor: finished orders by age.
CREATE INDEX IF NOT EXISTS idx_orders_finished ON orders (finished_at);

CREATE TABLE IF NOT EXISTS order_items (
    order_id INTEGER NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    dish_id  INTEGER NOT NULL REFERENCES dishes(id),
    quantity INTEGER NOT NULL CHECK (quantity > 0),
    PRIMARY KEY (order_id, dish_id)
);

-- One row per estimation run (the audit trail the assignment asks for).
--   trigger            why it ran: 'placed' (order creation) or 'poll' (customer refreshed the timer)
--   elapsed_ms         time since the order was placed, at the moment of the run
--   estimated_total_ms elapsed + predicted remaining: the predicted placed->ready duration
--   actual_total_ms    filled in when the order becomes READY, so estimate vs actual can be compared
--   compute_us         how long the algorithm itself took
CREATE TABLE IF NOT EXISTS estimations (
    id                 INTEGER PRIMARY KEY AUTOINCREMENT,
    order_id           INTEGER NOT NULL REFERENCES orders(id) ON DELETE CASCADE,
    restaurant_id      INTEGER NOT NULL,
    strategy           TEXT    NOT NULL,
    trigger            TEXT    NOT NULL,
    order_status       TEXT    NOT NULL,
    backlog_orders     INTEGER NOT NULL,
    backlog_units      INTEGER NOT NULL,
    elapsed_ms         INTEGER NOT NULL,
    remaining_ms       INTEGER NOT NULL,
    estimated_total_ms INTEGER NOT NULL,
    actual_total_ms    INTEGER,
    compute_us         INTEGER NOT NULL,
    created_at         INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_estimations_order ON estimations (order_id, id);
