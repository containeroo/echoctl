// Package export registers read-only resource inventory export.
package export

import (
	"context"
	"io"

	"github.com/containeroo/tinyflags"

	"github.com/containeroo/echoctl/internal/command/appflags"
	"github.com/containeroo/echoctl/internal/declarative"
)

// Register adds metadata export without reading or reconstructing credentials.
func Register(root *tinyflags.Command, userAgent string, stdout io.Writer) {
	command := root.Command("export", "Export visible resource metadata as a JSON inventory")
	command.NoPositional()

	connection := appflags.RegisterManagement(command, userAgent)
	group := command.String("group", "", "Optional immutable group UUID; default is all visible groups").Value()
	global := command.Bool("global", false, "Include administrator-only global receivers and secrets").Value()

	command.RunFunc(func(ctx context.Context) error {
		api, err := connection.Client()
		if err != nil {
			return err
		}

		return declarative.Export(ctx, api, *group, *global, stdout)
	})
}
