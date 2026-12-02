// Package router builds the Echo server with the middleware every request goes through.
package router

import (
	"log/slog"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"
	"github.com/moonwalk/eta/app/utils"
)

// RouteRegistrar is implemented by each handler.
type RouteRegistrar interface {
	RegisterRoutes(e *echo.Echo)
}

// NewEchoServer returns a server with, in order:
//   - panic recovery, so one bad request cannot take the process down;
//   - a request body limit, so one client cannot exhaust memory;
//   - a per-request deadline on the context, which every database call honours, so no request
//     can hold the database connection forever;
//   - one log line per request.
func NewEchoServer(logger *slog.Logger, requestTimeout time.Duration, registrars ...RouteRegistrar) *echo.Echo {
	e := echo.New()
	e.HideBanner = true
	e.HidePort = true
	e.HTTPErrorHandler = utils.ErrorHandler(logger)

	e.Use(middleware.RecoverWithConfig(middleware.RecoverConfig{
		LogErrorFunc: func(c echo.Context, err error, stack []byte) error {
			logger.Error("panic recovered", "path", c.Path(), "error", err, "stack", string(stack))
			return err
		},
	}))
	e.Use(middleware.BodyLimit("1M"))
	e.Use(middleware.ContextTimeout(requestTimeout))
	e.Use(middleware.RequestLoggerWithConfig(middleware.RequestLoggerConfig{
		LogMethod:  true,
		LogURI:     true,
		LogStatus:  true,
		LogLatency: true,
		LogValuesFunc: func(c echo.Context, v middleware.RequestLoggerValues) error {
			logger.Info("request", "method", v.Method, "uri", v.URI, "status", v.Status, "latency", v.Latency)
			return nil
		},
	}))

	for _, r := range registrars {
		r.RegisterRoutes(e)
	}
	return e
}
