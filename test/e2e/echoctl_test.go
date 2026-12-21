//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/containeroo/echo/pkg/protocol"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// adminToken completes setup and obtains an instance token through Echo's browser forms.
func adminToken(t *testing.T, base string) string {
	t.Helper()

	jar, err := cookiejar.New(nil)
	require.NoError(t, err)
	client := &http.Client{Jar: jar, Timeout: 3 * time.Second}

	require.Eventually(t, func() bool {
		resp, err := client.Get(base + "/setup")
		if err != nil {
			return false
		}
		defer resp.Body.Close() // nolint:errcheck

		return resp.StatusCode == http.StatusOK && resp.Request.URL.Path == "/setup"
	}, 90*time.Second, 250*time.Millisecond, "Echo setup unavailable")
	post := func(path string, values url.Values) (string, string) {
		t.Helper()

		req, err := http.NewRequestWithContext(t.Context(), "POST", base+path, strings.NewReader(values.Encode()))
		require.NoError(t, err)
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		// Match the configured public origin while dialing the random host port.
		req.Header.Set("Origin", "http://localhost:8080")
		req.Host = "localhost:8080"

		resp, err := client.Do(req)
		require.NoError(t, err)

		defer resp.Body.Close() // nolint:errcheck

		body, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.Contains(t, []int{http.StatusOK, http.StatusCreated}, resp.StatusCode, path)

		return resp.Request.URL.Path, string(body)
	}

	password := rand.Text()
	form := url.Values{
		"username":        {"admin"},
		"password":        {password},
		"confirmPassword": {password},
		"setupToken":      {os.Getenv("E2E_SETUP_TOKEN")},
	}
	path, _ := post("/setup", form)

	if path == "/login" {
		path, _ = post("/login", url.Values{
			"username": {"admin"},
			"password": {password},
		},
		)
	}

	require.Equal(t, "/", path)
	_, body := post("/admin/api-tokens", url.Values{
		"operation":  {"create"},
		"name":       {"echoctl"},
		"permission": {"write"},
		"expiry":     {"30"},
	},
	)

	_, tail, ok := strings.Cut(body, `data-copy="`)

	require.True(t, ok, "missing API credential")
	token, _, ok := strings.Cut(tail, `"`)
	require.True(t, ok)
	require.NotEmpty(t, token)

	return token
}

// fixture isolates each suite from the host CLI configuration and state.
type fixture struct {
	// base is the published Echo URL.
	base string
	// binary is the absolute echoctl executable path.
	binary string
	// token grants access to this disposable instance.
	token string
	// dir holds the temporary declarative state.
	dir string
	// history identifies the signal created by apply.
	history string
	// ping selects the reporting endpoint for this scenario.
	ping string
}

// command constructs a child with isolated state and credentials.
func (f fixture) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, f.binary, args...)

	cmd.Dir = f.dir
	cmd.Env = []string{
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + f.dir,
		"ECHOCTL__API_URL=" + f.base,
		"ECHOCTL__API_TOKEN=" + f.token,
		"ECHOCTL__PING_URL=" + f.ping,
	}

	// Only manifest commands need the signing key. Wrapped jobs inherit the CLI environment.
	if len(args) > 0 && (args[0] == "apply" || args[0] == "plan" || args[0] == "validate") {
		cmd.Env = append(cmd.Env, "WEBHOOK_SECRET="+os.Getenv("E2E_WEBHOOK_SECRET"))
	}
	return cmd
}

// run executes the built CLI without inheriting developer credentials.
func (f fixture) run(t *testing.T, code int, args ...string) string {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()

	cmd := f.command(ctx, args...)

	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	data, err := cmd.Output()

	require.NoError(t, ctx.Err())
	require.NotNil(t, cmd.ProcessState, "%v", err)
	require.Equal(t, code, cmd.ProcessState.ExitCode(), "%s: %s", args[0], strings.ReplaceAll(stderr.String(), f.token, "[redacted]"))

	return strings.TrimSpace(string(data))
}

// historyURL checks exported metadata and locates the seeded signal.
func (f fixture) historyURL(t *testing.T) string {
	t.Helper()
	var result struct {
		Groups []struct {
			Group   struct{ ID string }
			Signals []struct{ ID, Title string }
		}
	}

	require.NoError(t, json.Unmarshal([]byte(f.run(t, 0, "export")), &result))
	require.Len(t, result.Groups, 1)

	group := result.Groups[0]
	require.Len(t, group.Signals, 1)

	signal := group.Signals[0]
	require.Equal(t, "Daily backup", signal.Title)

	return f.base + "/api/v1/groups/" + group.Group.ID + "/signals/" + signal.ID + "/history"
}

// events counts persisted events of a given kind independently of CLI output.
func (f fixture) events(t *testing.T, kind string) int {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), "GET", f.history, nil)
	require.NoError(t, err)

	req.Header.Set("Authorization", "Bearer "+f.token)
	client := &http.Client{Timeout: 5 * time.Second}

	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close() // nolint:errcheck

	require.Equal(t, http.StatusOK, resp.StatusCode)
	var rows []struct{ Kind string }

	require.NoError(t, json.NewDecoder(resp.Body).Decode(&rows))

	count := 0
	for _, row := range rows {
		if row.Kind == kind {
			count++
		}
	}

	return count
}

func TestEchoctl(t *testing.T) {
	base := os.Getenv("E2E_URL")
	binary := os.Getenv("E2E_BINARY")

	require.NotEmpty(t, base, "run make test-e2e")
	require.FileExists(t, binary)
	require.NotEmpty(t, os.Getenv("E2E_SETUP_TOKEN"))
	require.NotEmpty(t, os.Getenv("E2E_WEBHOOK_SECRET"))
	checkHookglass(t)
	token := adminToken(t, base)

	dir := t.TempDir()

	manifest, err := filepath.Abs("resources.yaml")
	require.NoError(t, err)

	f := fixture{base: base, binary: binary, token: token, dir: dir, ping: base + "/ping/backup"}
	run := f.run
	run(t, 0, "validate", "--file", manifest)

	require.Contains(t, run(t, 0, "plan", "--file", manifest), "2 change(s), 0 unchanged")
	require.Contains(t, run(t, 2, "plan", "--detailed-exitcode", "--file", manifest), "2 change(s), 0 unchanged")

	var before struct{ Groups []json.RawMessage }

	require.NoError(t, json.Unmarshal([]byte(run(t, 0, "export")), &before))
	require.Empty(t, before.Groups)
	run(t, 0, "apply", "--file", manifest)

	f.history = f.historyURL(t)
	events := f.events

	t.Run("reapplying preserves resource IDs", func(t *testing.T) {
		run(t, 0, "apply", "--file", manifest)

		assert.Equal(t, f.history, f.historyURL(t))
		assert.Contains(t, run(t, 0, "plan", "--file", manifest), "0 change(s), 2 unchanged")
		assert.Contains(t, run(t, 0, "plan", "--detailed-exitcode", "--file", manifest), "0 change(s), 2 unchanged")
	})

	t.Run("ping persists a success", func(t *testing.T) {
		n := events(t, "ping")
		run(t, 0, "ping")

		assert.Equal(t, n+1, events(t, "ping"))
	})

	t.Run("manual execution", func(t *testing.T) {
		n := events(t, "ping")
		id := run(t, 0, "start")
		require.True(t, protocol.ValidRunID(id))

		run(t, 0, "heartbeat", "--run-id", id)
		run(t, 0, "progress", "--run-id", id, "--message", "Uploading")
		run(t, 0, "success", "--run-id", id)

		assert.Equal(t, n+1, events(t, "ping"))
	})

	t.Run("successful command", func(t *testing.T) {
		n := events(t, "ping")
		run(t, 0, "run", "--", "sh", "-c", "exit 0")

		assert.Equal(t, n+1, events(t, "ping"))
	})

	t.Run("manual failure and recovery", func(t *testing.T) {
		missing := events(t, "missing")
		restored := events(t, "restored")

		run(t, 0, "fail")
		assert.Equal(t, missing+1, events(t, "missing"))

		run(t, 0, "ping")

		assert.Equal(t, restored+1, events(t, "restored"))
	})

	t.Run("failed command preserves exit code", func(t *testing.T) {
		n := events(t, "missing")
		run(t, 17, "run", "--", "sh", "-c", "exit 17")

		assert.Equal(t, n+1, events(t, "missing"))
	})

	t.Run("declarative lifecycle", func(t *testing.T) { testDeclarative(t, f) })
	t.Run("monitoring lifecycle", func(t *testing.T) { testMonitoring(t, f) })
	t.Run("execution monitoring", func(t *testing.T) { testExecution(t, f) })
}
