// Package utils holds the JSON response envelope shared by every handler.
package utils

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/moonwalk/eta/pkg/customErrors"
)

// Envelope is the shape of every response: data on success, error on failure.
type Envelope struct {
	Success bool                   `json:"success"`
	Data    any                    `json:"data,omitempty"`
	Error   *customErrors.AppError `json:"error,omitempty"`
}

func RespondSuccess(c echo.Context, status int, data any) error {
	return c.JSON(status, Envelope{Success: true, Data: data})
}

// ErrorHandler is installed as Echo's HTTPErrorHandler, so every error returned by a handler or
// middleware ends here. Unexpected errors are logged with their cause and shown to the client
// only as a generic 500.
func ErrorHandler(logger *slog.Logger) echo.HTTPErrorHandler {
	return func(err error, c echo.Context) {
		if c.Response().Committed {
			return
		}

		var appErr *customErrors.AppError
		var httpErr *echo.HTTPError
		switch {
		case errors.As(err, &appErr):
		case errors.Is(err, context.DeadlineExceeded):
			appErr = &customErrors.AppError{Code: customErrors.CodeTimeout, Message: customErrors.MsgTimeout, Status: http.StatusServiceUnavailable}
		case errors.As(err, &httpErr):
			// Echo's own errors: unknown route, wrong method, body too large.
			msg := http.StatusText(httpErr.Code)
			if m, ok := httpErr.Message.(string); ok {
				msg = m
			}
			code := customErrors.CodeValidation
			if httpErr.Code == http.StatusNotFound {
				code = customErrors.CodeNotFound
			}
			appErr = &customErrors.AppError{Code: code, Message: msg, Status: httpErr.Code}
		default:
			appErr = customErrors.Internal(err)
		}

		if appErr.Status >= 500 {
			logger.Error("request failed", "method", c.Request().Method, "path", c.Path(), "error", err)
		}
		if writeErr := c.JSON(appErr.Status, Envelope{Success: false, Error: appErr}); writeErr != nil {
			logger.Error("write error response", "error", writeErr)
		}
	}
}
