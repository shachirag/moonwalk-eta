package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/moonwalk/eta/app/domain"
	"github.com/moonwalk/eta/pkg/database"
)

// EstimationRepository stores the audit trail of estimation runs.
type EstimationRepository interface {
	Insert(ctx context.Context, tx *sqlx.Tx, e *domain.Estimation) error
	// ListByOrder returns the runs of one order of one restaurant, oldest first. Every order has at
	// least its placement run (written in the same transaction as the order), so an empty result
	// means the order does not exist for this restaurant.
	ListByOrder(ctx context.Context, tx *sqlx.Tx, restaurantID, orderID int64) ([]domain.Estimation, error)
	// SetActual records the real placed->ready duration on every estimation of the order.
	SetActual(ctx context.Context, tx *sqlx.Tx, orderID int64, actual time.Duration) error
}

type estimationRepo struct{ base }

func NewEstimationRepository(db *database.DB) EstimationRepository {
	return &estimationRepo{base{db}}
}

func (r *estimationRepo) Insert(ctx context.Context, tx *sqlx.Tx, e *domain.Estimation) error {
	res, err := r.q(tx).ExecContext(ctx, `
		INSERT INTO estimations (order_id, restaurant_id, strategy, trigger, order_status, backlog_orders, backlog_units,
			elapsed_ms, remaining_ms, estimated_total_ms, compute_us, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.OrderID, e.RestaurantID, e.Strategy, e.Trigger, string(e.OrderStatus), e.BacklogOrders, e.BacklogUnits,
		durMs(e.Elapsed), durMs(e.Remaining), durMs(e.EstimatedTotal),
		e.Compute.Microseconds(), toMs(e.CreatedAt))
	if err != nil {
		return fmt.Errorf("insert estimation: %w", err)
	}
	e.ID, err = res.LastInsertId()
	return err
}

const qListEstimations = `
	SELECT id, order_id, restaurant_id, strategy, trigger, order_status, backlog_orders, backlog_units, elapsed_ms,
		remaining_ms, estimated_total_ms, actual_total_ms, compute_us, created_at
	FROM estimations WHERE order_id = ? AND restaurant_id = ? ORDER BY id`

func (r *estimationRepo) ListByOrder(ctx context.Context, tx *sqlx.Tx, restaurantID, orderID int64) ([]domain.Estimation, error) {
	var rows []struct {
		ID               int64  `db:"id"`
		OrderID          int64  `db:"order_id"`
		RestaurantID     int64  `db:"restaurant_id"`
		Strategy         string `db:"strategy"`
		Trigger          string `db:"trigger"`
		OrderStatus      string `db:"order_status"`
		BacklogOrders    int    `db:"backlog_orders"`
		BacklogUnits     int    `db:"backlog_units"`
		ElapsedMs        int64  `db:"elapsed_ms"`
		RemainingMs      int64  `db:"remaining_ms"`
		EstimatedTotalMs int64  `db:"estimated_total_ms"`
		ActualTotalMs    *int64 `db:"actual_total_ms"`
		ComputeUs        int64  `db:"compute_us"`
		CreatedAt        int64  `db:"created_at"`
	}
	if err := r.q(tx).SelectContext(ctx, &rows, qListEstimations, orderID, restaurantID); err != nil {
		return nil, fmt.Errorf("list estimations: %w", err)
	}
	out := make([]domain.Estimation, len(rows))
	for i, row := range rows {
		out[i] = domain.Estimation{
			ID:             row.ID,
			OrderID:        row.OrderID,
			RestaurantID:   row.RestaurantID,
			Strategy:       row.Strategy,
			Trigger:        row.Trigger,
			OrderStatus:    domain.OrderStatus(row.OrderStatus),
			BacklogOrders:  row.BacklogOrders,
			BacklogUnits:   row.BacklogUnits,
			Elapsed:        msDur(row.ElapsedMs),
			Remaining:      msDur(row.RemainingMs),
			EstimatedTotal: msDur(row.EstimatedTotalMs),
			Compute:        time.Duration(row.ComputeUs) * time.Microsecond,
			CreatedAt:      fromMs(row.CreatedAt),
		}
		if row.ActualTotalMs != nil {
			d := msDur(*row.ActualTotalMs)
			out[i].ActualTotal = &d
		}
	}
	return out, nil
}

func (r *estimationRepo) SetActual(ctx context.Context, tx *sqlx.Tx, orderID int64, actual time.Duration) error {
	if _, err := r.q(tx).ExecContext(ctx,
		`UPDATE estimations SET actual_total_ms = ? WHERE order_id = ?`, durMs(actual), orderID); err != nil {
		return fmt.Errorf("set actual: %w", err)
	}
	return nil
}
