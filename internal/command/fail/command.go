// Package fail registers the manual failed completion subcommand.
package fail

import (
	"context"

	"github.com/containeroo/tinyflags"

	"github.com/containeroo/echo/pkg/protocol"
	"github.com/containeroo/echoctl/internal/command/appflags"
)

// Register adds explicit failure reporting with an optional diagnostic and exit code.
func Register(root *tinyflags.Command, userAgent string) {
	command := root.Command("fail", "Report an explicit failure or complete a failed execution")
	command.NoPositional()

	connection := appflags.RegisterReporting(command, userAgent)
	runID := appflags.RegisterRunID(command, false)
	message := appflags.RegisterMessage(command, "Optional plain-text failure message (maximum 2048 bytes)")
	code := command.Int("exit-code", 0, "Process exit code (1–255; zero selects the explicit failure endpoint)").
		Section(appflags.SectionExecution).
		Validate(tinyflags.Between(0, protocol.MaxExitCode)).
		Value()

	command.RunFunc(func(ctx context.Context) error {
		api, err := connection.Client()
		if err != nil {
			return err
		}

		if *code == 0 {
			return api.Fail(ctx, *runID, *message)
		}
		return api.Complete(ctx, *runID, *code, *message)
	})
}
