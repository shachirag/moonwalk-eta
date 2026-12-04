package integration

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"
)

// TestListStrategies: GET /strategies names every strategy an order may choose and marks the default.
func TestListStrategies(t *testing.T) {
	e := newEnv(t)
	var out []struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Default     bool   `json:"default"`
	}
	e.mustCall(http.StatusOK, http.MethodGet, "/strategies", nil, &out)
	if len(out) != 2 || out[0].Name != "bottleneck" || out[1].Name != "simulation" {
		t.Fatalf("strategies %+v, want bottleneck and simulation", out)
	}
	if out[0].Default || !out[1].Default {
		t.Errorf("default must be simulation only: %+v", out)
	}
	for _, s := range out {
		if s.Description == "" {
			t.Errorf("%s has no description", s.Name)
		}
	}
}

// TestStrategyChoice: an order placed with "bottleneck" keeps that strategy on every refresh and in
// every record, while a default order in the same kitchen uses the simulation.
func TestStrategyChoice(t *testing.T) {
	e := newEnv(t)
	r := e.createRestaurant("Diner")
	burger := r.dish("Burger")

	// Grill busy until 2 x 400 / 2 = 400s, +100s assembly = 500s. (The simulation says 600s: the
	// second burger waits for the single assembly slot.)
	fast := e.place(r.ID, "bottleneck", [2]int64{burger, 2})
	if fast.Strategy != "bottleneck" || fast.RemainingSeconds != 500 {
		t.Fatalf("bottleneck order: %+v", fast)
	}
	if got := e.eta(r.ID, fast.OrderID); got.Strategy != "bottleneck" || got.RemainingSeconds != 500 {
		t.Errorf("bottleneck refresh: %+v", got)
	}
	recs := e.estimations(r.ID, fast.OrderID)
	if len(recs) != 2 {
		t.Fatalf("%d records, want 2 (placed + poll)", len(recs))
	}
	for _, rec := range recs {
		if rec.Strategy != "bottleneck" {
			t.Errorf("record strategy %q, want bottleneck", rec.Strategy)
		}
	}

	// Default order behind it, simulated: grill 400-800 (both slots busy until 400), then assembly
	// once the slot is free (600) and the grill is done (800): 800-900.
	slow := e.place(r.ID, "", [2]int64{burger, 1})
	if slow.Strategy != "simulation" || slow.RemainingSeconds != 900 {
		t.Errorf("default order: %+v", slow)
	}
}

// TestOrderLifecycle follows two orders from placement to READY and checks every countdown value
// and every recorded estimation against hand-computed numbers.
func TestOrderLifecycle(t *testing.T) {
	e := newEnv(t)
	r := e.createRestaurant("Diner")
	burger := r.dish("Burger")

	// A alone: grill 0-400, assembly 400-500.
	a := e.place(r.ID, "", [2]int64{burger, 1})
	if a.RemainingSeconds != 500 || a.Strategy != "simulation" || a.Status != "PLACED" {
		t.Fatalf("order A: %+v", a)
	}
	if !a.EstimatedReadyAt.Equal(a.ServerTime.Add(500 * time.Second)) {
		t.Errorf("ready_at %v is not server_time + remaining", a.EstimatedReadyAt)
	}

	// B behind A: its burgers grill 0-400 (free slot) and 400-800, assemble 500-600 and 800-900.
	b := e.place(r.ID, "", [2]int64{burger, 2})
	if b.RemainingSeconds != 900 {
		t.Fatalf("order B remaining %d, want 900", b.RemainingSeconds)
	}

	// The kitchen starts A after 100s; 200s later A has 300s left.
	e.clock.Advance(100 * time.Second)
	e.setStatus(r.ID, a.OrderID, "PREPARING")
	e.clock.Advance(200 * time.Second)
	if got := e.eta(r.ID, a.OrderID); got.RemainingSeconds != 300 || got.Status != "PREPARING" {
		t.Fatalf("A while preparing: %+v", got)
	}

	// The kitchen marks A ready 600s after it was placed: actual = 600s.
	e.clock.Advance(300 * time.Second)
	e.setStatus(r.ID, a.OrderID, "READY")

	// A finished: the countdown is 0 and no estimator runs (no new record).
	before := len(e.estimations(r.ID, a.OrderID))
	if got := e.eta(r.ID, a.OrderID); got.RemainingSeconds != 0 || got.Status != "READY" {
		t.Fatalf("A after ready: %+v", got)
	}
	if after := len(e.estimations(r.ID, a.OrderID)); after != before {
		t.Errorf("finished order recorded %d new estimations", after-before)
	}

	// A's audit trail: one placement run and one poll, both with the actual duration filled in.
	recs := e.estimations(r.ID, a.OrderID)
	if len(recs) != 2 {
		t.Fatalf("A has %d estimations, want 2", len(recs))
	}
	placed, poll := recs[0], recs[1]
	if placed.Trigger != "placed" || placed.EstimatedTotalSeconds != 500 || placed.ElapsedSeconds != 0 || placed.OrderStatus != "PLACED" {
		t.Errorf("placement record: %+v", placed)
	}
	if poll.Trigger != "poll" || poll.ElapsedSeconds != 300 || poll.RemainingSeconds != 300 || poll.EstimatedTotalSeconds != 600 || poll.OrderStatus != "PREPARING" {
		t.Errorf("poll record: %+v", poll)
	}
	for _, rec := range recs {
		if rec.ActualTotalSeconds == nil || *rec.ActualTotalSeconds != 600 {
			t.Errorf("actual not recorded: %+v", rec)
		}
		if rec.Strategy != "simulation" {
			t.Errorf("strategy %q", rec.Strategy)
		}
	}

	// B's placement saw one order (one dish) ahead of it.
	if rec := e.estimations(r.ID, b.OrderID)[0]; rec.BacklogOrders != 1 || rec.BacklogUnits != 1 {
		t.Errorf("B backlog: %+v", rec)
	}
}

func TestStatusRules(t *testing.T) {
	e := newEnv(t)
	r := e.createRestaurant("Diner")
	o := e.place(r.ID, "", [2]int64{r.dish("Shake"), 1})
	path := fmt.Sprintf("/restaurants/%d/orders/%d/status", r.ID, o.OrderID)

	cases := []struct {
		status string
		want   int
	}{
		{"READY", http.StatusBadRequest}, // must be PREPARING first
		{"COOKING", http.StatusBadRequest},
		{"preparing", http.StatusOK}, // case-insensitive
		{"PLACED", http.StatusBadRequest},
		{"READY", http.StatusOK},
		{"CANCELLED", http.StatusBadRequest}, // READY is final
	}
	for _, tc := range cases {
		if status, env := e.call(http.MethodPatch, path, map[string]string{"status": tc.status}, nil); status != tc.want {
			t.Errorf("-> %s: status %d, want %d (%+v)", tc.status, status, tc.want, env.Error)
		}
	}
}

// TestTenantIsolation: one restaurant can neither see another's orders nor order its dishes.
func TestTenantIsolation(t *testing.T) {
	e := newEnv(t)
	moon := e.createRestaurant("MoonWalk")
	mars := e.createRestaurant("MarsBar")
	o := e.place(moon.ID, "", [2]int64{moon.dish("Shake"), 1})

	if status, _ := e.call(http.MethodGet, fmt.Sprintf("/restaurants/%d/orders/%d/eta", mars.ID, o.OrderID), nil, nil); status != http.StatusNotFound {
		t.Errorf("other restaurant's order: status %d, want 404", status)
	}
	status, env := e.call(http.MethodPost, fmt.Sprintf("/restaurants/%d/orders", mars.ID),
		map[string]any{"items": []map[string]any{{"dish_id": moon.dish("Shake"), "quantity": 1}}}, nil)
	if status != http.StatusBadRequest || env.Error.Message != "Dish does not belong to this restaurant" {
		t.Errorf("other restaurant's dish: %d %+v", status, env.Error)
	}

	// Each kitchen has its own queue: a busy MoonWalk does not slow MarsBar down.
	e.place(moon.ID, "", [2]int64{moon.dish("Burger"), 5})
	if got := e.place(mars.ID, "", [2]int64{mars.dish("Burger"), 1}); got.RemainingSeconds != 500 {
		t.Errorf("MarsBar burger: %d, want 500", got.RemainingSeconds)
	}
}

func TestErrors(t *testing.T) {
	e := newEnv(t)
	r := e.createRestaurant("Diner")
	orders := fmt.Sprintf("/restaurants/%d/orders", r.ID)

	cases := []struct {
		name         string
		method, path string
		body         any
		status       int
		code         string
	}{
		{"unknown restaurant", http.MethodGet, "/restaurants/999", nil, 404, "NOT_FOUND"},
		{"non-numeric id", http.MethodGet, "/restaurants/abc", nil, 400, "VALIDATION_FAILED"},
		{"unknown order", http.MethodGet, orders + "/999/eta", nil, 404, "NOT_FOUND"},
		{"malformed json", http.MethodPost, orders, `{"items":`, 400, "VALIDATION_FAILED"},
		{"empty order", http.MethodPost, orders, map[string]any{"items": []any{}}, 400, "VALIDATION_FAILED"},
		{"unknown strategy", http.MethodPost, orders, map[string]any{"items": []map[string]any{{"dish_id": r.dish("Shake"), "quantity": 1}}, "strategy": "magic"}, 400, "VALIDATION_FAILED"},
		{"order at unknown restaurant", http.MethodPost, "/restaurants/999/orders", map[string]any{"items": []map[string]any{{"dish_id": 1, "quantity": 1}}}, 404, "NOT_FOUND"},
		{"unknown route", http.MethodGet, "/nope", nil, 404, "NOT_FOUND"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, env := e.call(tc.method, tc.path, tc.body, nil)
			if status != tc.status || env.Success || env.Error == nil || env.Error.Code != tc.code {
				t.Errorf("got %d %+v, want %d %s", status, env.Error, tc.status, tc.code)
			}
		})
	}

	// Same name twice is a conflict, and nothing of the second attempt is stored.
	status, _ := e.call(http.MethodPost, "/restaurants", map[string]any{
		"name":     "Diner",
		"stations": []map[string]any{{"name": "Grill", "capacity": 1}},
		"dishes":   []map[string]any{{"name": "X", "steps": []map[string]any{{"station": "Grill", "duration_seconds": 1}}}},
	}, nil)
	if status != http.StatusConflict {
		t.Errorf("duplicate restaurant: %d, want 409", status)
	}
	var stations int
	if err := e.container.DB.Get(&stations, `SELECT COUNT(*) FROM stations`); err != nil || stations != 3 {
		t.Errorf("rolled-back create left stations: %d (%v)", stations, err)
	}
}

// TestRetention: the janitor deletes finished orders past the window, with their estimations,
// and never touches active orders.
func TestRetention(t *testing.T) {
	e := newEnv(t)
	r := e.createRestaurant("Diner")
	shake := r.dish("Shake")

	done := e.place(r.ID, "", [2]int64{shake, 1})
	e.setStatus(r.ID, done.OrderID, "PREPARING")
	e.setStatus(r.ID, done.OrderID, "READY")
	active := e.place(r.ID, "", [2]int64{shake, 1})

	if n := e.container.Janitor.RunOnce(context.Background()); n != 0 {
		t.Fatalf("deleted %d orders inside the retention window", n)
	}
	e.clock.Advance(2 * time.Hour) // retention is 1h in tests
	if n := e.container.Janitor.RunOnce(context.Background()); n != 1 {
		t.Fatalf("deleted %d orders, want 1", n)
	}

	if status, _ := e.call(http.MethodGet, fmt.Sprintf("/restaurants/%d/orders/%d/eta", r.ID, done.OrderID), nil, nil); status != http.StatusNotFound {
		t.Errorf("purged order still readable: %d", status)
	}
	var orphans int
	if err := e.container.DB.Get(&orphans, `SELECT COUNT(*) FROM estimations WHERE order_id = ?`, done.OrderID); err != nil || orphans != 0 {
		t.Errorf("estimations of purged order left: %d (%v)", orphans, err)
	}
	if got := e.eta(r.ID, active.OrderID); got.Status != "PLACED" {
		t.Errorf("active order: %+v", got)
	}
}

// TestConcurrentOrders: many customers ordering at once all get an answer, every order is
// recorded exactly once, and queue positions are consistent (no two orders saw the same backlog).
func TestConcurrentOrders(t *testing.T) {
	e := newEnv(t)
	r := e.createRestaurant("Busy Diner")
	shake := r.dish("Shake")

	const n = 40
	var wg sync.WaitGroup
	results := make([]int64, n)
	errs := make(chan string, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			var out eta
			status, env := e.call(http.MethodPost, fmt.Sprintf("/restaurants/%d/orders", r.ID),
				map[string]any{"items": []map[string]any{{"dish_id": shake, "quantity": 1}}}, &out)
			if status != http.StatusCreated {
				errs <- fmt.Sprintf("status %d %+v", status, env.Error)
				return
			}
			results[i] = out.RemainingSeconds
		}(i)
	}
	wg.Wait()
	close(errs)
	for msg := range errs {
		t.Error(msg)
	}

	// One drinks slot, 150s per shake: the k-th order placed waits k*150s. Every position 1..n
	// must appear exactly once.
	seen := make(map[int64]bool, n)
	for _, rem := range results {
		if rem%150 != 0 || rem < 150 || rem > 150*n || seen[rem] {
			t.Fatalf("inconsistent queue positions: %v", results)
		}
		seen[rem] = true
	}

	var recs int
	if err := e.container.DB.Get(&recs, `SELECT COUNT(*) FROM estimations WHERE trigger = 'placed'`); err != nil || recs != n {
		t.Errorf("placement records: %d, want %d (%v)", recs, n, err)
	}
}
