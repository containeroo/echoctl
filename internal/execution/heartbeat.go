package execution

import (
	"context"
	"fmt"
	"io"
	"time"
)

// heartbeatResult holds bounded diagnostics for failed liveness reports.
type heartbeatResult struct {
	// count records how many heartbeat requests failed.
	count int
	// last holds the most recent failure without retaining an unbounded history.
	last error
}

// startHeartbeats starts a serial heartbeat loop and returns a cancellation-and-join function.
func startHeartbeats(ctx context.Context, reporter Reporter, id string, interval time.Duration, stderr io.Writer) func() error {
	if interval == 0 {
		return func() error { return nil }
	}

	ctx, cancel := context.WithCancel(ctx)
	done := make(chan heartbeatResult, 1)
	go func() {
		done <- heartbeatLoop(ctx, reporter, id, interval)
	}()

	return func() error {
		cancel()
		result := <-done
		// Print after the child exits to avoid racing with its stderr output.
		if result.count > 0 {
			_, _ = fmt.Fprintf(stderr, "echoctl: %d heartbeat report(s) failed (last: %v)\n", result.count, result.last)
		}

		return result.last
	}
}

// heartbeatLoop sends at most one liveness request at a time until canceled.
func heartbeatLoop(ctx context.Context, reporter Reporter, id string, interval time.Duration) heartbeatResult {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	var result heartbeatResult

	for {
		select {
		case <-ctx.Done():
			return result
		case <-ticker.C:
			if ctx.Err() != nil {
				return result
			}

			err := reporter.Heartbeat(ctx, id)
			if err != nil && ctx.Err() == nil {
				result.count++
				result.last = err
			}
		}
	}
}
