// Package domain holds the service's core types. It has no dependencies on storage or HTTP.
package domain

import "time"

// Restaurant is a tenant together with its kitchen layout and menu.
type Restaurant struct {
	ID              int64
	Name            string
	DefaultStrategy string // used for orders that do not ask for a strategy
	CreatedAt       time.Time
	Stations        []Station
	Dishes          []Dish
}

// Station is a kitchen resource. Capacity is the number of dishes it can work on at the same time
// (two grill cooks = capacity 2).
type Station struct {
	ID       int64
	Name     string
	Capacity int
}

// Dish is a menu item and its recipe: Steps run one after another, each on one station.
type Dish struct {
	ID    int64
	Name  string
	Steps []DishStep
}

// DishStep is one stage of a recipe.
type DishStep struct {
	StationID int64
	Duration  time.Duration
}

// Kitchen is the read-only view of a restaurant an estimator works on, indexed for lookups.
type Kitchen struct {
	Stations map[int64]Station
	Dishes   map[int64]Dish
}

// NewKitchen indexes a restaurant's stations and dishes.
func NewKitchen(r *Restaurant) Kitchen {
	k := Kitchen{
		Stations: make(map[int64]Station, len(r.Stations)),
		Dishes:   make(map[int64]Dish, len(r.Dishes)),
	}
	for _, s := range r.Stations {
		k.Stations[s.ID] = s
	}
	for _, d := range r.Dishes {
		k.Dishes[d.ID] = d
	}
	return k
}

// TotalCapacity is the number of dishes the whole kitchen can work on at once.
func (k Kitchen) TotalCapacity() int {
	total := 0
	for _, s := range k.Stations {
		total += s.Capacity
	}
	return total
}
