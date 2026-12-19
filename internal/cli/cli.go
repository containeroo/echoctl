// Package cli defines the echoctl command tree and dispatches individual commands.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/containeroo/tinyflags"

	"github.com/containeroo/echoctl/internal/command/apply"
	"github.com/containeroo/echoctl/internal/command/export"
	"github.com/containeroo/echoctl/internal/command/fail"
	"github.com/containeroo/echoctl/internal/command/heartbeat"
	"github.com/containeroo/echoctl/internal/command/ping"
	"github.com/containeroo/echoctl/internal/command/plan"
	"github.com/containeroo/echoctl/internal/command/progress"
	"github.com/containeroo/echoctl/internal/command/run"
	"github.com/containeroo/echoctl/internal/command/start"
	"github.com/containeroo/echoctl/internal/command/success"
	"github.com/containeroo/echoctl/internal/command/validate"
	"github.com/containeroo/echoctl/internal/execution"
)

// Run parses and executes one echoctl command.
func Run(ctx context.Context, args []string, version string, stdin io.Reader, stdout, stderr io.Writer) error {
	root := tinyflags.NewCommand("echoctl", tinyflags.ContinueOnError).RequireCommand()
	root.Version(version)
	root.EnvPrefix("ECHOCTL_")
	root.HideEnvs()
	root.Note("\nFlags can also be set using ECHOCTL__<FLAG_NAME> environment variables; for example ECHOCTL__PING_URL or ECHOCTL__API_URL.")

	agent := userAgent(version)
	run.Register(root, agent, stdin, stdout, stderr)
	ping.Register(root, agent)
	start.Register(root, agent, stdout)
	heartbeat.Register(root, agent)
	progress.Register(root, agent)
	success.Register(root, agent)
	fail.Register(root, agent)

	validate.Register(root, stdout)
	plan.Register(root, agent, stdout)
	apply.Register(root, agent, stdout)
	export.Register(root, agent, stdout)

	runner, err := root.ParseRunner(args)
	if err != nil {
		if tinyflags.IsHelpRequested(err) || tinyflags.IsVersionRequested(err) {
			if _, err := fmt.Fprint(stdout, err.Error()); err != nil {
				_, _ = fmt.Fprintln(stderr, err)
				return err
			}

			return nil
		}

		_, _ = fmt.Fprintln(stderr, err)
		return err
	}

	err = runner.Run(ctx)
	if err == nil {
		return nil
	}

	if errors.Is(err, plan.ErrChanges) {
		return err
	}

	// Ordinary child failures are communicated by their exit status, not an extra diagnostic.
	if exit, ok := errors.AsType[*execution.ExitError](err); ok && exit.Cause == nil {
		return err
	}

	_, _ = fmt.Fprintln(stderr, err)
	return err
}

// userAgent formats build metadata once for all outbound reports.
func userAgent(version string) string {
	version = strings.TrimPrefix(strings.TrimSpace(version), "v")
	if version == "" {
		version = "dev"
	}
	return "echoctl/" + version
}
