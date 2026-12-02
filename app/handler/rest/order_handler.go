package rest

import (
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/moonwalk/eta/app/handler/rest/dto"
	"github.com/moonwalk/eta/app/usecase/order"
	"github.com/moonwalk/eta/app/utils"
	"github.com/moonwalk/eta/pkg/customErrors"
)

type OrderHandler struct {
	uc order.Usecase
}

func NewOrderHandler(uc order.Usecase) *OrderHandler {
	return &OrderHandler{uc: uc}
}

// RegisterRoutes: every order route is scoped by restaurant, so one restaurant can never read or
// change another's orders by guessing an order ID.
func (h *OrderHandler) RegisterRoutes(e *echo.Echo) {
	g := e.Group("/restaurants/:rid/orders")
	g.POST("", h.Place)                       // customer places an order -> first countdown
	g.GET("/:oid/eta", h.ETA)                 // customer's countdown refresh
	g.PATCH("/:oid/status", h.UpdateStatus)   // kitchen moves the order along
	g.GET("/:oid/estimations", h.Estimations) // audit trail of every estimation run
}

func (h *OrderHandler) Place(c echo.Context) error {
	rid, err := pathID(c, "rid")
	if err != nil {
		return err
	}
	var req dto.PlaceOrderRequest
	if err := c.Bind(&req); err != nil {
		return customErrors.Validation(customErrors.MsgInvalidBody)
	}
	if err := req.Validate(); err != nil {
		return err
	}
	eta, err := h.uc.Place(c.Request().Context(), rid, req)
	if err != nil {
		return err
	}
	return utils.RespondSuccess(c, http.StatusCreated, dto.NewETAResponse(eta.Order, eta.Remaining, eta.ReadyAt, eta.Now))
}

func (h *OrderHandler) ETA(c echo.Context) error {
	rid, oid, err := orderPath(c)
	if err != nil {
		return err
	}
	eta, err := h.uc.ETA(c.Request().Context(), rid, oid)
	if err != nil {
		return err
	}
	return utils.RespondSuccess(c, http.StatusOK, dto.NewETAResponse(eta.Order, eta.Remaining, eta.ReadyAt, eta.Now))
}

func (h *OrderHandler) UpdateStatus(c echo.Context) error {
	rid, oid, err := orderPath(c)
	if err != nil {
		return err
	}
	var req dto.UpdateStatusRequest
	if err := c.Bind(&req); err != nil {
		return customErrors.Validation(customErrors.MsgInvalidBody)
	}
	status, err := req.Parse()
	if err != nil {
		return err
	}
	o, err := h.uc.UpdateStatus(c.Request().Context(), rid, oid, status)
	if err != nil {
		return err
	}
	return utils.RespondSuccess(c, http.StatusOK, dto.NewOrderResponse(o))
}

func (h *OrderHandler) Estimations(c echo.Context) error {
	rid, oid, err := orderPath(c)
	if err != nil {
		return err
	}
	es, err := h.uc.Estimations(c.Request().Context(), rid, oid)
	if err != nil {
		return err
	}
	return utils.RespondSuccess(c, http.StatusOK, dto.NewEstimationResponses(es))
}

func orderPath(c echo.Context) (rid, oid int64, err error) {
	if rid, err = pathID(c, "rid"); err != nil {
		return 0, 0, err
	}
	if oid, err = pathID(c, "oid"); err != nil {
		return 0, 0, err
	}
	return rid, oid, nil
}
