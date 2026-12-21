//go:build e2e

package e2e

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// workflow binds isolated CLI state to one provisioned signal.
type workflow struct {
	fixture
	// manifest is the desired resource set for this scenario.
	manifest string
	// id correlates the API signal with received webhooks.
	id string
	// endpoint addresses the signal directly in Echo.
	endpoint string
}

// inventoryGroup contains the exported identities needed by the workflows.
type inventoryGroup struct {
	Group     struct{ ID, Name string }
	Signals   []struct{ ID, Title string }
	Receivers []struct{ ID, Name string }
	Secrets   []struct{ Name string }
}

// inventory reads the requested group without relying on collection ordering.
func (f fixture) inventory(t *testing.T, name string) inventoryGroup {
	t.Helper()
	var result struct{ Groups []inventoryGroup }
	require.NoError(t, json.Unmarshal([]byte(f.run(t, 0, "export")), &result))
	for _, g := range result.Groups {
		if g.Group.Name == name {
			return g
		}
	}
	t.Fatalf("group %q missing from export", name)
	return inventoryGroup{}
}

// provision applies a fresh manifest and checks the exported resource identities.
func provision(t *testing.T, f fixture, name string) workflow {
	t.Helper()
	f.dir = t.TempDir()
	alias := "workflow-" + name
	f.ping = f.base + "/ping/" + alias

	source, err := os.ReadFile("workflow.yaml")
	require.NoError(t, err)
	manifest := filepath.Join(f.dir, "desired.yaml")
	require.NoError(t, os.WriteFile(manifest, []byte(strings.ReplaceAll(string(source), "workflow-NAME", alias)), 0600))
	f.run(t, 0, "apply", "--file", manifest)

	g := f.inventory(t, alias)
	require.Len(t, g.Signals, 1)
	require.Len(t, g.Receivers, 1)
	require.Len(t, g.Secrets, 1)
	require.Equal(t, "webhook-key", g.Secrets[0].Name)
	require.Equal(t, "Alerts", g.Receivers[0].Name)
	require.Equal(t, "Scheduled job", g.Signals[0].Title)
	id := g.Signals[0].ID
	endpoint := f.base + "/api/v1/groups/" + g.Group.ID + "/signals/" + id
	f.history = endpoint + "/history"
	return workflow{fixture: f, manifest: manifest, id: id, endpoint: endpoint}
}

// signalRequest checks Echo directly, independent of the local state file.
func (w workflow) signalRequest(t *testing.T, method, body string, status int) []byte {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, w.endpoint, strings.NewReader(body))
	require.NoError(t, err)
	req.Header.Set("Authorization", "Bearer "+w.token)
	req.Header.Set("Content-Type", "application/json")

	client := http.Client{Timeout: 5 * time.Second}
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close() // nolint:errcheck
	require.Equal(t, status, resp.StatusCode)
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return data
}

// assertSignal checks the stored identity, configuration and optional health state.
func (w workflow) assertSignal(t *testing.T, title, status string) {
	t.Helper()
	var signal struct{ ID, Title, Status string }
	data := w.signalRequest(t, http.MethodGet, "", http.StatusOK)
	require.NoError(t, json.Unmarshal(data, &signal))
	require.Equal(t, w.id, signal.ID)
	require.Equal(t, title, signal.Title)
	if status != "" {
		require.Equal(t, status, signal.Status)
	}
}
