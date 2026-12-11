package cli

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/containeroo/echo/pkg/protocol"
	"github.com/containeroo/echoctl/internal/execution"
)

func TestRun(t *testing.T) {
	t.Parallel()

	t.Run("root help lists reporting and management subcommands", func(t *testing.T) {
		t.Parallel()

		var stdout bytes.Buffer
		require.NoError(t, Run(t.Context(), []string{"--help"}, "test", nil, &stdout, io.Discard))

		assert.Contains(t, stdout.String(), "run")
		assert.Contains(t, stdout.String(), "ping")
		assert.Contains(t, stdout.String(), "start")
		assert.Contains(t, stdout.String(), "success")
		assert.Contains(t, stdout.String(), "fail")
		assert.Contains(t, stdout.String(), "heartbeat")
		assert.Contains(t, stdout.String(), "progress")
		assert.Contains(t, stdout.String(), "validate")
		assert.Contains(t, stdout.String(), "plan")
		assert.Contains(t, stdout.String(), "apply")
		assert.Contains(t, stdout.String(), "export")
	})

	t.Run("run help exposes connection and capture options", func(t *testing.T) {
		t.Parallel()

		var stdout bytes.Buffer
		require.NoError(t, Run(t.Context(), []string{"run", "--help"}, "test", nil, &stdout, io.Discard))

		assert.Contains(t, stdout.String(), "--ping-url")
		assert.Contains(t, stdout.String(), "--ping-token")
		assert.Contains(t, stdout.String(), "--allow-insecure-http")
		assert.Contains(t, stdout.String(), "--capture-stderr")
		assert.Contains(t, stdout.String(), "--heartbeat-interval")
		assert.Contains(t, stdout.String(), "--success-message")
		assert.Contains(t, stdout.String(), "--max-retries")
		assert.Contains(t, stdout.String(), "--retry-initial-delay")
		assert.Contains(t, stdout.String(), "--retry-max-delay")
		assert.Contains(t, stdout.String(), "--report-timeout")
	})

	t.Run("manual start prints the reported UUID", func(t *testing.T) {
		t.Parallel()

		ids := make(chan string, 1)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/ping/backup/start", r.URL.Path)
			assert.Equal(t, "echoctl/test", r.UserAgent())
			ids <- r.URL.Query().Get("rid")
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()
		var stdout bytes.Buffer

		require.NoError(t, Run(t.Context(), []string{"start", "--ping-url", server.URL + "/ping/backup"}, "test", nil, &stdout, io.Discard))

		id := strings.TrimSpace(stdout.String())
		require.True(t, protocol.ValidRunID(id))
		assert.Equal(t, byte('7'), id[14])
		assert.Equal(t, id, <-ids)
	})

	t.Run("wrapper forwards child flags and describes child failure", func(t *testing.T) {
		t.Parallel()

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "echoctl/1.2.3", r.UserAgent())
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()
		var stdout bytes.Buffer

		err := Run(t.Context(), []string{
			"run", "--ping-url", server.URL + "/ping/backup", "--",
			"/bin/sh", "-c", `printf '%s\n' "$@"; exit 9`, "--", "--help", "--version", "ping", "--", "",
		}, "v1.2.3", nil, &stdout, io.Discard)

		var exit *execution.ExitError
		require.ErrorAs(t, err, &exit)
		assert.Equal(t, 9, exit.Code)
		assert.Equal(t, "--help\n--version\nping\n--\n\n", stdout.String())
	})
}

func TestEnvironment(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/ping/backup", r.URL.Path)
		assert.Equal(t, "Bearer "+strings.Repeat("b", 32), r.Header.Get("Authorization"))
		assert.Equal(t, "echoctl/test", r.UserAgent())
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	t.Setenv("ECHOCTL__PING_URL", server.URL+"/ping/backup")
	t.Setenv("ECHOCTL__PING_TOKEN", strings.Repeat("b", 32))

	require.NoError(t, Run(t.Context(), []string{"ping"}, "test", nil, io.Discard, io.Discard))
}

func TestManualReports(t *testing.T) {
	t.Parallel()

	t.Run("success reports zero for the supplied execution", func(t *testing.T) {
		t.Parallel()

		id := protocol.NewRunID()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.Equal(t, "Backup complete", string(body))
			assert.Equal(t, "/ping/backup/0", r.URL.Path)
			assert.Equal(t, "echoctl/test", r.UserAgent())
			assert.Equal(t, id, r.URL.Query().Get("rid"))
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		require.NoError(t, Run(t.Context(), []string{
			"success", "--ping-url", server.URL + "/ping/backup", "--run-id", id, "--message", "Backup complete",
		}, "test", nil, io.Discard, io.Discard))
	})

	t.Run("failure sends numeric result and plain text", func(t *testing.T) {
		t.Parallel()

		id := protocol.NewRunID()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.Equal(t, "/ping/backup/7", r.URL.Path)
			assert.Equal(t, "echoctl/test", r.UserAgent())
			assert.Equal(t, id, r.URL.Query().Get("rid"))
			assert.Equal(t, "disk full", string(body))
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		require.NoError(t, Run(t.Context(), []string{
			"fail", "--ping-url", server.URL + "/ping/backup", "--run-id", id,
			"--exit-code", "7", "--message", "disk full",
		}, "test", nil, io.Discard, io.Discard))
	})

	t.Run("standalone failure uses explicit failure endpoint", func(t *testing.T) {
		t.Parallel()

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			assert.Equal(t, "/ping/backup/fail", r.URL.Path)
			assert.Empty(t, r.URL.Query().Get("rid"))
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		require.NoError(t, Run(t.Context(), []string{
			"fail", "--ping-url", server.URL + "/ping/backup", "--run-id=",
		}, "test", nil, io.Discard, io.Discard))
	})

	t.Run("manual reporting failure is a CLI failure", func(t *testing.T) {
		t.Parallel()

		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "private details", http.StatusUnauthorized)
		}))
		defer server.Close()
		var stderr bytes.Buffer

		err := Run(t.Context(), []string{"ping", "--ping-url", server.URL + "/ping/backup"}, "test", nil, io.Discard, &stderr)

		require.ErrorContains(t, err, "HTTP 401")
		assert.Equal(t, 1, strings.Count(stderr.String(), "HTTP 401"))
		assert.NotContains(t, stderr.String(), "private details")
	})
}

func TestRunArgumentBoundary(t *testing.T) {
	t.Parallel()

	t.Run("rejects missing separator", func(t *testing.T) {
		t.Parallel()

		var output bytes.Buffer
		err := Run(t.Context(), []string{"run", "--ping-url", "http://localhost/ping/job", "/bin/echo"}, "test", nil, &output, io.Discard)
		require.ErrorContains(t, err, "command after --")
		assert.Empty(t, output.String())
	})

	t.Run("rejects positionals before separator", func(t *testing.T) {
		t.Parallel()

		err := Run(t.Context(), []string{"run", "--ping-url", "http://localhost/ping/job", "unexpected", "--", "/bin/true"}, "test", nil, io.Discard, io.Discard)
		require.ErrorContains(t, err, "no positional arguments before --")
	})

	t.Run("rejects empty literal tail", func(t *testing.T) {
		t.Parallel()

		err := Run(t.Context(), []string{"run", "--ping-url", "http://localhost/ping/job", "--"}, "test", nil, io.Discard, io.Discard)
		require.Error(t, err)
	})
}

func TestExecutionUpdates(t *testing.T) {
	t.Parallel()

	t.Run("heartbeat has no message and preserves correlation", func(t *testing.T) {
		t.Parallel()

		id := protocol.NewRunID()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.Empty(t, body)
			assert.Equal(t, "/ping/job/heartbeat", r.URL.Path)
			assert.Equal(t, "echoctl/test", r.UserAgent())
			assert.Equal(t, id, r.URL.Query().Get("rid"))
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		require.NoError(t, Run(t.Context(), []string{"heartbeat", "--ping-url", server.URL + "/ping/job", "--run-id", id}, "test", nil, io.Discard, io.Discard))
	})

	t.Run("progress sends bounded text with the supplied run ID", func(t *testing.T) {
		t.Parallel()

		id := protocol.NewRunID()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, err := io.ReadAll(r.Body)
			assert.NoError(t, err)
			assert.Equal(t, "Uploading archive", string(body))
			assert.Equal(t, "/ping/job/progress", r.URL.Path)
			assert.Equal(t, "echoctl/test", r.UserAgent())
			assert.Equal(t, id, r.URL.Query().Get("rid"))
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		require.NoError(t, Run(t.Context(), []string{"progress", "--ping-url", server.URL + "/ping/job", "--run-id", id, "--message", "Uploading archive"}, "test", nil, io.Discard, io.Discard))
	})

	t.Run("heartbeat requires a correlation ID", func(t *testing.T) {
		t.Parallel()

		err := Run(t.Context(), []string{"heartbeat", "--ping-url", "http://localhost/ping/job", "--run-id="}, "test", nil, io.Discard, io.Discard)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "run-id")
	})
}

func TestInheritedProgress(t *testing.T) {
	id := protocol.NewRunID()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, id, r.URL.Query().Get("rid"))
		assert.Equal(t, "/ping/job/progress", r.URL.Path)
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	t.Setenv("ECHOCTL__PING_URL", server.URL+"/ping/job")
	t.Setenv("ECHOCTL__RUN_ID", id)

	require.NoError(t, Run(t.Context(), []string{"progress", "--message", "ready"}, "test", nil, io.Discard, io.Discard))
}

func TestWriteError(t *testing.T) {
	t.Parallel()

	t.Run("ordinary child failure is silent", func(t *testing.T) {
		t.Parallel()
		var stderr bytes.Buffer
		writeError(&stderr, &execution.ExitError{Code: 17})
		assert.Empty(t, stderr.String())
	})

	t.Run("child startup failure is printed", func(t *testing.T) {
		t.Parallel()
		var stderr bytes.Buffer
		writeError(&stderr, &execution.ExitError{
			Code:  127,
			Cause: errors.New("not found"),
		})
		assert.Contains(t, stderr.String(), "start command: not found")
	})

	t.Run("missing command renders usage", func(t *testing.T) {
		t.Parallel()
		var stderr bytes.Buffer
		err := Run(t.Context(), nil, "test", nil, io.Discard, &stderr)
		require.Error(t, err)
		assert.Contains(t, stderr.String(), "Usage:")
		assert.Contains(t, stderr.String(), "Commands:")
	})
}

func TestUserAgent(t *testing.T) {
	t.Parallel()

	t.Run("normalizes a release tag", func(t *testing.T) {
		t.Parallel()
		assert.Equal(t, "echoctl/1.2.3", userAgent("v1.2.3"))
		assert.Equal(t, "echoctl/1.2.3", userAgent(" 1.2.3 "))
	})

	t.Run("uses development identity when version is missing", func(t *testing.T) {
		t.Parallel()
		assert.Equal(t, "echoctl/dev", userAgent("dev"))
		assert.Equal(t, "echoctl/dev", userAgent(""))
		assert.Equal(t, "echoctl/dev", userAgent(" v "))
	})
}

// failingOutput simulates an unavailable stdout destination.
type failingOutput struct{}

// Write fails without accepting any bytes.
func (failingOutput) Write([]byte) (int, error) {
	return 0, errors.New("output unavailable")
}

func TestOutputErrors(t *testing.T) {
	t.Parallel()

	t.Run("help output failure is not reported as success", func(t *testing.T) {
		t.Parallel()
		var stderr bytes.Buffer
		err := Run(t.Context(), []string{"--help"}, "test", nil, failingOutput{}, &stderr)
		require.ErrorContains(t, err, "output unavailable")
		assert.Equal(t, 1, strings.Count(stderr.String(), "output unavailable"))
	})

	t.Run("a missing executable is printed once and retains exit code 127", func(t *testing.T) {
		t.Parallel()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()
		var stderr bytes.Buffer
		err := Run(t.Context(), []string{"run", "--ping-url", server.URL + "/ping/job", "--", t.TempDir() + "/missing"}, "test", nil, io.Discard, &stderr)
		var exit *execution.ExitError
		require.ErrorAs(t, err, &exit)
		assert.Equal(t, 127, exit.Code)
		assert.Equal(t, 1, strings.Count(stderr.String(), "start command:"))
	})
}

func TestRetryReporting(t *testing.T) {
	t.Parallel()

	t.Run("manual ping retries overload", func(t *testing.T) {
		t.Parallel()
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			if calls.Add(1) == 1 {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			w.WriteHeader(http.StatusOK)
		}))
		defer server.Close()

		require.NoError(t, Run(t.Context(), []string{
			"ping", "--ping-url", server.URL + "/ping/job", "--max-retries", "1",
			"--retry-initial-delay", "1ms", "--report-timeout", "2s",
		}, "test", nil, io.Discard, io.Discard))
		assert.Equal(t, int32(2), calls.Load())
	})

	t.Run("wrapper returns child failure when retries are exhausted", func(t *testing.T) {
		t.Parallel()
		var calls atomic.Int32
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			calls.Add(1)
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer server.Close()
		var stdout, stderr bytes.Buffer

		err := Run(t.Context(), []string{
			"run", "--ping-url", server.URL + "/ping/job", "--max-retries", "1",
			"--retry-initial-delay", "1ms", "--", "/bin/sh", "-c", "printf done; exit 7",
		}, "test", nil, &stdout, &stderr)
		var exit *execution.ExitError
		require.ErrorAs(t, err, &exit)
		assert.Equal(t, 7, exit.Code)
		assert.Equal(t, "done", stdout.String())
		assert.Contains(t, stderr.String(), "start report failed")
		assert.Contains(t, stderr.String(), "completion report failed")
		assert.Equal(t, int32(4), calls.Load())
	})
}

func TestRetryEnvironment(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	t.Setenv("ECHOCTL__PING_URL", server.URL+"/ping/job")
	t.Setenv("ECHOCTL__MAX_RETRIES", "1")
	t.Setenv("ECHOCTL__RETRY_INITIAL_DELAY", "1ms")
	t.Setenv("ECHOCTL__RETRY_MAX_DELAY", "2ms")
	t.Setenv("ECHOCTL__REPORT_TIMEOUT", "2s")

	require.NoError(t, Run(t.Context(), []string{"ping"}, "test", nil, io.Discard, io.Discard))
	assert.Equal(t, int32(2), calls.Load())
}

func TestDeclarativeCommands(t *testing.T) {
	t.Parallel()

	const id = "550e8400-e29b-41d4-a716-446655440000"
	dir := t.TempDir()
	file := filepath.Join(dir, "resources.yaml")
	state := filepath.Join(dir, "state.json")
	require.NoError(t, os.WriteFile(file, []byte(`version: 1
resources:
  - key: infra
    kind: Group
    id: 550e8400-e29b-41d4-a716-446655440000
    spec: {name: Renamed}
`), 0o600))

	var writes atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/admin/groups":
			_, _ = io.WriteString(w, `[{"id":"`+id+`","name":"Infrastructure"}]`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/groups/"+id:
			_, _ = io.WriteString(w, `{"id":"`+id+`","name":"Infrastructure"}`)
		case r.Method == http.MethodPut && r.URL.Path == "/api/v1/admin/groups/"+id:
			writes.Add(1)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	var output bytes.Buffer
	require.NoError(t, Run(t.Context(), []string{"validate", "--file", file}, "test", nil, &output, io.Discard))
	assert.Contains(t, output.String(), "Valid manifest")

	connection := []string{"--file", file, "--state", state, "--api-url", server.URL, "--api-token", "echo_" + strings.Repeat("A", 43)}
	output.Reset()
	require.NoError(t, Run(t.Context(), append([]string{"plan"}, connection...), "test", nil, &output, io.Discard))
	assert.Contains(t, output.String(), "update")
	assert.Zero(t, writes.Load())

	require.NoError(t, Run(t.Context(), append([]string{"apply"}, connection...), "test", nil, io.Discard, io.Discard))
	assert.Equal(t, int32(1), writes.Load())
}
