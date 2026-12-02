package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/jmoiron/sqlx"
	"github.com/moonwalk/eta/app/domain"
	"github.com/moonwalk/eta/pkg/database"
)

// RestaurantRepository stores restaurants, their stations and their menus.
type RestaurantRepository interface {
	// Create inserts the restaurant and its stations and sets their IDs. Dishes are inserted
	// separately with CreateDishes, once station names have been resolved to IDs.
	Create(ctx context.Context, tx *sqlx.Tx, r *domain.Restaurant) error
	CreateDishes(ctx context.Context, tx *sqlx.Tx, restaurantID int64, dishes []domain.Dish) error
	// Get loads a restaurant with its stations and dishes, or ErrNotFound.
	Get(ctx context.Context, tx *sqlx.Tx, id int64) (*domain.Restaurant, error)
}

type restaurantRepo struct{ base }

func NewRestaurantRepository(db *database.DB) RestaurantRepository {
	return &restaurantRepo{base{db}}
}

// Create inserts the restaurant, then all its stations with one INSERT, then reads the stations'
// new IDs back with one SELECT (station names are unique within a restaurant).
func (r *restaurantRepo) Create(ctx context.Context, tx *sqlx.Tx, rest *domain.Restaurant) error {
	q := r.q(tx)
	res, err := q.ExecContext(ctx,
		`INSERT INTO restaurants (name, default_strategy, created_at) VALUES (?, ?, ?)`,
		rest.Name, rest.DefaultStrategy, toMs(rest.CreatedAt))
	if err != nil {
		return mapWriteErr(err)
	}
	if rest.ID, err = res.LastInsertId(); err != nil {
		return err
	}

	var args []any
	for _, s := range rest.Stations {
		args = append(args, rest.ID, s.Name, s.Capacity)
	}
	query := `INSERT INTO stations (restaurant_id, name, capacity) VALUES ` + placeholders(len(rest.Stations), 3)
	if _, err := q.ExecContext(ctx, query, args...); err != nil {
		return mapWriteErr(err)
	}

	ids, err := idsByName(ctx, q, `SELECT id, name FROM stations WHERE restaurant_id = ?`, rest.ID)
	if err != nil {
		return err
	}
	for i := range rest.Stations {
		rest.Stations[i].ID = ids[rest.Stations[i].Name]
	}
	return nil
}

// CreateDishes inserts the menu with three statements, whatever its size:
//  1. all dishes with one INSERT;
//  2. one SELECT to learn the dishes' new IDs (dish names are unique within a restaurant);
//  3. all recipe steps of all dishes with one INSERT.
func (r *restaurantRepo) CreateDishes(ctx context.Context, tx *sqlx.Tx, restaurantID int64, dishes []domain.Dish) error {
	q := r.q(tx)

	var dishArgs []any
	for _, d := range dishes {
		dishArgs = append(dishArgs, restaurantID, d.Name)
	}
	query := `INSERT INTO dishes (restaurant_id, name) VALUES ` + placeholders(len(dishes), 2)
	if _, err := q.ExecContext(ctx, query, dishArgs...); err != nil {
		return mapWriteErr(err)
	}

	ids, err := idsByName(ctx, q, `SELECT id, name FROM dishes WHERE restaurant_id = ?`, restaurantID)
	if err != nil {
		return err
	}

	var stepArgs []any
	stepCount := 0
	for i := range dishes {
		dishes[i].ID = ids[dishes[i].Name]
		for seq, st := range dishes[i].Steps {
			stepArgs = append(stepArgs, dishes[i].ID, seq+1, st.StationID, durMs(st.Duration))
			stepCount++
		}
	}
	query = `INSERT INTO dish_steps (dish_id, seq, station_id, duration_ms) VALUES ` + placeholders(stepCount, 4)
	if _, err := q.ExecContext(ctx, query, stepArgs...); err != nil {
		return fmt.Errorf("insert dish steps: %w", err)
	}
	return nil
}

// idsByName runs a "SELECT id, name ..." query and returns the IDs keyed by name.
func idsByName(ctx context.Context, q querier, query string, restaurantID int64) (map[string]int64, error) {
	var rows []struct {
		ID   int64  `db:"id"`
		Name string `db:"name"`
	}
	if err := q.SelectContext(ctx, &rows, query, restaurantID); err != nil {
		return nil, fmt.Errorf("read new ids: %w", err)
	}
	ids := make(map[string]int64, len(rows))
	for _, row := range rows {
		ids[row.Name] = row.ID
	}
	return ids, nil
}

func (r *restaurantRepo) Get(ctx context.Context, tx *sqlx.Tx, id int64) (*domain.Restaurant, error) {
	q := r.q(tx)

	var row struct {
		ID              int64  `db:"id"`
		Name            string `db:"name"`
		DefaultStrategy string `db:"default_strategy"`
		CreatedAt       int64  `db:"created_at"`
	}
	err := q.GetContext(ctx, &row, `SELECT id, name, default_strategy, created_at FROM restaurants WHERE id = ?`, id)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("get restaurant: %w", err)
	}
	rest := &domain.Restaurant{ID: row.ID, Name: row.Name, DefaultStrategy: row.DefaultStrategy, CreatedAt: fromMs(row.CreatedAt)}

	var stations []struct {
		ID       int64  `db:"id"`
		Name     string `db:"name"`
		Capacity int    `db:"capacity"`
	}
	if err := q.SelectContext(ctx, &stations, `SELECT id, name, capacity FROM stations WHERE restaurant_id = ? ORDER BY id`, id); err != nil {
		return nil, fmt.Errorf("list stations: %w", err)
	}
	for _, s := range stations {
		rest.Stations = append(rest.Stations, domain.Station{ID: s.ID, Name: s.Name, Capacity: s.Capacity})
	}

	// One query for every dish and step; rows arrive grouped by dish, steps in recipe order.
	var steps []struct {
		DishID     int64  `db:"dish_id"`
		DishName   string `db:"dish_name"`
		StationID  int64  `db:"station_id"`
		DurationMs int64  `db:"duration_ms"`
	}
	if err := q.SelectContext(ctx, &steps, `
		SELECT d.id AS dish_id, d.name AS dish_name, s.station_id, s.duration_ms
		FROM dishes d JOIN dish_steps s ON s.dish_id = d.id
		WHERE d.restaurant_id = ?
		ORDER BY d.id, s.seq`, id); err != nil {
		return nil, fmt.Errorf("list dishes: %w", err)
	}
	for _, s := range steps {
		if n := len(rest.Dishes); n == 0 || rest.Dishes[n-1].ID != s.DishID {
			rest.Dishes = append(rest.Dishes, domain.Dish{ID: s.DishID, Name: s.DishName})
		}
		last := &rest.Dishes[len(rest.Dishes)-1]
		last.Steps = append(last.Steps, domain.DishStep{StationID: s.StationID, Duration: msDur(s.DurationMs)})
	}
	return rest, nil
}
