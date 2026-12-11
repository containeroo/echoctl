// Package cli defines the echoctl command tree and dispatches individual commands.
package cli

import (
	"context"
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
)

// Run parses and executes one echoctl command.
func Run(ctx context.Context, args []string, version string, stdin io.Reader, stdout, stderr io.Writer) error {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}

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
		return handleParseError(stdout, stderr, err)
	}

	err = runner.Run(ctx)
	writeError(stderr, err)
	return err
}

// handleParseError renders informational output or a parse failure exactly once.
func handleParseError(stdout, stderr io.Writer, err error) error {
	if tinyflags.IsHelpRequested(err) || tinyflags.IsVersionRequested(err) {
		if _, writeErr := fmt.Fprint(stdout, err.Error()); writeErr != nil {
			writeError(stderr, writeErr)
			return writeErr
		}
		return nil
	}
	if tinyflags.IsCommandRequired(err) {
		help, _ := tinyflags.HelpText(err)
		if help != "" {
			// Retain the parse error even if stderr is unavailable.
			_, _ = fmt.Fprint(stderr, help)
			return err
		}
	}
	writeError(stderr, err)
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
