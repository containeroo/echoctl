// Package progress registers the execution progress subcommand.
package progress

import (
	"context"

	"github.com/containeroo/tinyflags"

	"github.com/containeroo/echoctl/internal/command/appflags"
)

// Register adds correlated execution progress reporting.
func Register(root *tinyflags.Command, userAgent string) {
	command := root.Command("progress", "Report explicit progress for a running execution")
	command.NoPositional()

	connection := appflags.RegisterReporting(command, userAgent)
	runID := appflags.RegisterRunID(command, true)
	message := appflags.RegisterMessage(command, "Optional plain-text progress message (maximum 2048 bytes)")

	command.RunFunc(func(ctx context.Context) error {
		api, err := connection.Client()
		if err != nil {
			return err
		}

		return api.Progress(ctx, *runID, *message)
	})
}
