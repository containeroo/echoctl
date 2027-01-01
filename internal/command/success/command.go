// Package success registers the manual successful completion subcommand.
package success

import (
	"context"

	"github.com/containeroo/tinyflags"

	"github.com/containeroo/echoctl/internal/command/appflags"
)

// Register adds the correlated successful completion command.
func Register(root *tinyflags.Command, userAgent string) {
	command := root.Command("success", "Complete an execution with exit code zero")
	command.NoPositional()

	connection := appflags.RegisterReporting(command, userAgent)
	runID := appflags.RegisterRunID(command, true)
	message := appflags.RegisterMessage(command, "Optional plain-text execution summary (maximum 2048 bytes)")

	command.RunFunc(func(ctx context.Context) error {
		api, err := connection.Client()
		if err != nil {
			return err
		}

		return api.Complete(ctx, *runID, 0, *message)
	})
}
