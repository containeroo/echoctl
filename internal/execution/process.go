package execution

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/containeroo/echo/pkg/protocol"
)

// outputDrainTimeout bounds waiting for pipes inherited by background descendants.
const outputDrainTimeout = time.Second

// command constructs the direct child without invoking a shell or changing its arguments.
func (j invocation) command(ctx context.Context, capture *tailBuffer) *exec.Cmd {
	cmd := exec.CommandContext(ctx, j.options.Args[0], j.options.Args[1:]...)
	cmd.WaitDelay = outputDrainTimeout
	cmd.Env = append(os.Environ(), RunIDEnv+"="+j.id)
	cmd.Stdin = j.options.Stdin
	cmd.Stdout = j.options.Stdout
	cmd.Stderr = j.options.Stderr

	if j.options.CaptureStderr {
		cmd.Stderr = io.MultiWriter(capture, j.options.Stderr)
	}

	return cmd
}

// execute starts the child, forwards termination signals and joins background work before returning.
func (j invocation) execute(ctx context.Context, cmd *exec.Cmd, signals <-chan os.Signal, interval time.Duration) (int, error, error) {
	if err := cmd.Start(); err != nil {
		if ctx.Err() != nil {
			return 1, ctx.Err(), nil
		}

		return startupExitCode(err), err, nil
	}

	stopForwarding := forwardSignals(cmd.Process, signals)
	stopHeartbeats := startHeartbeats(ctx, j.reporter, j.id, interval, j.options.Stderr)

	waitErr := cmd.Wait()
	stopForwarding()
	heartbeatErr := stopHeartbeats()

	// An output-copy failure is worth reporting, but must not replace the child's status.
	var exit *exec.ExitError

	if waitErr != nil && !errors.As(waitErr, &exit) {
		_, _ = fmt.Fprintf(j.options.Stderr, "echoctl: wait for command: %v\n", waitErr)
	}

	return processExitCode(cmd.ProcessState), nil, heartbeatErr
}

// startupExitCode distinguishes missing commands from other execution failures.
func startupExitCode(err error) int {
	if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
		return 127
	}

	return 126
}

// processExitCode maps a Unix signal termination to the usual shell exit status.
func processExitCode(state *os.ProcessState) int {
	if state == nil {
		return 1
	}

	if status, ok := state.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}

	if code := state.ExitCode(); protocol.ValidExitCode(code) {
		return code
	}
	return 1
}
