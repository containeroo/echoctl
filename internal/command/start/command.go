// Package start registers the manual execution start subcommand.
package start

import (
	"context"
	"fmt"
	"io"

	"github.com/containeroo/tinyflags"

	"github.com/containeroo/echo/pkg/protocol"
	"github.com/containeroo/echoctl/internal/command/appflags"
)

// Register adds the start command, which prints the accepted correlation ID.
func Register(root *tinyflags.Command, userAgent string, stdout io.Writer) {
	command := root.Command("start", "Start an execution and print its UUID")
	command.NoPositional()

	connection := appflags.RegisterReporting(command, userAgent)
	runID := appflags.RegisterRunID(command, false)

	command.RunFunc(func(ctx context.Context) error {
		api, err := connection.Client()
		if err != nil {
			return err
		}

		id := *runID
		if id == "" {
			id = protocol.NewRunID()
		}

		if err := api.Start(ctx, id); err != nil {
			return err
		}

		_, err = fmt.Fprintln(stdout, id)
		return err
	})
}
