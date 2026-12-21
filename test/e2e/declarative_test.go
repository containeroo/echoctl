//go:build e2e

package e2e

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"
)

// testDeclarative reconciles API drift and limits pruning to an explicit state key.
func testDeclarative(t *testing.T, f fixture) {
	w := provision(t, f, "drift")
	before := w.inventory(t, "workflow-drift")
	unrelated := f.inventory(t, "Infrastructure")

	// Replace the signal outside echoctl while preserving its receiver.
	replacement, err := json.Marshal(map[string]any{
		"title":             "External edit",
		"ping_alias":        "workflow-drift",
		"every":             "24h",
		"grace_period":      "1m",
		"max_runtime":       "10m",
		"heartbeat_timeout": "8s",
		"receiver_ids":      []string{before.Receivers[0].ID},
	})
	require.NoError(t, err)
	w.signalRequest(t, http.MethodPut, string(replacement), http.StatusOK)
	w.assertSignal(t, "External edit", "")

	plan := w.run(t, 2, "plan", "--detailed-exitcode", "--file", w.manifest)
	require.Contains(t, plan, "title:")
	require.Contains(t, plan, "External edit")
	require.Contains(t, plan, "Scheduled job")

	w.run(t, 0, "apply", "--file", w.manifest)
	w.assertSignal(t, "Scheduled job", "")

	// An omitted resource survives until pruning is explicitly authorized.
	prune := filepath.Join(w.dir, "prune.yaml")
	require.NoError(t, os.WriteFile(prune, []byte("version: 1\nprune: [job]\n"), 0600))
	w.run(t, 1, "apply", "--file", prune)
	w.assertSignal(t, "Scheduled job", "")
	w.run(t, 0, "apply", "--file", prune, "--prune")
	w.signalRequest(t, http.MethodGet, "", http.StatusNotFound)

	after := w.inventory(t, "workflow-drift")
	require.Empty(t, after.Signals)
	require.Equal(t, before.Group, after.Group)
	require.Equal(t, before.Secrets, after.Secrets)
	require.Equal(t, before.Receivers, after.Receivers)
	require.Equal(t, unrelated, f.inventory(t, "Infrastructure"))
}
