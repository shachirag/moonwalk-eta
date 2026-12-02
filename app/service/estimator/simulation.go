package estimator

import (
	"fmt"
	"time"
)

// Simulation replays the backlog on the real kitchen layout.
//
// Every station has Capacity slots (two grill cooks = two slots). For each slot we remember when
// it becomes free, as a time from now. Orders are taken in arrival order, their dishes one by one,
// and each dish's steps in recipe order. For every step:
//
//  1. pick the slot on its station that is free first;
//  2. the step starts when that slot is free AND the dish's previous step is done;
//  3. the slot is busy until the step ends.
//
// The order is ready when its last dish is done. Orders placed after it cannot delay it (the
// kitchen is first-in first-out), so the replay stops at the order.
//
// Example: Grill has 2 slots, both free. Two burgers (Grill 400s) arrive: the first takes slot 1
// (0-400s), the second slot 2 (0-400s). A third burger waits for the first free slot: 400-800s.
//
// This is a greedy schedule: a later dish never uses a slot during a gap left by an earlier dish
// that was waiting on another station. In kitchens with very uneven recipes it errs slightly
// long, which suits a countdown (better early than late).
type Simulation struct{}

func (Simulation) Name() string { return NameSimulation }

func (Simulation) Description() string {
	return "Accurate: replays the queue on each station with its real capacity, so bottleneck stations are accounted for."
}

func (Simulation) Estimate(s Snapshot, orderID int64) (Result, error) {
	if _, err := targetIndex(s.Backlog, orderID); err != nil {
		return Result{}, err
	}

	// slotFreeAt[station][i] = when slot i of that station becomes free. All slots start free (0).
	slotFreeAt := make(map[int64][]time.Duration, len(s.Kitchen.Stations))
	for id, st := range s.Kitchen.Stations {
		slotFreeAt[id] = make([]time.Duration, st.Capacity)
	}

	for _, o := range s.Backlog {
		dishes, err := remainingWork(o, s.Kitchen, s.Now)
		if err != nil {
			return Result{}, err
		}

		var orderDone time.Duration // when the order's last dish is done
		for _, steps := range dishes {
			var dishDone time.Duration // when this dish's previous step is done
			for _, st := range steps {
				slots, ok := slotFreeAt[st.station]
				if !ok {
					return Result{}, fmt.Errorf("station %d has no slots", st.station)
				}
				i := earliestFreeSlot(slots)
				start := max(slots[i], dishDone)
				end := start + st.duration
				slots[i] = end
				dishDone = end
			}
			orderDone = max(orderDone, dishDone)
		}

		if o.ID == orderID {
			return Result{Remaining: orderDone}, nil
		}
	}
	return Result{}, ErrOrderNotInBacklog // unreachable: targetIndex found it
}

// earliestFreeSlot returns the index of the slot that becomes free first.
func earliestFreeSlot(slots []time.Duration) int {
	best := 0
	for i := range slots {
		if slots[i] < slots[best] {
			best = i
		}
	}
	return best
}
