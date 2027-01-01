// Package apply registers desired resource reconciliation.
package apply

import (
	"context"
	"io"

	"github.com/containeroo/tinyflags"

	"github.com/containeroo/echoctl/internal/command/appflags"
	"github.com/containeroo/echoctl/internal/declarative"
)

// Register adds resource application with separately authorized explicit pruning.
func Register(root *tinyflags.Command, userAgent string, stdout io.Writer) {
	command := root.Command("apply", "Reconcile desired resources through the Echo REST API")
	command.NoPositional()

	connection := appflags.RegisterManagement(command, userAgent)
	file := appflags.RegisterManifest(command)
	state := appflags.RegisterState(command)
	prune := command.Bool("prune", false, "Delete only state-owned resources explicitly listed in prune").Value()

	command.RunFunc(func(ctx context.Context) error {
		manifest, err := declarative.Load(*file)
		if err != nil {
			return err
		}

		api, err := connection.Client()
		if err != nil {
			return err
		}

		return declarative.Apply(ctx, api, manifest, *state, *prune, stdout)
	})
}
