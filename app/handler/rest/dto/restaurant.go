// Package dto holds the HTTP request and response shapes and the request checks that need no
// database. Checks that need stored data (does this dish exist?) live in the usecases.
package dto

import (
	"strings"
	"time"

	"github.com/moonwalk/eta/app/domain"
	"github.com/moonwalk/eta/pkg/customErrors"
)

// Limits on a restaurant definition. They keep one request from creating an unbounded amount of
// data in the in-memory database, and keep every bulk INSERT within SQLite's 32,766 values per
// statement: the biggest is the dish steps, MaxDishes * MaxStepsPerDish * 4 values = 24,000.
const (
	MaxNameLen         = 100
	MaxStations        = 50
	MaxStationCap      = 100
	MaxDishes          = 300
	MaxStepsPerDish    = 20
	MaxStepDurationSec = 4 * 60 * 60
)

// CreateRestaurantRequest onboards a restaurant (Part 2): its kitchen stations and its menu.
// Dish steps refer to stations by name.
type CreateRestaurantRequest struct {
	Name            string         `json:"name"`
	DefaultStrategy string         `json:"default_strategy"` // optional; see GET /strategies
	Stations        []StationInput `json:"stations"`
	Dishes          []DishInput    `json:"dishes"`
}

type StationInput struct {
	Name     string `json:"name"`
	Capacity int    `json:"capacity"`
}

type DishInput struct {
	Name  string      `json:"name"`
	Steps []StepInput `json:"steps"`
}

type StepInput struct {
	Station         string  `json:"station"`
	DurationSeconds float64 `json:"duration_seconds"`
}

// Validate trims names and checks the definition is complete and consistent.
func (r *CreateRestaurantRequest) Validate() error {
	r.Name = strings.TrimSpace(r.Name)
	r.DefaultStrategy = strings.TrimSpace(r.DefaultStrategy)
	if err := checkName(r.Name, "name"); err != nil {
		return err
	}

	if len(r.Stations) == 0 || len(r.Stations) > MaxStations {
		return customErrors.Validation(customErrors.MsgStationsRequired).WithDetails(map[string]any{"max": MaxStations})
	}
	stations := make(map[string]bool, len(r.Stations))
	for i := range r.Stations {
		s := &r.Stations[i]
		s.Name = strings.TrimSpace(s.Name)
		if err := checkName(s.Name, "stations.name"); err != nil {
			return err
		}
		if stations[strings.ToLower(s.Name)] {
			return customErrors.Validation(customErrors.MsgDuplicateName).WithDetails(map[string]any{"station": s.Name})
		}
		stations[strings.ToLower(s.Name)] = true
		if s.Capacity < 1 || s.Capacity > MaxStationCap {
			return customErrors.Validation(customErrors.MsgInvalidCapacity).WithDetails(map[string]any{"station": s.Name, "min": 1, "max": MaxStationCap})
		}
	}

	if len(r.Dishes) == 0 || len(r.Dishes) > MaxDishes {
		return customErrors.Validation(customErrors.MsgDishesRequired).WithDetails(map[string]any{"max": MaxDishes})
	}
	dishes := make(map[string]bool, len(r.Dishes))
	for i := range r.Dishes {
		d := &r.Dishes[i]
		d.Name = strings.TrimSpace(d.Name)
		if err := checkName(d.Name, "dishes.name"); err != nil {
			return err
		}
		if dishes[strings.ToLower(d.Name)] {
			return customErrors.Validation(customErrors.MsgDuplicateName).WithDetails(map[string]any{"dish": d.Name})
		}
		dishes[strings.ToLower(d.Name)] = true
		if len(d.Steps) == 0 || len(d.Steps) > MaxStepsPerDish {
			return customErrors.Validation(customErrors.MsgDishStepsRequired).WithDetails(map[string]any{"dish": d.Name, "max": MaxStepsPerDish})
		}
		for j := range d.Steps {
			st := &d.Steps[j]
			st.Station = strings.TrimSpace(st.Station)
			if !stations[strings.ToLower(st.Station)] {
				return customErrors.Validation(customErrors.MsgUnknownStation).WithDetails(map[string]any{"dish": d.Name, "station": st.Station})
			}
			if st.DurationSeconds <= 0 || st.DurationSeconds > MaxStepDurationSec {
				return customErrors.Validation(customErrors.MsgInvalidStepDuration).WithDetails(map[string]any{"dish": d.Name, "max_seconds": MaxStepDurationSec})
			}
		}
	}
	return nil
}

func checkName(name, field string) error {
	if name == "" {
		return customErrors.Validation(customErrors.MsgNameRequired).WithDetails(map[string]any{"field": field})
	}
	if len(name) > MaxNameLen {
		return customErrors.Validation(customErrors.MsgNameTooLong).WithDetails(map[string]any{"field": field, "max": MaxNameLen})
	}
	return nil
}

type RestaurantResponse struct {
	ID              int64             `json:"id"`
	Name            string            `json:"name"`
	DefaultStrategy string            `json:"default_strategy"`
	CreatedAt       time.Time         `json:"created_at"`
	Stations        []StationResponse `json:"stations"`
	Dishes          []DishResponse    `json:"dishes"`
}

type StationResponse struct {
	ID       int64  `json:"id"`
	Name     string `json:"name"`
	Capacity int    `json:"capacity"`
}

type DishResponse struct {
	ID    int64          `json:"id"`
	Name  string         `json:"name"`
	Steps []StepResponse `json:"steps"`
}

type StepResponse struct {
	StationID       int64   `json:"station_id"`
	DurationSeconds float64 `json:"duration_seconds"`
}

func NewRestaurantResponse(r *domain.Restaurant) RestaurantResponse {
	resp := RestaurantResponse{ID: r.ID, Name: r.Name, DefaultStrategy: r.DefaultStrategy, CreatedAt: r.CreatedAt.UTC()}
	for _, s := range r.Stations {
		resp.Stations = append(resp.Stations, StationResponse{ID: s.ID, Name: s.Name, Capacity: s.Capacity})
	}
	for _, d := range r.Dishes {
		dr := DishResponse{ID: d.ID, Name: d.Name}
		for _, st := range d.Steps {
			dr.Steps = append(dr.Steps, StepResponse{StationID: st.StationID, DurationSeconds: st.Duration.Seconds()})
		}
		resp.Dishes = append(resp.Dishes, dr)
	}
	return resp
}

type StrategyResponse struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}
