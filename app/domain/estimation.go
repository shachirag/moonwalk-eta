package domain

import "time"

// Why an estimation ran.
const (
	TriggerPlaced = "placed" // when the order was created
	TriggerPoll   = "poll"   // when the customer's countdown asked for a fresh value
)

// Estimation is one recorded run of an estimation algorithm for one order. See the estimations
// table in pkg/database/schema.sql for what each field means.
type Estimation struct {
	ID             int64
	OrderID        int64
	RestaurantID   int64
	Strategy       string
	Trigger        string
	OrderStatus    OrderStatus
	BacklogOrders  int
	BacklogUnits   int
	Elapsed        time.Duration
	Remaining      time.Duration
	EstimatedTotal time.Duration
	ActualTotal    *time.Duration
	Compute        time.Duration
	CreatedAt      time.Time
}

// Clock is the time source, replaced in tests.
type Clock interface {
	Now() time.Time
}

// SystemClock reads the real time.
type SystemClock struct{}

func (SystemClock) Now() time.Time { return time.Now() }
