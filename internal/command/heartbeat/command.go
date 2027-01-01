// Package heartbeat registers the execution heartbeat subcommand.
package heartbeat

import (
	"context"

	"github.com/containeroo/tinyflags"

	"github.com/containeroo/echoctl/internal/command/appflags"
)

// Register adds correlated execution heartbeat reporting.
func Register(root *tinyflags.Command, userAgent string) {
	command := root.Command("heartbeat", "Report liveness for a running execution")
	command.NoPositional()

	connection := appflags.RegisterReporting(command, userAgent)
	runID := appflags.RegisterRunID(command, true)

	command.RunFunc(func(ctx context.Context) error {
		api, err := connection.Client()
		if err != nil {
			return err
		}

		return api.Heartbeat(ctx, *runID)
	})
}
