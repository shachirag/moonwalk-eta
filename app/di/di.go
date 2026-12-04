// Package di builds the object graph once at start-up.
package di

import (
	"context"
	"log/slog"

	"github.com/moonwalk/eta/app/config"
	"github.com/moonwalk/eta/app/domain"
	"github.com/moonwalk/eta/app/handler/rest"
	"github.com/moonwalk/eta/app/repository"
	"github.com/moonwalk/eta/app/router"
	"github.com/moonwalk/eta/app/service/estimator"
	"github.com/moonwalk/eta/app/service/retention"
	orderUsecase "github.com/moonwalk/eta/app/usecase/order"
	restaurantUsecase "github.com/moonwalk/eta/app/usecase/restaurant"
	"github.com/moonwalk/eta/pkg/database"
)

type Container struct {
	DB           *database.DB
	Restaurants  restaurantUsecase.Usecase
	Orders       orderUsecase.Usecase
	Janitor      *retention.Janitor
	RESTHandlers []router.RouteRegistrar
}

// NewDI opens the database and wires every layer. The returned cleanup stops the janitor and then
// closes the database; call it only after the HTTP server has stopped taking requests.
func NewDI(ctx context.Context, cfg *config.Config, logger *slog.Logger, clock domain.Clock) (*Container, func(), error) {
	var db *database.DB
	var err error
	if cfg.DBFile != "" {
		db, err = database.OpenFile(ctx, cfg.DBFile)
	} else {
		db, err = database.Open(ctx, cfg.DBName)
	}
	if err != nil {
		return nil, nil, err
	}

	restaurantRepo := repository.NewRestaurantRepository(db)
	orderRepo := repository.NewOrderRepository(db)
	estimationRepo := repository.NewEstimationRepository(db)
	registry := estimator.Default()

	restaurants := restaurantUsecase.New(db, restaurantRepo, clock)
	orders := orderUsecase.New(db, restaurantRepo, orderRepo, estimationRepo, registry, clock)
	janitor := retention.NewJanitor(orderRepo, clock, cfg.Retention, cfg.JanitorInterval, logger)

	c := &Container{
		DB:          db,
		Restaurants: restaurants,
		Orders:      orders,
		Janitor:     janitor,
		RESTHandlers: []router.RouteRegistrar{
			rest.NewHealthHandler(db),
			rest.NewStrategyHandler(registry),
			rest.NewRestaurantHandler(restaurants),
			rest.NewOrderHandler(orders),
		},
	}
	cleanup := func() {
		janitor.Stop()
		if err := db.Close(); err != nil {
			logger.Error("close database", "error", err)
		}
	}
	return c, cleanup, nil
}
