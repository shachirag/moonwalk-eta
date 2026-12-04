// Package estimator predicts how long until an order is ready, given the kitchen and its backlog.
//
// Two strategies are offered (n = recipe steps queued up to the order, c = largest station
// capacity):
//   - "simulation" (default), O(n * c): schedules every queued dish on its stations' slots, in
//     arrival order. Accurate.
//   - "bottleneck", O(n): the busiest station's queue divided by its capacity. Cheaper and simpler,
//     but optimistic when dishes queue at several stations in turn.
//
// Both are recorded in the estimations table, so their accuracy can be compared on real orders.
//
// Estimators are pure functions of a Snapshot: they do no I/O, hold no state and are safe for
// concurrent use. The usecase layer builds the snapshot from the database and records each run.
// A new strategy is added by implementing Estimator and registering it in Default.
package estimator

import (
	"errors"
	"fmt"
	"sort"
	"time"

	"github.com/moonwalk/eta/app/domain"
)

// Strategy names, as stored on orders and in estimation records.
const (
	NameSimulation = "simulation" // default: accurate schedule
	NameBottleneck = "bottleneck" // cheaper, optimistic
)

// ErrOrderNotInBacklog means the order asked about is not among the snapshot's active orders.
var ErrOrderNotInBacklog = errors.New("order is not in the active backlog")

// Snapshot is everything an estimator may look at, frozen at one instant.
type Snapshot struct {
	Now     time.Time
	Kitchen domain.Kitchen
	// Backlog is every active (PLACED or PREPARING) order of the restaurant in arrival order. The
	// kitchen is assumed to work first-in first-out, so only orders before the target delay it.
	Backlog []domain.Order
}

// Result is a prediction.
type Result struct {
	// Remaining is the predicted time from Snapshot.Now until the order is ready.
	Remaining time.Duration
}

// Estimator is one estimation strategy.
type Estimator interface {
	Name() string
	Description() string
	Estimate(s Snapshot, orderID int64) (Result, error)
}

// Registry is the set of strategies a deployment offers.
type Registry struct {
	byName map[string]Estimator
}

// NewRegistry registers the given estimators by name.
func NewRegistry(estimators ...Estimator) *Registry {
	r := &Registry{byName: make(map[string]Estimator, len(estimators))}
	for _, e := range estimators {
		r.byName[e.Name()] = e
	}
	return r
}

// Default is the registry with every built-in strategy.
func Default() *Registry {
	return NewRegistry(Simulation{}, Bottleneck{})
}

// Get returns the strategy called name.
func (r *Registry) Get(name string) (Estimator, bool) {
	e, ok := r.byName[name]
	return e, ok
}

// List returns every strategy, sorted by name.
func (r *Registry) List() []Estimator {
	out := make([]Estimator, 0, len(r.byName))
	for _, e := range r.byName {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out
}

// step is one piece of remaining work on one station.
type step struct {
	station  int64
	duration time.Duration
}

// remainingWork expands an order into its individual dishes ("units"), each a list of the steps
// still to do. For an order the kitchen has started, the time since StartedAt is taken off each
// unit's steps from the front. This assumes the started units ran without waiting, which is
// optimistic for a busy kitchen; the estimate corrects itself on the next refresh because the
// order's elapsed time keeps growing while its steps do not shrink below zero.
func remainingWork(o domain.Order, k domain.Kitchen, now time.Time) ([][]step, error) {
	var done time.Duration
	if o.Status == domain.StatusPreparing && o.StartedAt != nil && now.After(*o.StartedAt) {
		done = now.Sub(*o.StartedAt)
	}

	units := make([][]step, 0, o.Units())
	for _, item := range o.Items {
		dish, ok := k.Dishes[item.DishID]
		if !ok {
			return nil, fmt.Errorf("order %d: dish %d is not on the menu", o.ID, item.DishID)
		}
		for q := 0; q < item.Quantity; q++ {
			left := done
			steps := make([]step, 0, len(dish.Steps))
			for _, s := range dish.Steps {
				if _, ok := k.Stations[s.StationID]; !ok {
					return nil, fmt.Errorf("dish %d: station %d is not in the kitchen", dish.ID, s.StationID)
				}
				d := s.Duration
				if left >= d {
					left -= d
					continue // this step is already finished
				}
				d -= left
				left = 0
				steps = append(steps, step{station: s.StationID, duration: d})
			}
			units = append(units, steps)
		}
	}
	return units, nil
}

// targetIndex returns the position of orderID in the backlog.
func targetIndex(backlog []domain.Order, orderID int64) (int, error) {
	for i, o := range backlog {
		if o.ID == orderID {
			return i, nil
		}
	}
	return -1, ErrOrderNotInBacklog
}
