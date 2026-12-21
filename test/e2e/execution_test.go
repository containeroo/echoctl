//go:build e2e

package e2e

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"

	"syscall"
	"testing"
	"time"

	"github.com/containeroo/echo/pkg/protocol"
	"github.com/stretchr/testify/require"
)

// testExecution distinguishes loss of a reporter from a reported child failure.
func testExecution(t *testing.T, f fixture) {
	w := provision(t, f, "stall")
	w.run(t, 0, "ping")
	id, stop := w.startJob(t)

	// A progress report also renews liveness. Observe an automatic heartbeat first.
	w.awaitRun(t, id, runState{Outcome: "running", Heartbeat: true})
	w.run(t, 0, "progress", "--run-id", id, "--message", "Uploading")
	w.awaitRun(t, id, runState{Outcome: "running", Heartbeat: true, Progress: "Uploading"})
	w.assertSignal(t, "Scheduled job", "active")

	stop()
	w.awaitRun(t, id, runState{Outcome: "stalled", Heartbeat: true, Progress: "Uploading", Reason: "Execution heartbeat expired"})
	w.assertSignal(t, "Scheduled job", "missing")
	require.Equal(t, 1, w.events(t, "missing"))
	w.awaitNotifications(t, "missing")
}

// startJob gives the wrapper and child a private process group for abrupt shutdown.
func (w workflow) startJob(t *testing.T) (string, func()) {
	t.Helper()
	cmd := w.command(context.WithoutCancel(t.Context()), "run", "--heartbeat-interval", "1s", "--", "sh", "-c",
		`printf '%s' "$ECHOCTL__RUN_ID" > run-id && exec sleep 120`)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	require.NoError(t, cmd.Start())

	// Kill both processes so the wrapper cannot submit a final failure report.
	stop := func() {
		if cmd.ProcessState != nil {
			return
		}
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if err != nil {
			_ = cmd.Process.Kill()
		}
		waitErr := cmd.Wait()
		require.NoError(t, err)
		require.Error(t, waitErr)
	}
	t.Cleanup(stop)

	var id string
	require.Eventually(t, func() bool {
		data, err := os.ReadFile(filepath.Join(w.dir, "run-id"))
		id = string(data)
		return err == nil && protocol.ValidRunID(id)
	}, 10*time.Second, 100*time.Millisecond, "wrapped job did not publish its run ID")
	return id, stop
}

// runState captures only the persisted fields relevant to execution liveness.
type runState struct {
	Outcome   string
	Heartbeat bool
	Progress  string
	Reason    string
}

// awaitRun polls execution details that Echo does not expose through its public API.
func (w workflow) awaitRun(t *testing.T, id string, want runState) {
	t.Helper()
	require.True(t, protocol.ValidRunID(id))
	require.True(t, protocol.ValidRunID(w.id))
	project := os.Getenv("COMPOSE_PROJECT_NAME")
	require.NotEmpty(t, project)

	query := `
SELECT json_build_object(
    'outcome', outcome,
    'heartbeat', coalesce(last_heartbeat_at > started_at, false),
    'progress', progress_message,
    'reason', timeout_reason
)
FROM signal_runs
WHERE run_id = '` + id + `' AND signal_id = '` + w.id + `'`

	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	var got runState
	for ctx.Err() == nil {
		cmd := exec.CommandContext(ctx, "docker", "compose", "-p", project, "-f", "compose.yaml",
			"exec", "-T", "db", "psql", "-U", "echo", "-d", "echo", "-XAt", "-c", query)
		data, err := cmd.CombinedOutput()
		require.NoError(t, err, "reading execution %s: %s", id, data)
		if len(data) > 0 {
			require.NoError(t, json.Unmarshal(data, &got))
		}
		if got == want {
			return
		}
		time.Sleep(400 * time.Millisecond)
	}
	t.Fatalf("execution %s expected %+v, last observed %+v", id, want, got)
}
