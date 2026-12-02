// Package order places orders, computes their countdowns and moves them through the kitchen.
//
// Every estimation run is written to the estimations table (strategy, timings, backlog size,
// result), and the real duration is added when the order becomes READY, so predictions can be
// compared with reality.
//
// Database cost per request (the countdown poll is by far the most frequent call):
//
//	poll of an active order   order (1) + backlog (1) + record (1)
//	poll of a finished order  order (1)
//	place                     order + items (2 inserts) + backlog + record
//	status change             order (1) + update (1) + actuals (1, READY only)
//	estimations               1
//
// No query runs inside a loop, and the restaurant's kitchen comes from memory after its first use.
package order

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/moonwalk/eta/app/domain"
	"github.com/moonwalk/eta/app/handler/rest/dto"
	"github.com/moonwalk/eta/app/repository"
	"github.com/moonwalk/eta/app/service/estimator"
	"github.com/moonwalk/eta/pkg/customErrors"
	"github.com/moonwalk/eta/pkg/database"
)

// ETA is a countdown value for one order.
type ETA struct {
	Order     domain.Order
	Remaining time.Duration
	ReadyAt   time.Time
	Now       time.Time
}

type Usecase interface {
	// Place creates an order and its first estimate atomically. req must already be validated.
	Place(ctx context.Context, restaurantID int64, req dto.PlaceOrderRequest) (*ETA, error)
	// ETA re-estimates an active order (and records the run). A finished order returns its final
	// state without running an estimator.
	ETA(ctx context.Context, restaurantID, orderID int64) (*ETA, error)
	UpdateStatus(ctx context.Context, restaurantID, orderID int64, status domain.OrderStatus) (*domain.Order, error)
	Estimations(ctx context.Context, restaurantID, orderID int64) ([]domain.Estimation, error)
}

type usecase struct {
	db          *database.DB
	restaurants repository.RestaurantRepository
	orders      repository.OrderRepository
	estimations repository.EstimationRepository
	registry    *estimator.Registry
	clock       domain.Clock

	// kitchens caches each restaurant's kitchen, by restaurant ID, so it is read from the database
	// only once. A restaurant's stations and menu never change once it is created (there is no
	// update or delete), so an entry never goes stale. If restaurant updates are ever added, they
	// must delete the entry. The mutex makes the map safe for concurrent requests.
	kitchensMu sync.Mutex
	kitchens   map[int64]*kitchenEntry
}

type kitchenEntry struct {
	restaurant *domain.Restaurant // read-only, shared between requests
	kitchen    domain.Kitchen
}

// New wires the usecase.
func New(db *database.DB, restaurants repository.RestaurantRepository, orders repository.OrderRepository,
	estimations repository.EstimationRepository, registry *estimator.Registry, clock domain.Clock) Usecase {
	return &usecase{db: db, restaurants: restaurants, orders: orders, estimations: estimations,
		registry: registry, clock: clock, kitchens: make(map[int64]*kitchenEntry)}
}

func (u *usecase) Place(ctx context.Context, restaurantID int64, req dto.PlaceOrderRequest) (*ETA, error) {
	var eta *ETA
	err := u.db.InTx(ctx, func(tx *sqlx.Tx) error {
		k, err := u.loadKitchen(ctx, tx, restaurantID)
		if err != nil {
			return err
		}

		strategy := req.Strategy
		if strategy == "" {
			strategy = k.restaurant.DefaultStrategy
		}
		est, ok := u.registry.Get(strategy)
		if !ok {
			return customErrors.Validation(customErrors.MsgUnknownStrategy).WithDetails(map[string]any{"strategy": strategy})
		}

		o := domain.Order{RestaurantID: restaurantID, Status: domain.StatusPlaced, Strategy: strategy, PlacedAt: u.clock.Now()}
		for _, it := range req.Items {
			if _, ok := k.kitchen.Dishes[it.DishID]; !ok {
				return customErrors.Validation(customErrors.MsgUnknownDish).WithDetails(map[string]any{"dish_id": it.DishID})
			}
			o.Items = append(o.Items, domain.OrderItem{DishID: it.DishID, Quantity: it.Quantity})
		}
		if err := u.orders.Create(ctx, tx, &o); err != nil {
			return err
		}

		backlog, err := u.orders.ListActive(ctx, tx, restaurantID)
		if err != nil {
			return err
		}
		eta, err = u.estimate(ctx, tx, k.kitchen, o, backlog, est, domain.TriggerPlaced)
		return err
	})
	if err != nil {
		return nil, customErrors.As(err)
	}
	return eta, nil
}

func (u *usecase) ETA(ctx context.Context, restaurantID, orderID int64) (*ETA, error) {
	o, err := u.loadOrder(ctx, nil, restaurantID, orderID)
	if err != nil {
		return nil, err
	}

	// A finished order: countdown is 0, nothing to estimate.
	if !o.Status.IsActive() {
		now := u.clock.Now()
		readyAt := now
		if o.FinishedAt != nil {
			readyAt = *o.FinishedAt
		}
		return &ETA{Order: *o, Remaining: 0, ReadyAt: readyAt, Now: now}, nil
	}

	k, err := u.loadKitchen(ctx, nil, restaurantID)
	if err != nil {
		return nil, err
	}
	backlog, err := u.orders.ListActive(ctx, nil, restaurantID)
	if err != nil {
		return nil, customErrors.As(err)
	}
	est, ok := u.registry.Get(o.Strategy)
	if !ok {
		// The order's strategy was removed from this deployment after it was placed; fall back
		// rather than leave the customer without a countdown.
		est, _ = u.registry.Get(estimator.NameSimulation)
	}
	eta, err := u.estimate(ctx, nil, k.kitchen, *o, backlog, est, domain.TriggerPoll)
	if err != nil {
		return nil, customErrors.As(err)
	}
	return eta, nil
}

// estimate runs est for order o against the restaurant's current backlog (which contains o) and
// records the run.
func (u *usecase) estimate(ctx context.Context, tx *sqlx.Tx, kitchen domain.Kitchen, o domain.Order,
	backlog []domain.Order, est estimator.Estimator, trigger string) (*ETA, error) {
	now := u.clock.Now()
	started := time.Now()
	res, err := est.Estimate(estimator.Snapshot{Now: now, Kitchen: kitchen, Backlog: backlog}, o.ID)
	compute := time.Since(started)
	if err != nil {
		return nil, err
	}

	elapsed := max(now.Sub(o.PlacedAt), 0)
	aheadOrders, aheadUnits := 0, 0
	for _, b := range backlog {
		if b.ID == o.ID {
			break
		}
		aheadOrders++
		aheadUnits += b.Units()
	}

	rec := domain.Estimation{
		OrderID:        o.ID,
		RestaurantID:   o.RestaurantID,
		Strategy:       est.Name(),
		Trigger:        trigger,
		OrderStatus:    o.Status,
		BacklogOrders:  aheadOrders,
		BacklogUnits:   aheadUnits,
		Elapsed:        elapsed,
		Remaining:      res.Remaining,
		EstimatedTotal: elapsed + res.Remaining,
		Compute:        compute,
		CreatedAt:      now,
	}
	if err := u.estimations.Insert(ctx, tx, &rec); err != nil {
		return nil, err
	}
	return &ETA{Order: o, Remaining: res.Remaining, ReadyAt: now.Add(res.Remaining), Now: now}, nil
}

func (u *usecase) UpdateStatus(ctx context.Context, restaurantID, orderID int64, status domain.OrderStatus) (*domain.Order, error) {
	var out *domain.Order
	err := u.db.InTx(ctx, func(tx *sqlx.Tx) error {
		o, err := u.loadOrder(ctx, tx, restaurantID, orderID)
		if err != nil {
			return err
		}
		if !o.Status.CanMoveTo(status) {
			return customErrors.Validation(customErrors.MsgInvalidStatusChange).
				WithDetails(map[string]any{"from": o.Status, "to": status})
		}

		now := u.clock.Now()
		o.Status = status
		switch status {
		case domain.StatusPreparing:
			o.StartedAt = &now
		case domain.StatusReady, domain.StatusCancelled:
			o.FinishedAt = &now
		}
		if err := u.orders.UpdateStatus(ctx, tx, o); err != nil {
			return err
		}
		if status == domain.StatusReady {
			if err := u.estimations.SetActual(ctx, tx, o.ID, now.Sub(o.PlacedAt)); err != nil {
				return err
			}
		}
		out = o
		return nil
	})
	if err != nil {
		return nil, customErrors.As(err)
	}
	return out, nil
}

// Estimations needs one query: every order has at least its placement run, so no rows means no
// such order for this restaurant.
func (u *usecase) Estimations(ctx context.Context, restaurantID, orderID int64) ([]domain.Estimation, error) {
	es, err := u.estimations.ListByOrder(ctx, nil, restaurantID, orderID)
	if err != nil {
		return nil, customErrors.As(err)
	}
	if len(es) == 0 {
		return nil, customErrors.NotFound(customErrors.MsgOrderNotFound)
	}
	return es, nil
}

// loadKitchen returns the restaurant and its kitchen: from the cache if it is there, otherwise
// from the database (and then it is cached).
func (u *usecase) loadKitchen(ctx context.Context, tx *sqlx.Tx, id int64) (*kitchenEntry, error) {
	u.kitchensMu.Lock()
	entry, found := u.kitchens[id]
	u.kitchensMu.Unlock()
	if found {
		return entry, nil
	}

	rest, err := u.restaurants.Get(ctx, tx, id)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, customErrors.NotFound(customErrors.MsgRestaurantNotFound)
	}
	if err != nil {
		return nil, err
	}
	entry = &kitchenEntry{restaurant: rest, kitchen: domain.NewKitchen(rest)}

	// Two requests may both miss the cache and both load; they load the same data, so either
	// one being stored is fine.
	u.kitchensMu.Lock()
	u.kitchens[id] = entry
	u.kitchensMu.Unlock()
	return entry, nil
}

func (u *usecase) loadOrder(ctx context.Context, tx *sqlx.Tx, restaurantID, orderID int64) (*domain.Order, error) {
	o, err := u.orders.Get(ctx, tx, restaurantID, orderID)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, customErrors.NotFound(customErrors.MsgOrderNotFound)
	}
	if err != nil {
		return nil, customErrors.As(err)
	}
	return o, nil
}
