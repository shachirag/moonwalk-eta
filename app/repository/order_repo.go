package repository

import (
	"context"
	"fmt"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/moonwalk/eta/app/domain"
	"github.com/moonwalk/eta/pkg/database"
)

// OrderRepository stores orders and their items.
type OrderRepository interface {
	// Create inserts the order with its items and sets its ID.
	Create(ctx context.Context, tx *sqlx.Tx, o *domain.Order) error
	// Get loads one order of one restaurant, or ErrNotFound.
	Get(ctx context.Context, tx *sqlx.Tx, restaurantID, orderID int64) (*domain.Order, error)
	// ListActive returns the restaurant's PLACED and PREPARING orders in arrival order.
	ListActive(ctx context.Context, tx *sqlx.Tx, restaurantID int64) ([]domain.Order, error)
	// UpdateStatus writes the order's status and timestamps.
	UpdateStatus(ctx context.Context, tx *sqlx.Tx, o *domain.Order) error
	// DeleteFinishedBefore deletes READY and CANCELLED orders finished before cutoff, with their
	// items and estimations, and returns how many orders were deleted.
	DeleteFinishedBefore(ctx context.Context, cutoff time.Time) (int64, error)
}

type orderRepo struct{ base }

func NewOrderRepository(db *database.DB) OrderRepository {
	return &orderRepo{base{db}}
}

type orderRow struct {
	ID           int64  `db:"id"`
	RestaurantID int64  `db:"restaurant_id"`
	Status       string `db:"status"`
	Strategy     string `db:"strategy"`
	PlacedAt     int64  `db:"placed_at"`
	StartedAt    *int64 `db:"started_at"`
	FinishedAt   *int64 `db:"finished_at"`
}

func (r orderRow) toDomain() domain.Order {
	return domain.Order{
		ID:           r.ID,
		RestaurantID: r.RestaurantID,
		Status:       domain.OrderStatus(r.Status),
		Strategy:     r.Strategy,
		PlacedAt:     fromMs(r.PlacedAt),
		StartedAt:    optFromMs(r.StartedAt),
		FinishedAt:   optFromMs(r.FinishedAt),
	}
}

// Orders are always read together with their items in one query (orders JOIN order_items, one
// row per item) and grouped back into orders in Go. Every order has at least one item (validated
// on placement), so the inner join never drops an order.
const orderWithItemsColumns = `o.id, o.restaurant_id, o.status, o.strategy, o.placed_at, o.started_at, o.finished_at,
	i.dish_id, i.quantity`

// The hot read queries. Their plans are checked in query_plan_test.go.
const (
	qGetOrder = `SELECT ` + orderWithItemsColumns + `
		FROM orders o JOIN order_items i ON i.order_id = o.id
		WHERE o.id = ? AND o.restaurant_id = ?`

	// The statuses are literals, not parameters, so that SQLite can use the partial index
	// idx_orders_active: it only uses a partial index when the query repeats the index's WHERE
	// term, and it cannot prove that a bound parameter does.
	qActiveBacklog = `SELECT ` + orderWithItemsColumns + `
		FROM orders o JOIN order_items i ON i.order_id = o.id
		WHERE o.restaurant_id = ? AND o.status IN ('` + string(domain.StatusPlaced) + `', '` + string(domain.StatusPreparing) + `')
		ORDER BY o.placed_at, o.id`
)

type orderItemRow struct {
	orderRow
	DishID   int64 `db:"dish_id"`
	Quantity int   `db:"quantity"`
}

// groupOrders folds item rows back into orders. The rows of one order must be adjacent, which
// both queries guarantee (a single order, or ORDER BY o.placed_at, o.id).
func groupOrders(rows []orderItemRow) []domain.Order {
	var orders []domain.Order
	for _, row := range rows {
		if n := len(orders); n == 0 || orders[n-1].ID != row.ID {
			orders = append(orders, row.toDomain())
		}
		o := &orders[len(orders)-1]
		o.Items = append(o.Items, domain.OrderItem{DishID: row.DishID, Quantity: row.Quantity})
	}
	return orders
}

// Create inserts the order, then all of its items in one statement.
func (r *orderRepo) Create(ctx context.Context, tx *sqlx.Tx, o *domain.Order) error {
	q := r.q(tx)
	res, err := q.ExecContext(ctx,
		`INSERT INTO orders (restaurant_id, status, strategy, placed_at, started_at, finished_at) VALUES (?, ?, ?, ?, ?, ?)`,
		o.RestaurantID, string(o.Status), o.Strategy, toMs(o.PlacedAt), optToMs(o.StartedAt), optToMs(o.FinishedAt))
	if err != nil {
		return fmt.Errorf("insert order: %w", err)
	}
	if o.ID, err = res.LastInsertId(); err != nil {
		return err
	}

	// All items in one INSERT: VALUES (?, ?, ?), (?, ?, ?), ...
	var args []any
	for _, it := range o.Items {
		args = append(args, o.ID, it.DishID, it.Quantity)
	}
	query := `INSERT INTO order_items (order_id, dish_id, quantity) VALUES ` + placeholders(len(o.Items), 3)
	if _, err := q.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("insert order items: %w", err)
	}
	return nil
}

func (r *orderRepo) Get(ctx context.Context, tx *sqlx.Tx, restaurantID, orderID int64) (*domain.Order, error) {
	var rows []orderItemRow
	if err := r.q(tx).SelectContext(ctx, &rows, qGetOrder, orderID, restaurantID); err != nil {
		return nil, fmt.Errorf("get order: %w", err)
	}
	if len(rows) == 0 {
		return nil, ErrNotFound
	}
	return &groupOrders(rows)[0], nil
}

func (r *orderRepo) ListActive(ctx context.Context, tx *sqlx.Tx, restaurantID int64) ([]domain.Order, error) {
	var rows []orderItemRow
	if err := r.q(tx).SelectContext(ctx, &rows, qActiveBacklog, restaurantID); err != nil {
		return nil, fmt.Errorf("list active orders: %w", err)
	}
	return groupOrders(rows), nil
}

func (r *orderRepo) UpdateStatus(ctx context.Context, tx *sqlx.Tx, o *domain.Order) error {
	_, err := r.q(tx).ExecContext(ctx,
		`UPDATE orders SET status = ?, started_at = ?, finished_at = ? WHERE id = ?`,
		string(o.Status), optToMs(o.StartedAt), optToMs(o.FinishedAt), o.ID)
	if err != nil {
		return fmt.Errorf("update order status: %w", err)
	}
	return nil
}

func (r *orderRepo) DeleteFinishedBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	res, err := r.db.ExecContext(ctx,
		`DELETE FROM orders WHERE finished_at IS NOT NULL AND finished_at < ?`, toMs(cutoff))
	if err != nil {
		return 0, fmt.Errorf("delete finished orders: %w", err)
	}
	return res.RowsAffected()
}
