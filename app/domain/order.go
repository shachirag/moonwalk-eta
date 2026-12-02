package domain

import "time"

// OrderStatus is the lifecycle of an order in the kitchen.
type OrderStatus string

const (
	StatusPlaced    OrderStatus = "PLACED"    // waiting in the queue
	StatusPreparing OrderStatus = "PREPARING" // the kitchen has started it
	StatusReady     OrderStatus = "READY"     // done, handed to the customer
	StatusCancelled OrderStatus = "CANCELLED"
)

// allowedTransitions is the order state machine. READY and CANCELLED are final.
var allowedTransitions = map[OrderStatus][]OrderStatus{
	StatusPlaced:    {StatusPreparing, StatusCancelled},
	StatusPreparing: {StatusReady, StatusCancelled},
}

// CanMoveTo reports whether the status may change from s to next.
func (s OrderStatus) CanMoveTo(next OrderStatus) bool {
	for _, allowed := range allowedTransitions[s] {
		if allowed == next {
			return true
		}
	}
	return false
}

// IsActive reports whether an order in this status still occupies the kitchen.
func (s OrderStatus) IsActive() bool {
	return s == StatusPlaced || s == StatusPreparing
}

// ParseOrderStatus returns the status named by v, and false for an unknown name.
func ParseOrderStatus(v string) (OrderStatus, bool) {
	switch s := OrderStatus(v); s {
	case StatusPlaced, StatusPreparing, StatusReady, StatusCancelled:
		return s, true
	}
	return "", false
}

// Order is a customer order. Strategy is the estimation algorithm chosen for it at placement; the
// same one is used every time its countdown is refreshed, so the timer does not jump between
// algorithms.
type Order struct {
	ID           int64
	RestaurantID int64
	Status       OrderStatus
	Strategy     string
	PlacedAt     time.Time
	StartedAt    *time.Time
	FinishedAt   *time.Time
	Items        []OrderItem
}

// OrderItem is a dish and how many of it.
type OrderItem struct {
	DishID   int64
	Quantity int
}

// Units is the number of individual dishes in the order.
func (o Order) Units() int {
	n := 0
	for _, it := range o.Items {
		n += it.Quantity
	}
	return n
}
