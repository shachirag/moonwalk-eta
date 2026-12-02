package domain

import "testing"

func TestStatusTransitions(t *testing.T) {
	all := []OrderStatus{StatusPlaced, StatusPreparing, StatusReady, StatusCancelled}
	allowed := map[[2]OrderStatus]bool{
		{StatusPlaced, StatusPreparing}:    true,
		{StatusPlaced, StatusCancelled}:    true,
		{StatusPreparing, StatusReady}:     true,
		{StatusPreparing, StatusCancelled}: true,
	}
	for _, from := range all {
		for _, to := range all {
			if got := from.CanMoveTo(to); got != allowed[[2]OrderStatus{from, to}] {
				t.Errorf("%s -> %s: got %v", from, to, got)
			}
		}
	}
}

func TestParseOrderStatus(t *testing.T) {
	if s, ok := ParseOrderStatus("READY"); !ok || s != StatusReady {
		t.Errorf("READY: got %q %v", s, ok)
	}
	if _, ok := ParseOrderStatus("DONE"); ok {
		t.Error("DONE must not parse")
	}
}
