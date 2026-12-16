// Package plan registers read-only resource reconciliation planning.
package plan

import (
	"context"
	"io"

	"github.com/containeroo/tinyflags"

	"github.com/containeroo/echoctl/internal/command/appflags"
	"github.com/containeroo/echoctl/internal/declarative"
)

// Register adds a plan command that reads remote metadata without mutating resources.
func Register(root *tinyflags.Command, userAgent string, stdout io.Writer) {
	command := root.Command("plan", "Preview desired resource changes without applying them")
	command.NoPositional()

	connection := appflags.RegisterManagement(command, userAgent)
	file := appflags.RegisterManifest(command)
	state := appflags.RegisterState(command)

	command.Run(func(ctx context.Context) error {
		manifest, err := declarative.Load(*file)
		if err != nil {
			return err
		}

		api, err := connection.Client()
		if err != nil {
			return err
		}

		return declarative.Plan(ctx, api, manifest, *state, stdout)
	})
}
