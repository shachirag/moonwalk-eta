package rest

import (
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/moonwalk/eta/app/utils"
	"github.com/moonwalk/eta/pkg/customErrors"
	"github.com/moonwalk/eta/pkg/database"
)

// HealthHandler reports whether the service and its database answer.
type HealthHandler struct {
	db *database.DB
}

func NewHealthHandler(db *database.DB) *HealthHandler {
	return &HealthHandler{db: db}
}

func (h *HealthHandler) RegisterRoutes(e *echo.Echo) {
	e.GET("/health", h.Check)
}

func (h *HealthHandler) Check(c echo.Context) error {
	if err := h.db.PingContext(c.Request().Context()); err != nil {
		return customErrors.Internal(err)
	}
	return utils.RespondSuccess(c, http.StatusOK, map[string]string{"status": "ok", "database": "ok"})
}
