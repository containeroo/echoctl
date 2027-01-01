// Package run registers the monitored command execution subcommand.
package run

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/containeroo/tinyflags"

	"github.com/containeroo/echo/pkg/protocol"
	"github.com/containeroo/echoctl/internal/command/appflags"
	"github.com/containeroo/echoctl/internal/execution"
)

// Register adds the wrapper command and its execution options.
func Register(root *tinyflags.Command, userAgent string, stdin io.Reader, stdout, stderr io.Writer) {
	command := root.Command("run", "Monitor a command: echoctl run [flags] -- executable [arguments]")
	command.MinPositional(1)

	connection := appflags.RegisterReporting(command, userAgent)
	capture := command.Bool("capture-stderr", false, "Send up to 2048 bytes of stderr as a failure message (may contain sensitive data)").
		Section(appflags.SectionExecution).
		Value()

	failOnReportError := command.Bool("fail-on-report-error", false, "Return a failure if any execution report fails and the child succeeds").
		Section(appflags.SectionExecution).
		Value()

	interval := command.Duration("heartbeat-interval", 0, "Report process liveness periodically (0 disables heartbeats)").
		Section(appflags.SectionExecution).
		Validate(tinyflags.NonNegative[time.Duration]()).
		Value()
	summary := command.String("success-message", "", "Optional plain-text summary on success (maximum 2048 bytes)").
		Section(appflags.SectionExecution).
		Validate(protocol.ValidateMessage).
		Value()

	command.RunFunc(func(ctx context.Context) error {
		args, err := childArguments(command)
		if err != nil {
			return err
		}

		api, err := connection.Client()
		if err != nil {
			return err
		}

		return execution.Run(ctx, api, execution.Options{
			Args:              args,
			Stdin:             stdin,
			Stdout:            stdout,
			Stderr:            stderr,
			CaptureStderr:     *capture,
			FailOnReportError: *failOnReportError,
			HeartbeatInterval: *interval,
			SuccessMessage:    *summary,
		})
	})
}

// childArguments requires all child arguments to follow tinyflags' end-of-options boundary.
func childArguments(command *tinyflags.Command) ([]string, error) {
	index, ok := command.DashDashIndex()
	args := command.Args()
	if !ok || index != 0 || len(args) == 0 {
		return nil, errors.New("run requires a command after -- and no positional arguments before --")
	}
	return args, nil
}
