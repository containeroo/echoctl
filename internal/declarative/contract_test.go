package declarative

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/containeroo/echo/pkg/protocol"
	"github.com/containeroo/echoctl/internal/management"
	"github.com/stretchr/testify/require"
)

// TestEchoAPIContract exercises reconciliation against an explicitly configured disposable Echo instance.
func TestEchoAPIContract(t *testing.T) {
	base, token := os.Getenv("ECHOCTL_TEST_API_URL"), os.Getenv("ECHOCTL_TEST_API_TOKEN")
	if base == "" || token == "" {
		t.Skip("set ECHOCTL_TEST_API_URL and ECHOCTL_TEST_API_TOKEN for a disposable Echo instance")
	}

	api, err := management.New(base, token, "echoctl-contract-test", 10*time.Second, false)
	require.NoError(t, err)
	filename := filepath.Join(t.TempDir(), "state.json")
	manifest := Manifest{Version: 1, Resources: []Resource{
		{Key: "group", Kind: Group, Spec: map[string]any{"name": "echoctl contract " + protocol.NewRunID()}},
		{Key: "receiver", Kind: Receiver, Group: "@group", Spec: map[string]any{"name": "Contract receiver", "kind": "webhook", "settings": map[string]any{"url": "https://example.com/hook"}}},
		{Key: "signal", Kind: Signal, Group: "@group", Spec: map[string]any{"title": "Contract signal", "every": "24h", "receiver_ids": []string{"@receiver"}}},
	}}
	require.NoError(t, manifest.validate())
	require.NoError(t, Apply(t.Context(), api, manifest, filename, false, io.Discard))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		cleanup := Manifest{Version: 1, Prune: []string{"signal", "receiver", "group"}}

		if err := Apply(ctx, api, cleanup, filename, true, io.Discard); err != nil {
			t.Errorf("clean up contract resources: %v", err)
		}
	})

	var plan bytes.Buffer
	require.NoError(t, Plan(t.Context(), api, manifest, filename, &plan))
	require.Contains(t, plan.String(), "unchanged Signal   signal")
	manifest.Resources[2].Spec["title"] = "Updated contract signal"
	plan.Reset()
	require.NoError(t, Plan(t.Context(), api, manifest, filename, &plan))
	require.Contains(t, plan.String(), "update    Signal   signal")
	require.NoError(t, Apply(t.Context(), api, manifest, filename, false, io.Discard))
	plan.Reset()
	require.NoError(t, Plan(t.Context(), api, manifest, filename, &plan))
	require.Contains(t, plan.String(), "unchanged Signal   signal")
}
