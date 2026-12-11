package cli

import (
	"errors"
	"fmt"
	"io"

	"github.com/containeroo/echoctl/internal/execution"
)

// writeError prints CLI and startup errors without duplicating ordinary child diagnostics.
func writeError(stderr io.Writer, err error) {
	if err == nil || stderr == nil {
		return
	}

	if exit, ok := errors.AsType[*execution.ExitError](err); ok && exit.Cause == nil {
		return
	}

	_, _ = fmt.Fprintln(stderr, err)
}
