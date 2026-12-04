package estimator

import (
	"fmt"
	"time"
)

// Bottleneck estimates from workload totals instead of a schedule: an order is ready when the
// busiest station it needs has cleared the queue, plus whatever its dish still has to do after
// that station.
//
// For each station, "busy until" = all work queued on it up to and including the order, divided
// by its capacity. For every step of every dish in the order:
//
//	candidate = busyUntil(step's station) + the dish's remaining steps after this one
//
// The estimate is the largest candidate, and never less than the order's longest dish on its own
// (a dish cannot be split between two cooks).
//
// Example (Grill capacity 2, Assembly capacity 1, Burger = Grill 400s -> Assembly 100s), three
// burgers: Grill is busy until 3 x 400 / 2 = 600s, plus 100s of assembly = 700s. The simulation
// says 900s, because it also sees the burgers queuing at the single assembly slot one after the
// other. So this strategy is optimistic when dishes queue at several stations in turn, and exact
// when one station is the only bottleneck.
//
// Cost: O(n + d), n = recipe steps queued up to the order, d = steps of the order itself. It adds
// up durations once and keeps no per-slot state, unlike Simulation's O(n * c).
type Bottleneck struct{}

func (Bottleneck) Name() string { return NameBottleneck }

func (Bottleneck) Description() string {
	return "Fast: busiest station's queue divided by its capacity. Optimistic when dishes queue at several stations."
}

func (Bottleneck) Estimate(s Snapshot, orderID int64) (Result, error) {
	idx, err := targetIndex(s.Backlog, orderID)
	if err != nil {
		return Result{}, err
	}

	// Total remaining work per station, over the target and every order before it (FIFO).
	work := make(map[int64]time.Duration, len(s.Kitchen.Stations))
	var target [][]step
	for _, o := range s.Backlog[:idx+1] {
		dishes, err := remainingWork(o, s.Kitchen, s.Now)
		if err != nil {
			return Result{}, err
		}
		for _, steps := range dishes {
			for _, st := range steps {
				work[st.station] += st.duration
			}
		}
		target = dishes // after the loop: the target order's own dishes
	}

	var remaining time.Duration
	for _, steps := range target {
		// Walk the recipe backwards so "after" is the time of the steps that follow this one.
		var after time.Duration
		for i := len(steps) - 1; i >= 0; i-- {
			st := steps[i]
			capacity := s.Kitchen.Stations[st.station].Capacity
			if capacity < 1 {
				return Result{}, fmt.Errorf("station %d has no capacity", st.station)
			}
			busyUntil := work[st.station] / time.Duration(capacity)
			remaining = max(remaining, busyUntil+after)
			after += st.duration
		}
		remaining = max(remaining, after) // after now holds the whole dish
	}
	return Result{Remaining: remaining}, nil
}
