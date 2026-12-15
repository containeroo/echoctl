package execution

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/containeroo/echo/pkg/protocol"
)

// testReporter records lifecycle reports and allows tests to inject failures or blocking requests.
type testReporter struct {
	// start optionally overrides the start request result.
	start func(context.Context, string) error
	// heartbeat optionally overrides the heartbeat request result.
	heartbeat func(context.Context, string) error
	// started is the reported start correlation ID.
	started string
	// completed is the reported completion correlation ID.
	completed string
	// code is the reported completion exit status.
	code int
	// message is the reported completion diagnostic.
	message string
	// err is the default start and completion failure.
	err error
}

func (r *testReporter) Heartbeat(ctx context.Context, id string) error {
	if r.heartbeat != nil {
		return r.heartbeat(ctx, id)
	}
	return nil
}

func (r *testReporter) Start(ctx context.Context, id string) error {
	r.started = id
	if r.start != nil {
		return r.start(ctx, id)
	}
	return r.err
}

func (r *testReporter) Complete(_ context.Context, id string, code int, message string) error {
	r.completed = id
	r.code = code
	r.message = message
	return r.err
}

func TestRun(t *testing.T) {
	t.Parallel()

	t.Run("preserves arguments output and correlation", func(t *testing.T) {
		t.Parallel()

		var stdout, stderr bytes.Buffer
		reporter := &testReporter{}
		options := Options{
			Args:   []string{"/bin/sh", "-c", `printf '%s\n%s\n' "$1" "$ECHOCTL__RUN_ID"`, "--", "-literal argument"},
			Stdout: &stdout,
			Stderr: &stderr,
		}

		require.NoError(t, Run(t.Context(), reporter, options))

		require.True(t, protocol.ValidRunID(reporter.started))
		assert.Equal(t, byte('7'), reporter.started[14])
		assert.Equal(t, reporter.started, reporter.completed)
		assert.Zero(t, reporter.code)
		assert.Equal(t, "-literal argument\n"+reporter.started+"\n", stdout.String())
		assert.Empty(t, stderr.String())
	})

	t.Run("reporting failure does not prevent successful command", func(t *testing.T) {
		t.Parallel()

		var stdout, stderr bytes.Buffer
		reporter := &testReporter{err: errors.New("server unavailable")}
		options := Options{
			Args:   []string{"/bin/sh", "-c", "printf done"},
			Stdout: &stdout,
			Stderr: &stderr,
		}

		require.NoError(t, Run(t.Context(), reporter, options))

		assert.Equal(t, "done", stdout.String())
		assert.Contains(t, stderr.String(), "start report failed")
		assert.Contains(t, stderr.String(), "completion report failed")
		assert.Equal(t, reporter.started, reporter.completed)
	})

	t.Run("failed command reports exit code and optionally captures stderr", func(t *testing.T) {
		t.Parallel()

		var stderr bytes.Buffer
		reporter := &testReporter{err: errors.New("server unavailable")}
		options := Options{
			Args:          []string{"/bin/sh", "-c", "printf 'disk full\\n' >&2; exit 17"},
			Stdout:        io.Discard,
			Stderr:        &stderr,
			CaptureStderr: true,
		}

		err := Run(t.Context(), reporter, options)
		var exit *ExitError
		require.ErrorAs(t, err, &exit)
		assert.Equal(t, 17, exit.Code)
		assert.Nil(t, exit.Cause)

		assert.Equal(t, 17, reporter.code)
		assert.Equal(t, "disk full", reporter.message)
		assert.Contains(t, stderr.String(), "disk full\n")
	})

	t.Run("does not capture stderr by default", func(t *testing.T) {
		t.Parallel()

		reporter := &testReporter{}
		options := Options{
			Args:   []string{"/bin/sh", "-c", "printf private >&2; exit 2"},
			Stdout: io.Discard,
			Stderr: io.Discard,
		}

		require.Error(t, Run(t.Context(), reporter, options))
		assert.Empty(t, reporter.message)
	})

	t.Run("successful command never uploads captured output", func(t *testing.T) {
		t.Parallel()

		reporter := &testReporter{}
		options := Options{
			Args:          []string{"/bin/sh", "-c", "printf private >&2"},
			Stdout:        io.Discard,
			Stderr:        io.Discard,
			CaptureStderr: true,
		}

		require.NoError(t, Run(t.Context(), reporter, options))
		assert.Empty(t, reporter.message)
	})

	t.Run("missing executable reports shell-compatible exit code", func(t *testing.T) {
		t.Parallel()

		reporter := &testReporter{}
		options := Options{
			Args:   []string{t.TempDir() + "/missing"},
			Stdout: io.Discard,
			Stderr: io.Discard,
		}

		var exit *ExitError
		require.ErrorAs(t, Run(t.Context(), reporter, options), &exit)
		assert.Equal(t, 127, exit.Code)
		assert.True(t, errors.Is(exit, os.ErrNotExist))
		assert.Equal(t, 127, reporter.code)
		assert.Equal(t, reporter.started, reporter.completed)
	})

	t.Run("signal termination maps to shell exit status", func(t *testing.T) {
		t.Parallel()

		reporter := &testReporter{}
		options := Options{
			Args:   []string{"/bin/sh", "-c", "kill -TERM $$"},
			Stdout: io.Discard,
			Stderr: io.Discard,
		}

		var exit *ExitError
		require.ErrorAs(t, Run(t.Context(), reporter, options), &exit)
		assert.Equal(t, 143, exit.Code)
		assert.Equal(t, 143, reporter.code)
	})

	t.Run("missing command does not report an execution", func(t *testing.T) {
		t.Parallel()

		reporter := &testReporter{}
		err := Run(t.Context(), reporter, Options{})

		require.Error(t, err)
		assert.ErrorContains(t, err, "command after --")
		assert.Empty(t, reporter.started)
	})
}

func TestRunDoesNotWaitIndefinitelyForInheritedStderr(t *testing.T) {
	reporter := &testReporter{}
	var stderr bytes.Buffer
	started := time.Now()
	err := Run(t.Context(), reporter, Options{
		Args:          []string{"/bin/sh", "-c", "sleep 4 & exit 0"},
		Stderr:        &stderr,
		CaptureStderr: true,
	})
	require.NoError(t, err)
	assert.Less(t, time.Since(started), 3*time.Second)
	assert.Equal(t, reporter.started, reporter.completed)
	assert.Contains(t, stderr.String(), "wait for command")
}

func TestRunExecutionHealth(t *testing.T) {
	t.Parallel()

	t.Run("sends liveness while the child runs and joins before completion", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		marker := t.TempDir() + "/heartbeat"
		reporter := &testReporter{}
		var heartbeats int
		reporter.heartbeat = func(_ context.Context, id string) error {
			assert.Equal(t, reporter.started, id)
			assert.Empty(t, reporter.completed)
			heartbeats++
			return os.WriteFile(marker, []byte("ready"), 0o600)
		}
		options := Options{
			Args:              []string{"/bin/sh", "-c", `while [ ! -f "$1" ]; do sleep 0.02; done`, "--", marker},
			Stdout:            io.Discard,
			Stderr:            io.Discard,
			HeartbeatInterval: 10 * time.Millisecond,
			SuccessMessage:    "Backup complete",
		}

		require.NoError(t, Run(ctx, reporter, options))
		assert.Positive(t, heartbeats)
		assert.Equal(t, reporter.started, reporter.completed)
		assert.Equal(t, "Backup complete", reporter.message)
	})

	t.Run("success message is never sent for a failed command", func(t *testing.T) {
		t.Parallel()

		reporter := &testReporter{}
		err := Run(t.Context(), reporter, Options{
			Args:           []string{"/bin/sh", "-c", "exit 7"},
			Stdout:         io.Discard,
			Stderr:         io.Discard,
			SuccessMessage: "not successful",
		})
		require.Error(t, err)
		assert.Empty(t, reporter.message)
	})

	t.Run("invalid local configuration is rejected before reporting", func(t *testing.T) {
		t.Parallel()

		reporter := &testReporter{}
		options := Options{Args: []string{"/bin/true"}, HeartbeatInterval: -time.Second}
		require.Error(t, Run(t.Context(), reporter, options))
		options.HeartbeatInterval = 0
		options.SuccessMessage = "\xff"
		require.Error(t, Run(t.Context(), reporter, options))
		assert.Empty(t, reporter.started)
	})
}

func TestRunTermination(t *testing.T) {
	t.Parallel()

	t.Run("termination during start cancels reporting and does not launch child", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		signals := make(chan os.Signal, 1)
		marker := t.TempDir() + "/started"
		reporter := &testReporter{
			start: func(ctx context.Context, _ string) error {
				signals <- syscall.SIGTERM
				<-ctx.Done()
				return ctx.Err()
			},
		}
		job := invocation{
			reporter: reporter,
			id:       protocol.NewRunID(),
			options: Options{
				Args:   []string{"/bin/sh", "-c", `touch "$1"`, "--", marker},
				Stderr: io.Discard,
			},
		}

		var exit *ExitError
		require.ErrorAs(t, job.run(ctx, signals), &exit)
		assert.Equal(t, 143, exit.Code)
		assert.Equal(t, 143, reporter.code)
		assert.Equal(t, reporter.started, reporter.completed)
		assert.NoFileExists(t, marker)
		require.NoError(t, ctx.Err())
	})

	t.Run("forwards termination to a running direct child", func(t *testing.T) {
		t.Parallel()

		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		signals := make(chan os.Signal, 1)
		reporter := &testReporter{
			heartbeat: func(context.Context, string) error {
				select {
				case signals <- syscall.SIGTERM:
				default:
				}
				return nil
			},
		}
		job := invocation{
			reporter: reporter,
			id:       protocol.NewRunID(),
			options: Options{
				Args:              []string{"/bin/sleep", "30"},
				Stderr:            io.Discard,
				HeartbeatInterval: 10 * time.Millisecond,
			},
		}

		var exit *ExitError
		require.ErrorAs(t, job.run(ctx, signals), &exit)
		assert.Equal(t, 143, exit.Code)
		assert.Equal(t, 143, reporter.code)
		require.NoError(t, ctx.Err())
	})
}

func TestRunDiagnostics(t *testing.T) {
	t.Parallel()

	t.Run("capture works without a stderr destination", func(t *testing.T) {
		t.Parallel()

		reporter := &testReporter{}
		var exit *ExitError
		require.ErrorAs(t, Run(t.Context(), reporter, Options{
			Args:          []string{"/bin/sh", "-c", "printf 'disk full' >&2; exit 7"},
			CaptureStderr: true,
		}), &exit)
		assert.Equal(t, 7, exit.Code)
		assert.Equal(t, 7, reporter.code)
		assert.Equal(t, "disk full", reporter.message)
	})

	t.Run("missing reporter is rejected before launching a child", func(t *testing.T) {
		t.Parallel()

		require.ErrorContains(t, Run(t.Context(), nil, Options{Args: []string{"/bin/true"}}), "reporter is required")
	})

	t.Run("an output-copy error is reported without replacing the child status", func(t *testing.T) {
		t.Parallel()

		reporter := &testReporter{}
		var stderr bytes.Buffer
		require.NoError(t, Run(t.Context(), reporter, Options{
			Args:   []string{"/bin/sh", "-c", "printf done"},
			Stdout: failingWriter{},
			Stderr: &stderr,
		}))
		assert.Zero(t, reporter.code)
		assert.Contains(t, stderr.String(), "wait for command: output unavailable")
	})
}

// failingWriter simulates a closed output destination.
type failingWriter struct{}

// Write returns an output error without accepting any bytes.
func (failingWriter) Write([]byte) (int, error) {
	return 0, errors.New("output unavailable")
}
