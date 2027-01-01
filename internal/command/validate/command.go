// Package validate registers offline resource manifest validation.
package validate

import (
	"context"
	"fmt"
	"io"

	"github.com/containeroo/tinyflags"

	"github.com/containeroo/echoctl/internal/command/appflags"
	"github.com/containeroo/echoctl/internal/declarative"
)

// Register adds local validation without contacting Echo or writing state.
func Register(root *tinyflags.Command, stdout io.Writer) {
	command := root.Command("validate", "Validate a desired resource manifest locally")
	command.NoPositional()

	file := appflags.RegisterManifest(command)

	command.RunFunc(func(_ context.Context) error {
		manifest, err := declarative.Load(*file)
		if err != nil {
			return err
		}

		_, err = fmt.Fprintf(stdout, "Valid manifest: %d resource(s), %d prune selection(s)\n", len(manifest.Resources), len(manifest.Prune))
		return err
	})
}
