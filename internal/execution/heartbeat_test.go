package execution

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStartHeartbeats(t *testing.T) {
	t.Parallel()

	t.Run("zero interval disables reporting", func(t *testing.T) {
		t.Parallel()

		reporter := &testReporter{heartbeat: func(context.Context, string) error {
			t.Error("unexpected heartbeat")
			return nil
		}}
		stop := startHeartbeats(t.Context(), reporter, "id", 0, io.Discard)
		require.NoError(t, stop())
	})

	t.Run("cancels and joins an in-flight request", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		started := make(chan struct{})
		finished := make(chan struct{})
		reporter := &testReporter{heartbeat: func(ctx context.Context, _ string) error {
			close(started)
			<-ctx.Done()
			close(finished)
			return ctx.Err()
		}}
		var stderr bytes.Buffer
		stop := startHeartbeats(ctx, reporter, "id", time.Millisecond, &stderr)
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("heartbeat did not start")
		}
		require.NoError(t, stop())
		select {
		case <-finished:
		default:
			t.Fatal("heartbeat not joined")
		}
		assert.Empty(t, stderr.String())
	})

	t.Run("reports bounded errors without affecting execution", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		second := make(chan struct{})
		var calls int
		reporter := &testReporter{heartbeat: func(ctx context.Context, _ string) error {
			calls++
			if calls == 1 {
				return errors.New("server unavailable")
			}
			close(second)
			<-ctx.Done()
			return ctx.Err()
		}}
		var stderr bytes.Buffer
		stop := startHeartbeats(ctx, reporter, "id", time.Millisecond, &stderr)
		select {
		case <-second:
		case <-ctx.Done():
			t.Fatal("second heartbeat did not start")
		}
		require.ErrorContains(t, stop(), "server unavailable")
		require.Equal(t, 2, calls)
		assert.Contains(t, stderr.String(), "1 heartbeat report(s) failed")
		assert.Contains(t, stderr.String(), "server unavailable")
	})
}
