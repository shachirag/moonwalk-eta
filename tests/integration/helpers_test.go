// Package integration runs the whole service (HTTP router, usecases, repositories and a real
// in-memory database) with a fake clock, so time-dependent behaviour is exact and fast.
package integration

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/moonwalk/eta/app/config"
	"github.com/moonwalk/eta/app/di"
	"github.com/moonwalk/eta/app/router"
)

// fakeClock is a settable clock, safe for concurrent use.
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

type env struct {
	t         *testing.T
	server    *httptest.Server
	clock     *fakeClock
	container *di.Container
}

// newEnv starts an isolated service: its own database, clock and HTTP server.
func newEnv(t *testing.T) *env {
	t.Helper()
	cfg := &config.Config{
		DBName:          "test_" + strings.NewReplacer("/", "_", " ", "_").Replace(t.Name()),
		RequestTimeout:  5 * time.Second,
		Retention:       time.Hour,
		JanitorInterval: time.Hour,
	}
	clock := &fakeClock{t: time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	container, cleanup, err := di.NewDI(context.Background(), cfg, logger, clock)
	if err != nil {
		t.Fatalf("NewDI: %v", err)
	}
	server := httptest.NewServer(router.NewEchoServer(logger, cfg.RequestTimeout, container.RESTHandlers...))
	t.Cleanup(func() {
		server.Close()
		cleanup()
	})
	return &env{t: t, server: server, clock: clock, container: container}
}

// envelope mirrors utils.Envelope with the data left raw for the caller to decode.
type envelope struct {
	Success bool            `json:"success"`
	Data    json.RawMessage `json:"data"`
	Error   *struct {
		Code    string         `json:"code"`
		Message string         `json:"message"`
		Details map[string]any `json:"details"`
	} `json:"error"`
}

// call sends a request and returns the status and decoded envelope. If out is non-nil, the data
// field is decoded into it.
func (e *env) call(method, path string, body any, out any) (int, envelope) {
	e.t.Helper()
	var reader io.Reader
	switch b := body.(type) {
	case nil:
	case string:
		reader = strings.NewReader(b)
	default:
		raw, err := json.Marshal(b)
		if err != nil {
			e.t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, e.server.URL+path, reader)
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := e.server.Client().Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()

	var env envelope
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		e.t.Fatalf("%s %s: decode: %v", method, path, err)
	}
	if out != nil && env.Success {
		if err := json.Unmarshal(env.Data, out); err != nil {
			e.t.Fatalf("%s %s: decode data: %v", method, path, err)
		}
	}
	return resp.StatusCode, env
}

// mustCall is call that fails the test unless the status is want.
func (e *env) mustCall(want int, method, path string, body any, out any) envelope {
	e.t.Helper()
	status, env := e.call(method, path, body, out)
	if status != want {
		e.t.Fatalf("%s %s: status %d, want %d, body %+v", method, path, status, want, env.Error)
	}
	return env
}

// Test kitchen, same numbers as the estimator unit tests:
// Burger = Grill(cap 2) 400s -> Assembly(cap 1) 100s; Shake = Drinks(cap 1) 150s.
type restaurant struct {
	ID     int64 `json:"id"`
	Dishes []struct {
		ID   int64  `json:"id"`
		Name string `json:"name"`
	} `json:"dishes"`
}

func (r restaurant) dish(name string) int64 {
	for _, d := range r.Dishes {
		if d.Name == name {
			return d.ID
		}
	}
	panic("no dish " + name)
}

func (e *env) createRestaurant(name, strategy string) restaurant {
	e.t.Helper()
	var r restaurant
	e.mustCall(http.StatusCreated, http.MethodPost, "/restaurants", map[string]any{
		"name":             name,
		"default_strategy": strategy,
		"stations": []map[string]any{
			{"name": "Grill", "capacity": 2},
			{"name": "Assembly", "capacity": 1},
			{"name": "Drinks", "capacity": 1},
		},
		"dishes": []map[string]any{
			{"name": "Burger", "steps": []map[string]any{{"station": "Grill", "duration_seconds": 400}, {"station": "Assembly", "duration_seconds": 100}}},
			{"name": "Shake", "steps": []map[string]any{{"station": "Drinks", "duration_seconds": 150}}},
		},
	}, &r)
	return r
}

type eta struct {
	OrderID          int64     `json:"order_id"`
	Status           string    `json:"status"`
	Strategy         string    `json:"strategy"`
	RemainingSeconds int64     `json:"remaining_seconds"`
	EstimatedReadyAt time.Time `json:"estimated_ready_at"`
	ServerTime       time.Time `json:"server_time"`
}

func (e *env) place(rid int64, strategy string, items ...[2]int64) eta {
	e.t.Helper()
	var list []map[string]int64
	for _, it := range items {
		list = append(list, map[string]int64{"dish_id": it[0], "quantity": it[1]})
	}
	var out eta
	e.mustCall(http.StatusCreated, http.MethodPost, fmt.Sprintf("/restaurants/%d/orders", rid),
		map[string]any{"items": list, "strategy": strategy}, &out)
	return out
}

func (e *env) eta(rid, oid int64) eta {
	e.t.Helper()
	var out eta
	e.mustCall(http.StatusOK, http.MethodGet, fmt.Sprintf("/restaurants/%d/orders/%d/eta", rid, oid), nil, &out)
	return out
}

func (e *env) setStatus(rid, oid int64, status string) {
	e.t.Helper()
	e.mustCall(http.StatusOK, http.MethodPatch, fmt.Sprintf("/restaurants/%d/orders/%d/status", rid, oid),
		map[string]string{"status": status}, nil)
}

type estimation struct {
	Strategy              string   `json:"strategy"`
	Trigger               string   `json:"trigger"`
	OrderStatus           string   `json:"order_status"`
	BacklogOrders         int      `json:"backlog_orders_ahead"`
	BacklogUnits          int      `json:"backlog_units_ahead"`
	ElapsedSeconds        float64  `json:"elapsed_seconds"`
	RemainingSeconds      float64  `json:"remaining_seconds"`
	EstimatedTotalSeconds float64  `json:"estimated_total_seconds"`
	ActualTotalSeconds    *float64 `json:"actual_total_seconds"`
}

func (e *env) estimations(rid, oid int64) []estimation {
	e.t.Helper()
	var out []estimation
	e.mustCall(http.StatusOK, http.MethodGet, fmt.Sprintf("/restaurants/%d/orders/%d/estimations", rid, oid), nil, &out)
	return out
}
