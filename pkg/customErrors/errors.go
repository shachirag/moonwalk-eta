// Package customErrors is the one error type the service returns across layers. Handlers turn an
// AppError into its HTTP status and JSON body; any other error is reported as a 500 without its
// text, so internal details (SQL, file paths) never reach a client.
package customErrors

import (
	"errors"
	"fmt"
	"net/http"
)

// Error codes, stable strings a client can switch on.
const (
	CodeValidation = "VALIDATION_FAILED"
	CodeNotFound   = "NOT_FOUND"
	CodeConflict   = "CONFLICT"
	CodeInternal   = "INTERNAL_ERROR"
	CodeTimeout    = "TIMEOUT"
)

// AppError is an error meant to be shown to the client.
type AppError struct {
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
	Status  int            `json:"-"`
	cause   error
}

func (e *AppError) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Message, e.cause)
	}
	return e.Code + ": " + e.Message
}

func (e *AppError) Unwrap() error { return e.cause }

// WithDetails attaches machine-readable context, such as the offending field.
func (e *AppError) WithDetails(d map[string]any) *AppError {
	e.Details = d
	return e
}

func Validation(msg string) *AppError {
	return &AppError{Code: CodeValidation, Message: msg, Status: http.StatusBadRequest}
}

func NotFound(msg string) *AppError {
	return &AppError{Code: CodeNotFound, Message: msg, Status: http.StatusNotFound}
}

func Conflict(msg string) *AppError {
	return &AppError{Code: CodeConflict, Message: msg, Status: http.StatusConflict}
}

// Internal wraps an unexpected failure. The cause is kept for logs and never sent to the client.
func Internal(cause error) *AppError {
	return &AppError{Code: CodeInternal, Message: MsgInternal, Status: http.StatusInternalServerError, cause: cause}
}

// As returns err as an *AppError, wrapping anything else as Internal.
func As(err error) *AppError {
	var appErr *AppError
	if errors.As(err, &appErr) {
		return appErr
	}
	return Internal(err)
}
