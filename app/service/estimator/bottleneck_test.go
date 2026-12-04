package estimator

import (
	"testing"
	"time"

	"github.com/moonwalk/eta/app/domain"
)

// Same test kitchen as TestSimulation: Grill capacity 2, Assembly capacity 1, Drinks capacity 1,
// Burger = Grill 400s -> Assembly 100s, Shake = Drinks 150s. Where the simulation gives a different
// answer, the comment says so.
func TestBottleneck(t *testing.T) {
	startedAgo := func(d time.Duration) *time.Time { s := t0.Add(-d); return &s }

	cases := []struct {
		name    string
		backlog []domain.Order
		target  int64
		want    time.Duration
	}{
		{
			// Grill busy until 400/2 = 200s, +100s assembly = 300s; but one burger alone takes 500s.
			name:    "never less than the dish's own recipe time",
			backlog: []domain.Order{placed(1, item(burger, 1))},
			target:  1, want: sec(500),
		},
		{
			// Grill busy until 1200/2 = 600s, +100s assembly = 700s. Simulation: 900s, since the
			// burgers also queue one by one at the single assembly slot.
			name:    "the busiest station plus the rest of the dish",
			backlog: []domain.Order{placed(1, item(burger, 3))},
			target:  1, want: sec(700),
		},
		{
			// Two shakes on one drinks slot: 300/1 = 300s. Same as the simulation.
			name:    "a capacity-1 station adds up the queue",
			backlog: []domain.Order{placed(1, item(shake, 1)), placed(2, item(shake, 1))},
			target:  2, want: sec(300),
		},
		{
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
			// Order 1 has 100s grill and 100s assembly left. Grill: (100 + 400)/2 = 250s + 100s =
			// 350s; Assembly: (100 + 100)/1 = 200s; the burger alone is 500s.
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
			got, err := Bottleneck{}.Estimate(snap(tc.backlog...), tc.target)
			if err != nil {
				t.Fatalf("Estimate: %v", err)
			}
			if got.Remaining != tc.want {
				t.Errorf("got %v, want %v", got.Remaining, tc.want)
			}
		})
	}
}
