package retention

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/moonwalk/eta/app/domain"
)

// Stop must return whether or not Start ran, and be safe to repeat. A Stop that waited for a loop
// that never started would hang the server's shutdown.
func TestStopNeverHangs(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	newJanitor := func() *Janitor {
		return NewJanitor(nil, domain.SystemClock{}, time.Hour, time.Hour, logger)
	}

	for name, run := range map[string]func(j *Janitor){
		"never started": func(j *Janitor) { j.Stop(); j.Stop() },
		"started":       func(j *Janitor) { j.Start(); j.Stop(); j.Stop() },
		"start after stop": func(j *Janitor) {
			j.Stop()
			j.Start()
			j.Stop()
		},
	} {
		t.Run(name, func(t *testing.T) {
			done := make(chan struct{})
			go func() { run(newJanitor()); close(done) }()
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("Stop did not return")
			}
		})
	}
}
