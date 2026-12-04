package estimator

import (
	"errors"
	"testing"
	"time"

	"github.com/moonwalk/eta/app/domain"
)

// Test kitchen. Expected values below are worked out by hand from these numbers.
//
//	Grill    capacity 2
//	Assembly capacity 1
//	Drinks   capacity 1
//	Burger = Grill 400s -> Assembly 100s   (500s alone)
//	Shake  = Drinks 150s
const (
	grill, assembly, drinks = 1, 2, 3
	burger, shake           = 10, 20
)

var t0 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func sec(n float64) time.Duration { return time.Duration(n * float64(time.Second)) }

func testKitchen() domain.Kitchen {
	return domain.NewKitchen(&domain.Restaurant{
		Stations: []domain.Station{
			{ID: grill, Name: "Grill", Capacity: 2},
			{ID: assembly, Name: "Assembly", Capacity: 1},
			{ID: drinks, Name: "Drinks", Capacity: 1},
		},
		Dishes: []domain.Dish{
			{ID: burger, Name: "Burger", Steps: []domain.DishStep{{StationID: grill, Duration: sec(400)}, {StationID: assembly, Duration: sec(100)}}},
			{ID: shake, Name: "Shake", Steps: []domain.DishStep{{StationID: drinks, Duration: sec(150)}}},
		},
	})
}

func placed(id int64, items ...domain.OrderItem) domain.Order {
	return domain.Order{ID: id, Status: domain.StatusPlaced, Items: items}
}

func item(dish int64, qty int) domain.OrderItem { return domain.OrderItem{DishID: dish, Quantity: qty} }

func snap(backlog ...domain.Order) Snapshot {
	return Snapshot{Now: t0, Kitchen: testKitchen(), Backlog: backlog}
}

func TestSimulation(t *testing.T) {
	startedAgo := func(d time.Duration) *time.Time { s := t0.Add(-d); return &s }

	cases := []struct {
		name    string
		backlog []domain.Order
		target  int64
		want    time.Duration
	}{
		{
			name:    "one dish on an idle kitchen takes its recipe time",
			backlog: []domain.Order{placed(1, item(burger, 1))},
			target:  1, want: sec(500),
		},
		{
			// Both burgers grill in parallel (0-400), then queue for the single assembly slot:
			// 400-500 and 500-600.
			name:    "a capacity-1 station serialises dishes",
			backlog: []domain.Order{placed(1, item(burger, 2))},
			target:  1, want: sec(600),
		},
		{
			// Burger 3 waits for a grill slot (400-800), then assembles 800-900.
			name:    "a third burger waits for a free grill slot",
			backlog: []domain.Order{placed(1, item(burger, 3))},
			target:  1, want: sec(900),
		},
		{
			// The drinks bar is idle, so a shake behind three burgers is still 150s.
			name:    "work on other stations does not delay the order",
			backlog: []domain.Order{placed(1, item(burger, 3)), placed(2, item(shake, 1))},
			target:  2, want: sec(150),
		},
		{
			name:    "orders behind the target do not delay it",
			backlog: []domain.Order{placed(1, item(shake, 1)), placed(2, item(shake, 5))},
			target:  1, want: sec(150),
		},
		{
			// Order 1 started 300s ago: 100s grill and 100s assembly left (ends at 200). Order 2
			// grills on the free slot 0-400, then assembles 400-500.
			name: "a started order only counts its remaining work",
			backlog: []domain.Order{
				{ID: 1, Status: domain.StatusPreparing, StartedAt: startedAgo(sec(300)), Items: []domain.OrderItem{item(burger, 1)}},
				placed(2, item(burger, 1)),
			},
			target: 2, want: sec(500),
		},
		{
			name: "an order past its recipe time has nothing left",
			backlog: []domain.Order{
				{ID: 1, Status: domain.StatusPreparing, StartedAt: startedAgo(sec(900)), Items: []domain.OrderItem{item(burger, 1)}},
			},
			target: 1, want: 0,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Simulation{}.Estimate(snap(tc.backlog...), tc.target)
			if err != nil {
				t.Fatalf("Estimate: %v", err)
			}
			if got.Remaining != tc.want {
				t.Errorf("got %v, want %v", got.Remaining, tc.want)
			}
		})
	}
}

func TestEstimatorErrors(t *testing.T) {
	for _, e := range Default().List() {
		t.Run(e.Name(), func(t *testing.T) {
			if _, err := e.Estimate(snap(placed(1, item(shake, 1))), 99); !errors.Is(err, ErrOrderNotInBacklog) {
				t.Errorf("missing order: got %v, want ErrOrderNotInBacklog", err)
			}
			if _, err := e.Estimate(snap(placed(1, item(777, 1))), 1); err == nil {
				t.Error("unknown dish: want an error")
			}
		})
	}
}

func TestRegistry(t *testing.T) {
	r := Default()
	var names []string
	for _, e := range r.List() {
		names = append(names, e.Name())
	}
	if want := []string{NameBottleneck, NameSimulation}; len(names) != 2 || names[0] != want[0] || names[1] != want[1] {
		t.Errorf("List = %v, want %v", names, want)
	}
	if _, ok := r.Get("nope"); ok {
		t.Error("unknown name must not resolve")
	}
}
