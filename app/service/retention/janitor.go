// Package retention keeps the in-memory database from growing without bound on a long-running
// server: finished orders (with their items and estimation records) are deleted once they are
// older than the retention window. Active orders are never touched.
package retention

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/moonwalk/eta/app/domain"
	"github.com/moonwalk/eta/app/repository"
)

// Janitor deletes old finished orders on a fixed interval.
//
// Usage: Start once at start-up, Stop once at shutdown (before closing the database). Stop is
// also safe to call twice, or without Start.
type Janitor struct {
	orders    repository.OrderRepository
	clock     domain.Clock
	retention time.Duration
	interval  time.Duration
	logger    *slog.Logger

	stop     chan struct{}  // closed by Stop to end the loop
	stopOnce sync.Once      // so a second Stop does not close the channel twice
	running  sync.WaitGroup // lets Stop wait for a sweep in progress
}

func NewJanitor(orders repository.OrderRepository, clock domain.Clock, retention, interval time.Duration, logger *slog.Logger) *Janitor {
	return &Janitor{orders: orders, clock: clock, retention: retention, interval: interval, logger: logger,
		stop: make(chan struct{})}
}

// Start runs a sweep every interval in the background until Stop.
func (j *Janitor) Start() {
	j.running.Add(1)
	go func() {
		defer j.running.Done()
		ticker := time.NewTicker(j.interval)
		defer ticker.Stop()
		for {
			select {
			case <-j.stop:
				return
			case <-ticker.C:
				j.RunOnce(context.Background())
			}
		}
	}()
}

// RunOnce deletes what is due now. A failure is logged and retried on the next tick: one failed
// sweep must not stop the server or the janitor.
func (j *Janitor) RunOnce(ctx context.Context) int64 {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	n, err := j.orders.DeleteFinishedBefore(ctx, j.clock.Now().Add(-j.retention))
	if err != nil {
		j.logger.Error("retention sweep failed", "error", err)
		return 0
	}
	if n > 0 {
		j.logger.Info("retention sweep", "deleted_orders", n)
	}
	return n
}

// Stop ends the background loop and waits until a sweep in progress has finished.
func (j *Janitor) Stop() {
	j.stopOnce.Do(func() { close(j.stop) })
	j.running.Wait()
}
