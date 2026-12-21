//go:build e2e

package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// checkHookglass waits for history and proves that unsigned deliveries are rejected.
func checkHookglass(t *testing.T) {
	t.Helper()
	base := os.Getenv("E2E_HOOKGLASS_URL")
	require.NotEmpty(t, base)
	client := http.Client{Timeout: 2 * time.Second}

	require.EventuallyWithT(t, func(c *assert.CollectT) {
		resp, err := client.Get(base + "/requests")
		require.NoError(c, err)
		defer resp.Body.Close() // nolint:errcheck
		require.Equal(c, http.StatusOK, resp.StatusCode)
	}, 30*time.Second, 250*time.Millisecond, "Hookglass history unavailable")

	resp, err := client.Post(base+"/hmac", "application/json", nil)
	require.NoError(t, err)
	defer resp.Body.Close() // nolint:errcheck
	require.Equal(t, http.StatusUnauthorized, resp.StatusCode)
}

// awaitNotifications checks accepted signed deliveries in arrival order for one signal.
func (w workflow) awaitNotifications(t *testing.T, want ...string) {
	t.Helper()
	client := http.Client{Timeout: 2 * time.Second}
	endpoint := os.Getenv("E2E_HOOKGLASS_URL") + "/requests"

	require.EventuallyWithT(t, func(c *assert.CollectT) {
		resp, err := client.Get(endpoint)
		require.NoError(c, err)
		defer resp.Body.Close() // nolint:errcheck
		require.Equal(c, http.StatusOK, resp.StatusCode)

		var requests []struct{ Method, Path, Body string }
		require.NoError(c, json.NewDecoder(resp.Body).Decode(&requests))

		var got []string
		for _, r := range requests {
			if r.Method != http.MethodPost || r.Path != "/hmac" {
				continue
			}

			// Hookglass stores the original JSON payload as a string.
			var event struct{ ID, Status string }
			require.NoError(c, json.Unmarshal([]byte(r.Body), &event))
			if event.ID == w.id {
				got = append(got, event.Status)
			}
		}
		assert.Equal(c, want, got)
	}, 30*time.Second, 250*time.Millisecond, "signed deliveries for signal %s", w.id)
}
