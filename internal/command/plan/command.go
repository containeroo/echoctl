// Package plan registers read-only resource reconciliation planning.
package plan

import (
	"context"
	"errors"
	"io"

	"github.com/containeroo/tinyflags"

	"github.com/containeroo/echoctl/internal/command/appflags"
	"github.com/containeroo/echoctl/internal/declarative"
)

// ErrChanges indicates a successful detailed plan with pending changes.
var ErrChanges = errors.New("plan contains changes")

// Register adds a plan command that reads remote metadata without mutating resources.
func Register(root *tinyflags.Command, userAgent string, stdout io.Writer) {
	command := root.Command("plan", "Preview desired resource changes without applying them")
	command.NoPositional()

	connection := appflags.RegisterManagement(command, userAgent)
	file := appflags.RegisterManifest(command)
	state := appflags.RegisterState(command)
	detailed := command.Bool("detailed-exitcode", false, "Exit with status 2 when the plan contains changes").Value()

	command.RunFunc(func(ctx context.Context) error {
		manifest, err := declarative.Load(*file)
		if err != nil {
			return err
		}

		api, err := connection.Client()
		if err != nil {
			return err
		}

		changed, err := declarative.PlanWithChanges(ctx, api, manifest, *state, stdout)
		if err != nil {
			return err
		}

		if *detailed && changed {
			return ErrChanges
		}

		return nil
	})
}
