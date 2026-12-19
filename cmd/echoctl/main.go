// Command echoctl reports heartbeats and monitored command executions to Echo.
package main

import (
	"context"
	"errors"
	"os"

	"github.com/containeroo/echoctl/internal/cli"
	"github.com/containeroo/echoctl/internal/command/plan"
	"github.com/containeroo/echoctl/internal/execution"
)

// Version is set by the release build.
var Version = "dev"

// main executes the CLI and exits with the appropriate status.
func main() {
	err := cli.Run(context.Background(), os.Args[1:], Version, os.Stdin, os.Stdout, os.Stderr)
	if err == nil {
		return
	}

	if errors.Is(err, plan.ErrChanges) {
		os.Exit(2)
	}

	if exit, ok := errors.AsType[*execution.ExitError](err); ok {
		os.Exit(exit.Code)
	}

	os.Exit(1)
}
