// Package ping registers the ordinary heartbeat subcommand.
package ping

import (
	"context"

	"github.com/containeroo/tinyflags"

	"github.com/containeroo/echoctl/internal/command/appflags"
)

// Register adds the uncorrelated heartbeat command.
func Register(root *tinyflags.Command, userAgent string) {
	command := root.Command("ping", "Report an ordinary signal heartbeat")
	command.NoPositional()

	connection := appflags.RegisterReporting(command, userAgent)

	command.RunFunc(func(ctx context.Context) error {
		api, err := connection.Client()
		if err != nil {
			return err
		}

		return api.Ping(ctx)
	})
}
