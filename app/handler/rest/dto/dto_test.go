package dto

import (
	"errors"
	"strings"
	"testing"

	"github.com/moonwalk/eta/pkg/customErrors"
)

func validRestaurant() CreateRestaurantRequest {
	return CreateRestaurantRequest{
		Name:     " Test Diner ",
		Stations: []StationInput{{Name: "Grill", Capacity: 2}},
		Dishes:   []DishInput{{Name: "Burger", Steps: []StepInput{{Station: "grill", DurationSeconds: 60}}}},
	}
}

func TestCreateRestaurantValidate(t *testing.T) {
	ok := validRestaurant()
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	if ok.Name != "Test Diner" {
		t.Errorf("name not trimmed: %q", ok.Name)
	}

	cases := map[string]func(r *CreateRestaurantRequest){
		"blank name":    func(r *CreateRestaurantRequest) { r.Name = "   " },
		"name too long": func(r *CreateRestaurantRequest) { r.Name = strings.Repeat("a", MaxNameLen+1) },
		"no stations":   func(r *CreateRestaurantRequest) { r.Stations = nil },
		"zero capacity": func(r *CreateRestaurantRequest) { r.Stations[0].Capacity = 0 },
		"duplicate station": func(r *CreateRestaurantRequest) {
			r.Stations = append(r.Stations, StationInput{Name: "GRILL", Capacity: 1})
		},
		"no dishes":               func(r *CreateRestaurantRequest) { r.Dishes = nil },
		"dish without steps":      func(r *CreateRestaurantRequest) { r.Dishes[0].Steps = nil },
		"step on unknown station": func(r *CreateRestaurantRequest) { r.Dishes[0].Steps[0].Station = "Oven" },
		"zero duration":           func(r *CreateRestaurantRequest) { r.Dishes[0].Steps[0].DurationSeconds = 0 },
		"duplicate dish": func(r *CreateRestaurantRequest) {
			r.Dishes = append(r.Dishes, DishInput{Name: "burger", Steps: r.Dishes[0].Steps})
		},
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			r := validRestaurant()
			mutate(&r)
			assertValidationError(t, r.Validate())
		})
	}
}

func TestPlaceOrderValidate(t *testing.T) {
	ok := PlaceOrderRequest{Items: []OrderItemInput{{DishID: 1, Quantity: 2}}}
	if err := ok.Validate(); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	cases := map[string]PlaceOrderRequest{
		"no items":       {},
		"zero quantity":  {Items: []OrderItemInput{{DishID: 1, Quantity: 0}}},
		"huge quantity":  {Items: []OrderItemInput{{DishID: 1, Quantity: MaxItemQuantity + 1}}},
		"duplicate dish": {Items: []OrderItemInput{{DishID: 1, Quantity: 1}, {DishID: 1, Quantity: 1}}},
	}
	for name, r := range cases {
		t.Run(name, func(t *testing.T) { assertValidationError(t, r.Validate()) })
	}
}

func assertValidationError(t *testing.T, err error) {
	t.Helper()
	var appErr *customErrors.AppError
	if !errors.As(err, &appErr) || appErr.Code != customErrors.CodeValidation {
		t.Errorf("want a validation error, got %v", err)
	}
}
