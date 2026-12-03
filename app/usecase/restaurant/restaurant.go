// Package restaurant onboards restaurants (Part 2: the same service run for many restaurants).
package restaurant

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/moonwalk/eta/app/domain"
	"github.com/moonwalk/eta/app/handler/rest/dto"
	"github.com/moonwalk/eta/app/repository"
	"github.com/moonwalk/eta/pkg/customErrors"
	"github.com/moonwalk/eta/pkg/database"
)

type Usecase interface {
	// Create stores a restaurant with its stations and menu. req must already be validated.
	Create(ctx context.Context, req dto.CreateRestaurantRequest) (*domain.Restaurant, error)
	Get(ctx context.Context, id int64) (*domain.Restaurant, error)
}

type usecase struct {
	db          *database.DB
	restaurants repository.RestaurantRepository
	clock       domain.Clock
}

func New(db *database.DB, restaurants repository.RestaurantRepository, clock domain.Clock) Usecase {
	return &usecase{db: db, restaurants: restaurants, clock: clock}
}

func (u *usecase) Create(ctx context.Context, req dto.CreateRestaurantRequest) (*domain.Restaurant, error) {
	rest := &domain.Restaurant{Name: req.Name, CreatedAt: u.clock.Now()}
	for _, s := range req.Stations {
		rest.Stations = append(rest.Stations, domain.Station{Name: s.Name, Capacity: s.Capacity})
	}

	err := u.db.InTx(ctx, func(tx *sqlx.Tx) error {
		if err := u.restaurants.Create(ctx, tx, rest); err != nil {
			return err
		}
		// Station names (case-insensitive, as validated) to the IDs just assigned.
		stationIDs := make(map[string]int64, len(rest.Stations))
		for _, s := range rest.Stations {
			stationIDs[strings.ToLower(s.Name)] = s.ID
		}
		for _, d := range req.Dishes {
			dish := domain.Dish{Name: d.Name}
			for _, st := range d.Steps {
				dish.Steps = append(dish.Steps, domain.DishStep{
					StationID: stationIDs[strings.ToLower(st.Station)],
					Duration:  time.Duration(st.DurationSeconds * float64(time.Second)),
				})
			}
			rest.Dishes = append(rest.Dishes, dish)
		}
		return u.restaurants.CreateDishes(ctx, tx, rest.ID, rest.Dishes)
	})
	if errors.Is(err, repository.ErrDuplicate) {
		return nil, customErrors.Conflict(customErrors.MsgRestaurantNameTaken).WithDetails(map[string]any{"name": req.Name})
	}
	if err != nil {
		return nil, customErrors.As(err)
	}
	return rest, nil
}

func (u *usecase) Get(ctx context.Context, id int64) (*domain.Restaurant, error) {
	rest, err := u.restaurants.Get(ctx, nil, id)
	if errors.Is(err, repository.ErrNotFound) {
		return nil, customErrors.NotFound(customErrors.MsgRestaurantNotFound)
	}
	if err != nil {
		return nil, customErrors.As(err)
	}
	return rest, nil
}
