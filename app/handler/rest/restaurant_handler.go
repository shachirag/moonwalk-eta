// Package rest is the HTTP layer: it parses requests, calls a usecase and writes the envelope.
// It holds no business rules.
package rest

import (
	"net/http"
	"strconv"

	"github.com/labstack/echo/v4"
	"github.com/moonwalk/eta/app/handler/rest/dto"
	"github.com/moonwalk/eta/app/usecase/restaurant"
	"github.com/moonwalk/eta/app/utils"
	"github.com/moonwalk/eta/pkg/customErrors"
)

type RestaurantHandler struct {
	uc restaurant.Usecase
}

func NewRestaurantHandler(uc restaurant.Usecase) *RestaurantHandler {
	return &RestaurantHandler{uc: uc}
}

func (h *RestaurantHandler) RegisterRoutes(e *echo.Echo) {
	e.GET("/strategies", h.ListStrategies)
	e.POST("/restaurants", h.Create)
	e.GET("/restaurants/:rid", h.Get)
}

// ListStrategies lists the estimation strategies a restaurant or an order may choose.
func (h *RestaurantHandler) ListStrategies(c echo.Context) error {
	var out []dto.StrategyResponse
	for _, s := range h.uc.Strategies() {
		out = append(out, dto.StrategyResponse{Name: s.Name(), Description: s.Description()})
	}
	return utils.RespondSuccess(c, http.StatusOK, out)
}

func (h *RestaurantHandler) Create(c echo.Context) error {
	var req dto.CreateRestaurantRequest
	if err := c.Bind(&req); err != nil {
		return customErrors.Validation(customErrors.MsgInvalidBody)
	}
	if err := req.Validate(); err != nil {
		return err
	}
	rest, err := h.uc.Create(c.Request().Context(), req)
	if err != nil {
		return err
	}
	return utils.RespondSuccess(c, http.StatusCreated, dto.NewRestaurantResponse(rest))
}

func (h *RestaurantHandler) Get(c echo.Context) error {
	id, err := pathID(c, "rid")
	if err != nil {
		return err
	}
	rest, err := h.uc.Get(c.Request().Context(), id)
	if err != nil {
		return err
	}
	return utils.RespondSuccess(c, http.StatusOK, dto.NewRestaurantResponse(rest))
}

// pathID reads a positive integer path parameter.
func pathID(c echo.Context, name string) (int64, error) {
	id, err := strconv.ParseInt(c.Param(name), 10, 64)
	if err != nil || id <= 0 {
		return 0, customErrors.Validation(customErrors.MsgInvalidID).WithDetails(map[string]any{"param": name})
	}
	return id, nil
}
