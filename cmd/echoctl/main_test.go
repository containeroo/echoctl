package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMainExitStatus(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	t.Run("successful workload", func(t *testing.T) {
		require.NoError(t, runCLI(t, "run", "--ping-url", server.URL+"/ping/job", "--", "/bin/sh", "-c", "exit 0"))
	})

	t.Run("failed workload", func(t *testing.T) {
		var exit *exec.ExitError
		require.ErrorAs(t, runCLI(t, "run", "--ping-url", server.URL+"/ping/job", "--", "/bin/sh", "-c", "exit 17"), &exit)
		assert.Equal(t, 17, exit.ExitCode())
	})

	t.Run("missing executable", func(t *testing.T) {
		var exit *exec.ExitError
		require.ErrorAs(t, runCLI(t, "run", "--ping-url", server.URL+"/ping/job", "--", t.TempDir()+"/missing"), &exit)
		assert.Equal(t, 127, exit.ExitCode())
	})

	t.Run("signal termination", func(t *testing.T) {
		var exit *exec.ExitError
		require.ErrorAs(t, runCLI(t, "run", "--ping-url", server.URL+"/ping/job", "--", "/bin/sh", "-c", "kill -TERM $$"), &exit)
		assert.Equal(t, 143, exit.ExitCode())
	})

	t.Run("invalid command", func(t *testing.T) {
		var exit *exec.ExitError
		require.ErrorAs(t, runCLI(t, "--invalid-flag"), &exit)
		assert.Equal(t, 1, exit.ExitCode())
	})
}

func runCLI(t *testing.T, args ...string) error {
	t.Helper()

	cmd := exec.CommandContext(t.Context(), os.Args[0], append([]string{"-test.run=^TestCLIProcess$", "--"}, args...)...)
	cmd.Env = append(os.Environ(), "ECHOCTL_TEST_PROCESS=1")

	return cmd.Run()
}

func TestCLIProcess(t *testing.T) {
	if os.Getenv("ECHOCTL_TEST_PROCESS") != "1" {
		return
	}

	os.Args = append([]string{"echoctl"}, os.Args[3:]...)
	main()
}
