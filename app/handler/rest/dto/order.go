package dto

import (
	"math"
	"strings"
	"time"

	"github.com/moonwalk/eta/app/domain"
	"github.com/moonwalk/eta/app/service/estimator"
	"github.com/moonwalk/eta/pkg/customErrors"
)

const (
	MaxOrderItems   = 50
	MaxItemQuantity = 50
)

// PlaceOrderRequest creates an order. Strategy is optional: one of the names GET /strategies lists,
// "simulation" when empty. It is fixed for the order's lifetime.
type PlaceOrderRequest struct {
	Items    []OrderItemInput `json:"items"`
	Strategy string           `json:"strategy"`
}

type OrderItemInput struct {
	DishID   int64 `json:"dish_id"`
	Quantity int   `json:"quantity"`
}

func (r *PlaceOrderRequest) Validate() error {
	r.Strategy = strings.TrimSpace(r.Strategy)
	if len(r.Items) == 0 {
		return customErrors.Validation(customErrors.MsgOrderItemsRequired)
	}
	if len(r.Items) > MaxOrderItems {
		return customErrors.Validation(customErrors.MsgTooManyItems).WithDetails(map[string]any{"max": MaxOrderItems})
	}
	seen := make(map[int64]bool, len(r.Items))
	for _, it := range r.Items {
		if seen[it.DishID] {
			return customErrors.Validation(customErrors.MsgDuplicateOrderDish).WithDetails(map[string]any{"dish_id": it.DishID})
		}
		seen[it.DishID] = true
		if it.Quantity < 1 || it.Quantity > MaxItemQuantity {
			return customErrors.Validation(customErrors.MsgInvalidQuantity).WithDetails(map[string]any{"dish_id": it.DishID, "min": 1, "max": MaxItemQuantity})
		}
	}
	return nil
}

// UpdateStatusRequest is sent by the kitchen as an order moves along.
type UpdateStatusRequest struct {
	Status string `json:"status"`
}

// Parse validates the status name.
func (r UpdateStatusRequest) Parse() (domain.OrderStatus, error) {
	s, ok := domain.ParseOrderStatus(strings.ToUpper(strings.TrimSpace(r.Status)))
	if !ok {
		return "", customErrors.Validation(customErrors.MsgInvalidStatusChange).WithDetails(map[string]any{"status": r.Status})
	}
	return s, nil
}

// ETAResponse is what the customer's countdown needs. The client counts down from
// remaining_seconds and re-syncs by polling; estimated_ready_at and server_time let it correct
// for its own clock being off.
type ETAResponse struct {
	OrderID          int64            `json:"order_id"`
	RestaurantID     int64            `json:"restaurant_id"`
	Status           string           `json:"status"`
	Strategy         string           `json:"strategy"`
	RemainingSeconds int64            `json:"remaining_seconds"`
	EstimatedReadyAt time.Time        `json:"estimated_ready_at"`
	ServerTime       time.Time        `json:"server_time"`
	Items            []OrderItemInput `json:"items"`
}

func NewETAResponse(o domain.Order, remaining time.Duration, readyAt, now time.Time) ETAResponse {
	resp := ETAResponse{
		OrderID:          o.ID,
		RestaurantID:     o.RestaurantID,
		Status:           string(o.Status),
		Strategy:         o.Strategy,
		RemainingSeconds: int64(math.Ceil(remaining.Seconds())), // never show 0 while still cooking
		EstimatedReadyAt: readyAt.UTC(),
		ServerTime:       now.UTC(),
	}
	for _, it := range o.Items {
		resp.Items = append(resp.Items, OrderItemInput{DishID: it.DishID, Quantity: it.Quantity})
	}
	return resp
}

type OrderResponse struct {
	ID           int64      `json:"id"`
	RestaurantID int64      `json:"restaurant_id"`
	Status       string     `json:"status"`
	Strategy     string     `json:"strategy"`
	PlacedAt     time.Time  `json:"placed_at"`
	StartedAt    *time.Time `json:"started_at,omitempty"`
	FinishedAt   *time.Time `json:"finished_at,omitempty"`
}

func NewOrderResponse(o *domain.Order) OrderResponse {
	return OrderResponse{
		ID:           o.ID,
		RestaurantID: o.RestaurantID,
		Status:       string(o.Status),
		Strategy:     o.Strategy,
		PlacedAt:     o.PlacedAt.UTC(),
		StartedAt:    utcPtr(o.StartedAt),
		FinishedAt:   utcPtr(o.FinishedAt),
	}
}

type EstimationResponse struct {
	ID                    int64     `json:"id"`
	OrderID               int64     `json:"order_id"`
	Strategy              string    `json:"strategy"`
	Trigger               string    `json:"trigger"`
	OrderStatus           string    `json:"order_status"`
	BacklogOrders         int       `json:"backlog_orders_ahead"`
	BacklogUnits          int       `json:"backlog_units_ahead"`
	ElapsedSeconds        float64   `json:"elapsed_seconds"`
	RemainingSeconds      float64   `json:"remaining_seconds"`
	EstimatedTotalSeconds float64   `json:"estimated_total_seconds"`
	ActualTotalSeconds    *float64  `json:"actual_total_seconds,omitempty"`
	ComputeMicros         int64     `json:"compute_us"`
	CreatedAt             time.Time `json:"created_at"`
}

func NewEstimationResponses(es []domain.Estimation) []EstimationResponse {
	out := make([]EstimationResponse, len(es))
	for i, e := range es {
		out[i] = EstimationResponse{
			ID:                    e.ID,
			OrderID:               e.OrderID,
			Strategy:              e.Strategy,
			Trigger:               e.Trigger,
			OrderStatus:           string(e.OrderStatus),
			BacklogOrders:         e.BacklogOrders,
			BacklogUnits:          e.BacklogUnits,
			ElapsedSeconds:        e.Elapsed.Seconds(),
			RemainingSeconds:      e.Remaining.Seconds(),
			EstimatedTotalSeconds: e.EstimatedTotal.Seconds(),
			ComputeMicros:         e.Compute.Microseconds(),
			CreatedAt:             e.CreatedAt.UTC(),
		}
		if e.ActualTotal != nil {
			v := e.ActualTotal.Seconds()
			out[i].ActualTotalSeconds = &v
		}
	}
	return out
}

func utcPtr(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	u := t.UTC()
	return &u
}

// StrategyResponse describes one estimation strategy an order may name.
type StrategyResponse struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Default     bool   `json:"default"` // used when an order names none
}

// NewStrategyResponses lists the strategies in the order given, marking defaultName.
func NewStrategyResponses(strategies []estimator.Estimator, defaultName string) []StrategyResponse {
	out := make([]StrategyResponse, len(strategies))
	for i, s := range strategies {
		out[i] = StrategyResponse{Name: s.Name(), Description: s.Description(), Default: s.Name() == defaultName}
	}
	return out
}
