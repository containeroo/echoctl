package appflags

import (
	"strings"
	"testing"
	"time"

	"github.com/containeroo/tinyflags"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/containeroo/echo/pkg/client"
	"github.com/containeroo/echo/pkg/protocol"
)

func TestRegisterReporting(t *testing.T) {
	t.Parallel()

	t.Run("unsecured HTTPS and default timeout", func(t *testing.T) {
		t.Parallel()
		cmd := tinyflags.NewCommand("ping", tinyflags.ContinueOnError)
		flags := RegisterReporting(cmd, "echoctl/test")
		require.NoError(t, cmd.Parse([]string{"--ping-url", "https://echo.example.com/ping/job"}))
		assert.True(t, flags.PingToken.IsZero())
		assert.Equal(t, client.DefaultRequestTimeout, *flags.RequestTimeout)
		assert.Equal(t, client.DefaultMaxRetries, *flags.MaxRetries)
		assert.Equal(t, client.DefaultRetryInitialDelay, *flags.RetryInitialDelay)
		assert.Equal(t, client.DefaultRetryMaxDelay, *flags.RetryMaxDelay)
		assert.Equal(t, client.DefaultReportTimeout, *flags.ReportTimeout)

		_, err := flags.Client()
		require.NoError(t, err)
	})

	t.Run("explicit remote HTTP and custom request timeout", func(t *testing.T) {
		t.Parallel()
		cmd := tinyflags.NewCommand("ping", tinyflags.ContinueOnError)
		flags := RegisterReporting(cmd, "echoctl/test")
		require.NoError(t, cmd.Parse([]string{
			"--ping-url", "http://echo.echo.svc/ping/job",
			"--allow-insecure-http", "--request-timeout", "2s",
		}))
		assert.True(t, *flags.AllowInsecureHTTP)
		assert.Equal(t, 2*time.Second, *flags.RequestTimeout)

		_, err := flags.Client()
		require.NoError(t, err)
	})

	t.Run("remote HTTP is rejected by default", func(t *testing.T) {
		t.Parallel()
		cmd := tinyflags.NewCommand("ping", tinyflags.ContinueOnError)
		RegisterReporting(cmd, "echoctl/test")
		require.ErrorContains(t, cmd.Parse([]string{"--ping-url", "http://echo.echo.svc/ping/job"}), "requires HTTPS")
	})

	t.Run("invalid credentials are not printed", func(t *testing.T) {
		t.Parallel()
		cmd := tinyflags.NewCommand("ping", tinyflags.ContinueOnError)
		RegisterReporting(cmd, "echoctl/test")

		err := cmd.Parse([]string{"--ping-url", "https://echo.example.com/ping/job", "--ping-token", "private-secret"})
		require.Error(t, err)
		assert.NotContains(t, err.Error(), "private-secret")
	})
}

func TestRegisterRunID(t *testing.T) {
	t.Parallel()

	t.Run("optional ID may be omitted", func(t *testing.T) {
		t.Parallel()
		cmd := tinyflags.NewCommand("start", tinyflags.ContinueOnError)
		id := RegisterRunID(cmd, false)
		require.NoError(t, cmd.Parse(nil))
		assert.Empty(t, *id)
	})

	t.Run("required ID rejects omission", func(t *testing.T) {
		t.Parallel()
		cmd := tinyflags.NewCommand("success", tinyflags.ContinueOnError)
		RegisterRunID(cmd, true)
		require.Error(t, cmd.Parse(nil))
	})

	t.Run("accepts explicit UUID", func(t *testing.T) {
		t.Parallel()
		cmd := tinyflags.NewCommand("heartbeat", tinyflags.ContinueOnError)
		id := RegisterRunID(cmd, true)
		value := protocol.NewRunID()
		require.NoError(t, cmd.Parse([]string{"--run-id", value}))
		assert.Equal(t, value, *id)
	})

	t.Run("rejects invalid optional UUID", func(t *testing.T) {
		t.Parallel()
		cmd := tinyflags.NewCommand("fail", tinyflags.ContinueOnError)
		RegisterRunID(cmd, false)
		require.Error(t, cmd.Parse([]string{"--run-id", strings.Repeat("x", 36)}))
	})
}

func TestRetryFlags(t *testing.T) {
	t.Parallel()

	t.Run("rejects reversed delay bounds", func(t *testing.T) {
		t.Parallel()
		cmd := tinyflags.NewCommand("ping", tinyflags.ContinueOnError)
		RegisterReporting(cmd, "echoctl/test")
		require.ErrorContains(t, cmd.Parse([]string{
			"--ping-url", "https://echo.example.com/ping/job", "--retry-initial-delay", "2s", "--retry-max-delay", "1s",
		}), "maximum must not be below initial delay")
	})
}

func TestConnectionSecrets(t *testing.T) {
	t.Parallel()

	t.Run("reporting flags", func(t *testing.T) {
		t.Parallel()

		cmd := tinyflags.NewCommand("ping", tinyflags.ContinueOnError)
		flags := RegisterReporting(cmd, "echoctl/test")
		url := "https://echo.example.org/ping/private-job"
		token := strings.Repeat("x", 32)
		require.NoError(t, cmd.Parse([]string{"--ping-url", url, "--ping-token", token}))

		assert.Equal(t, url, flags.PingURL.Reveal())
		assert.Equal(t, token, flags.PingToken.Reveal())
		assert.Equal(t, "[REDACTED]", cmd.Overrides()["ping-url"].Value)
		assert.Equal(t, "[REDACTED]", cmd.Overrides()["ping-token"].Value)
	})

	t.Run("management flags", func(t *testing.T) {
		t.Parallel()

		cmd := tinyflags.NewCommand("export", tinyflags.ContinueOnError)
		flags := RegisterManagement(cmd, "echoctl/test")
		url := "https://echo.example.org/team"
		token := "echo_" + strings.Repeat("A", 43)
		require.NoError(t, cmd.Parse([]string{"--api-url", url, "--api-token", token}))

		assert.Equal(t, url, flags.URL.Reveal())
		assert.Equal(t, token, flags.Token.Reveal())
		assert.Equal(t, "[REDACTED]", cmd.Overrides()["api-url"].Value)
		assert.Equal(t, "[REDACTED]", cmd.Overrides()["api-token"].Value)
	})
}
