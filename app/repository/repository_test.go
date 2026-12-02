package repository

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/jmoiron/sqlx"
	"github.com/moonwalk/eta/app/domain"
	"github.com/moonwalk/eta/pkg/database"
)

func openDB(t *testing.T) *database.DB {
	t.Helper()
	db, err := database.Open(context.Background(), "repo_"+strings.ReplaceAll(t.Name(), "/", "_"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// TestQueryPlans guards the indexes of the queries every countdown poll runs: none may scan a
// whole table or sort in a temporary B-tree, so their cost stays flat as finished orders and poll
// records pile up during the day.
func TestQueryPlans(t *testing.T) {
	db := openDB(t)

	cases := []struct {
		name      string
		query     string
		args      []any
		wantIndex string // must appear in the plan, "" = any index
	}{
		{"active backlog", qActiveBacklog, []any{1}, "idx_orders_active"},
		{"get order", qGetOrder, []any{1, 1}, ""},
		{"list estimations", qListEstimations, []any{1, 1}, "idx_estimations_order"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var plan []struct {
				ID      int    `db:"id"`
				Parent  int    `db:"parent"`
				NotUsed int    `db:"notused"`
				Detail  string `db:"detail"`
			}
			if err := db.Select(&plan, "EXPLAIN QUERY PLAN "+c.query, c.args...); err != nil {
				t.Fatal(err)
			}
			var details []string
			for _, p := range plan {
				details = append(details, p.Detail)
			}
			all := strings.Join(details, " | ")
			t.Log(all)
			for _, d := range details {
				if strings.HasPrefix(d, "SCAN ") || strings.Contains(d, "TEMP B-TREE") {
					t.Errorf("plan step %q in: %s", d, all)
				}
			}
			if c.wantIndex != "" && !strings.Contains(all, c.wantIndex) {
				t.Errorf("plan does not use %s: %s", c.wantIndex, all)
			}
		})
	}
}

// TestBulkInsertLargestMenu creates the largest menu validation allows (300 dishes of 20 steps,
// all steps in one INSERT) and reads every step back with the right IDs.
func TestBulkInsertLargestMenu(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	repo := NewRestaurantRepository(db)

	rest := &domain.Restaurant{Name: "Big", DefaultStrategy: "simulation", CreatedAt: time.UnixMilli(0),
		Stations: []domain.Station{{Name: "Grill", Capacity: 2}, {Name: "Fryer", Capacity: 1}}}
	err := db.InTx(ctx, func(tx *sqlx.Tx) error {
		if err := repo.Create(ctx, tx, rest); err != nil {
			return err
		}
		for i := range 300 {
			d := domain.Dish{Name: fmt.Sprintf("Dish %d", i)}
			for s := range 20 {
				d.Steps = append(d.Steps, domain.DishStep{
					StationID: rest.Stations[s%2].ID,
					Duration:  time.Duration(i*100+s+1) * time.Millisecond,
				})
			}
			rest.Dishes = append(rest.Dishes, d)
		}
		return repo.CreateDishes(ctx, tx, rest.ID, rest.Dishes)
	})
	if err != nil {
		t.Fatal(err)
	}

	got, err := repo.Get(ctx, nil, rest.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Stations) != 2 || got.Stations[0].ID != rest.Stations[0].ID || got.Stations[1].ID != rest.Stations[1].ID {
		t.Fatalf("stations: got %+v, assigned %+v", got.Stations, rest.Stations)
	}
	if len(got.Dishes) != 300 {
		t.Fatalf("%d dishes, want 300", len(got.Dishes))
	}
	byID := make(map[int64]domain.Dish, len(got.Dishes))
	for _, d := range got.Dishes {
		byID[d.ID] = d
	}
	for _, want := range rest.Dishes {
		g, ok := byID[want.ID]
		if !ok || g.Name != want.Name || len(g.Steps) != 20 {
			t.Fatalf("dish %q (id %d): got %+v", want.Name, want.ID, g)
		}
		for s := range want.Steps {
			if g.Steps[s] != want.Steps[s] {
				t.Fatalf("dish %q step %d: got %+v, want %+v", want.Name, s, g.Steps[s], want.Steps[s])
			}
		}
	}
}

// TestOrdersReadWithItems checks that the joined order+items reads regroup rows correctly and
// keep arrival order.
func TestOrdersReadWithItems(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	restaurants, orders := NewRestaurantRepository(db), NewOrderRepository(db)

	rest := &domain.Restaurant{Name: "R", DefaultStrategy: "simulation", Stations: []domain.Station{{Name: "S", Capacity: 1}}}
	err := db.InTx(ctx, func(tx *sqlx.Tx) error {
		if err := restaurants.Create(ctx, tx, rest); err != nil {
			return err
		}
		rest.Dishes = []domain.Dish{
			{Name: "A", Steps: []domain.DishStep{{StationID: rest.Stations[0].ID, Duration: time.Second}}},
			{Name: "B", Steps: []domain.DishStep{{StationID: rest.Stations[0].ID, Duration: time.Second}}},
		}
		return restaurants.CreateDishes(ctx, tx, rest.ID, rest.Dishes)
	})
	if err != nil {
		t.Fatal(err)
	}
	a, b := rest.Dishes[0].ID, rest.Dishes[1].ID

	base := time.UnixMilli(1_000_000)
	placed := []domain.Order{
		{RestaurantID: rest.ID, Status: domain.StatusPlaced, Strategy: "simulation", PlacedAt: base,
			Items: []domain.OrderItem{{DishID: a, Quantity: 2}, {DishID: b, Quantity: 1}}},
		{RestaurantID: rest.ID, Status: domain.StatusReady, Strategy: "simulation", PlacedAt: base.Add(time.Second),
			Items: []domain.OrderItem{{DishID: a, Quantity: 1}}},
		{RestaurantID: rest.ID, Status: domain.StatusPreparing, Strategy: "simulation", PlacedAt: base.Add(2 * time.Second),
			Items: []domain.OrderItem{{DishID: b, Quantity: 3}}},
	}
	for i := range placed {
		if err := orders.Create(ctx, nil, &placed[i]); err != nil {
			t.Fatal(err)
		}
	}

	active, err := orders.ListActive(ctx, nil, rest.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 2 || active[0].ID != placed[0].ID || active[1].ID != placed[2].ID {
		t.Fatalf("active orders: %+v", active)
	}
	if len(active[0].Items) != 2 || active[0].Units() != 3 || len(active[1].Items) != 1 || active[1].Units() != 3 {
		t.Fatalf("items not regrouped: %+v", active)
	}

	got, err := orders.Get(ctx, nil, rest.ID, placed[1].ID)
	if err != nil || got.Status != domain.StatusReady || len(got.Items) != 1 {
		t.Fatalf("get: %+v, %v", got, err)
	}
	if _, err := orders.Get(ctx, nil, rest.ID+1, placed[1].ID); err != ErrNotFound {
		t.Fatalf("other restaurant's order: err %v, want ErrNotFound", err)
	}
}
