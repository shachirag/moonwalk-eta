// Command server runs the order countdown service.
//
// Lifecycle: load config -> open database and wire dependencies -> load the seed restaurant ->
// start the retention janitor and the HTTP server -> on SIGINT/SIGTERM stop accepting requests,
// let in-flight ones finish within SHUTDOWN_TIMEOUT, stop the janitor, close the database.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"github.com/moonwalk/eta/app/config"
	"github.com/moonwalk/eta/app/di"
	"github.com/moonwalk/eta/app/domain"
	"github.com/moonwalk/eta/app/handler/rest/dto"
	"github.com/moonwalk/eta/app/router"
	"github.com/moonwalk/eta/app/usecase/restaurant"
	"github.com/moonwalk/eta/pkg/customErrors"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	if err := run(logger); err != nil {
		logger.Error("server stopped with error", "error", err)
		os.Exit(1)
	}
}

func run(logger *slog.Logger) error {
	cfg, err := config.Load()
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	container, cleanup, err := di.NewDI(ctx, cfg, logger, domain.SystemClock{})
	if err != nil {
		return fmt.Errorf("start-up: %w", err)
	}
	defer cleanup()

	if err := seed(ctx, cfg.SeedFile, container.Restaurants, logger); err != nil {
		return fmt.Errorf("seed: %w", err)
	}

	container.Janitor.Start()

	server := router.NewEchoServer(logger, cfg.RequestTimeout, container.RESTHandlers...)
	serverErr := make(chan error, 1)
	go func() {
		addr := fmt.Sprintf(":%d", cfg.HTTPPort)
		logger.Info("http server listening", "address", addr)
		if err := server.Start(addr); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
		close(serverErr)
	}()

	select {
	case err := <-serverErr:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
	}

	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		logger.Error("http shutdown did not finish in time", "error", err)
	}
	logger.Info("shutdown complete")
	return nil // deferred cleanup stops the janitor and closes the database
}

// seed creates the restaurant described in path. An empty path or a missing file is not an error
// (the service then starts with no restaurants); an invalid file is, so a typo does not go unnoticed.
func seed(ctx context.Context, path string, uc restaurant.Usecase, logger *slog.Logger) error {
	if path == "" {
		return nil
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		logger.Warn("seed file not found, starting empty", "path", path)
		return nil
	}
	if err != nil {
		return err
	}
	var req dto.CreateRestaurantRequest
	if err := json.Unmarshal(raw, &req); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if err := req.Validate(); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	rest, err := uc.Create(ctx, req)
	var appErr *customErrors.AppError
	if errors.As(err, &appErr) && appErr.Status == http.StatusConflict {
		// A file database (DB_FILE) keeps the restaurant from an earlier run.
		logger.Info("seed restaurant already exists", "name", req.Name)
		return nil
	}
	if err != nil {
		return err
	}
	logger.Info("seeded restaurant", "id", rest.ID, "name", rest.Name, "dishes", len(rest.Dishes))
	return nil
}
