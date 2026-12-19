// Package execution wraps a command with configurable execution reporting.
package execution

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/containeroo/echo/pkg/protocol"
)

// RunIDEnv identifies the correlation ID inherited by wrapped commands.
const RunIDEnv = "ECHOCTL__RUN_ID"

// Reporter sends execution lifecycle events using bounded requests that honor context cancellation.
type Reporter interface {
	// Heartbeat renews the liveness deadline for a running execution.
	Heartbeat(context.Context, string) error
	// Start opens a correlated execution.
	Start(context.Context, string) error
	// Complete reports the final exit status and optional diagnostic.
	Complete(context.Context, string, int, string) error
}

// Options configures execution and its optional diagnostic capture.
type Options struct {
	// Args contains the executable and its literal argument vector.
	Args []string
	// Stdin is forwarded to the child process.
	Stdin io.Reader
	// Stdout is forwarded to the child process.
	Stdout io.Writer
	// Stderr receives child diagnostics and reporting warnings.
	Stderr io.Writer
	// CaptureStderr sends a bounded diagnostic only when the command fails.
	CaptureStderr bool
	// FailOnReportError returns a reporting error when the child succeeds but reporting fails.
	FailOnReportError bool
	// HeartbeatInterval enables periodic execution liveness reports when positive.
	HeartbeatInterval time.Duration
	// SuccessMessage is optional plain text sent only after a successful command.
	SuccessMessage string
}

// invocation holds the immutable settings and correlation ID of one monitored command.
type invocation struct {
	// reporter sends the lifecycle events to Echo.
	reporter Reporter
	// options contains the validated child configuration.
	options Options
	// id correlates every report for this execution.
	id string
}

// Run reports one correlated execution and preserves an unsuccessful workload status in an ExitError.
func Run(ctx context.Context, reporter Reporter, options Options) error {
	if err := options.validate(); err != nil {
		return err
	}

	if reporter == nil {
		return errors.New("execution reporter is required")
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	if options.Stderr == nil {
		options.Stderr = io.Discard
	}

	job := invocation{
		reporter: reporter,
		options:  options,
		id:       protocol.NewRunID(),
	}

	// Subscribe before the first request so termination during reporting cannot launch an unwanted child.
	signals := make(chan os.Signal, 2)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)

	return job.run(ctx, signals)
}

// validate checks execution options before any report or process is started.
func (o Options) validate() error {
	if len(o.Args) == 0 || o.Args[0] == "" {
		return errors.New("run requires a command after --")
	}

	if o.HeartbeatInterval < 0 {
		return errors.New("heartbeat interval must not be negative")
	}

	return protocol.ValidateMessage(o.SuccessMessage)
}

// run owns the start, execution and final reporting sequence.
func (j invocation) run(ctx context.Context, signals <-chan os.Signal) error {
	interrupted, startErr := j.reportStart(ctx, signals)
	warn(j.options.Stderr, "start", startErr)

	capture := tailBuffer{limit: protocol.MaxMessageBytes}
	code, cause, heartbeatErr := j.runChild(ctx, signals, interrupted, startErr, &capture)
	message := completionMessage(code, j.options, &capture)

	// Cancellation of the workload must not prevent its final bounded report.
	completionErr := j.reporter.Complete(context.WithoutCancel(ctx), j.id, code, message)
	warn(j.options.Stderr, "completion", completionErr)

	if code != 0 {
		return &ExitError{
			Code:  code,
			Cause: cause,
		}
	}

	if j.options.FailOnReportError {
		return errors.Join(reportError("start", startErr), reportError("heartbeat", heartbeatErr), reportError("completion", completionErr))
	}

	return nil
}

// reportError adds the lifecycle phase to a reporting failure.
func reportError(phase string, err error) error {
	if err == nil {
		return nil
	}

	return fmt.Errorf("%s report failed: %w", phase, err)
}

// reportStart cancels the initial request on termination and joins the listener before child startup.
func (j invocation) reportStart(ctx context.Context, signals <-chan os.Signal) (os.Signal, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	done := make(chan struct{})
	interrupted := make(chan os.Signal, 1)
	go func() {
		defer close(interrupted)
		select {
		case s := <-signals:
			interrupted <- s
			cancel()
		case <-done:
		}
	}()

	err := j.reporter.Start(ctx, j.id)
	close(done)

	return <-interrupted, err
}

// runChild checks cancellation before launch and disables heartbeats when start was not acknowledged.
func (j invocation) runChild(
	ctx context.Context,
	signals <-chan os.Signal,
	interrupted os.Signal,
	startErr error,
	capture *tailBuffer,
) (exitCode int, processErr error, reportErr error) {
	// The start listener may have stopped at the same time a signal arrived.
	if interrupted == nil {
		select {
		case interrupted = <-signals:
		default:
		}
	}

	if s, ok := interrupted.(syscall.Signal); ok {
		return 128 + int(s), nil, nil
	}

	if err := ctx.Err(); err != nil {
		return 1, err, nil
	}

	cmd := j.command(ctx, capture)
	interval := j.options.HeartbeatInterval

	if startErr != nil {
		interval = 0
	}

	return j.execute(ctx, cmd, signals, interval)
}

// completionMessage selects only the diagnostic appropriate to the process outcome.
func completionMessage(code int, options Options, capture *tailBuffer) string {
	if code == 0 {
		return options.SuccessMessage
	}

	if options.CaptureStderr {
		return capture.message()
	}

	return ""
}

// warn reports transport failures without changing the monitored command's result.
func warn(w io.Writer, phase string, err error) {
	if err == nil {
		return
	}

	_, _ = fmt.Fprintf(w, "echoctl: %s report failed: %s\n", phase, strings.TrimSpace(err.Error()))
}
