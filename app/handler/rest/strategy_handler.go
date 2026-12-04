package rest

import (
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/moonwalk/eta/app/handler/rest/dto"
	"github.com/moonwalk/eta/app/service/estimator"
	"github.com/moonwalk/eta/app/utils"
)

// StrategyHandler lists the estimation strategies an order may name. The list is the fixed,
// in-memory registry, so there is no usecase or database behind it.
type StrategyHandler struct {
	registry *estimator.Registry
}

func NewStrategyHandler(registry *estimator.Registry) *StrategyHandler {
	return &StrategyHandler{registry: registry}
}

func (h *StrategyHandler) RegisterRoutes(e *echo.Echo) {
	e.GET("/strategies", h.List)
}

func (h *StrategyHandler) List(c echo.Context) error {
	return utils.RespondSuccess(c, http.StatusOK, dto.NewStrategyResponses(h.registry.List(), estimator.NameSimulation))
}
