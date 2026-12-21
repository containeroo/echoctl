package declarative

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/containeroo/echoctl/internal/management"
)

const (
	// testGroup is the fixture's immutable group ID.
	testGroup = "550e8400-e29b-41d4-a716-446655440000"
	// testReceiver is the fixture's immutable receiver ID.
	testReceiver = "550e8400-e29b-41d4-a716-446655440001"
	// testSignal is the fixture's immutable signal ID.
	testSignal = "550e8400-e29b-41d4-a716-446655440002"
)

// fixture implements the resource API operations used by the reconciler.
type fixture struct {
	// mu protects observed mutations and remote records.
	mu sync.Mutex
	// rows stores metadata by its concrete detail route.
	rows map[string]map[string]any
	// writes records mutation methods and paths.
	writes []string
	// failCreate simulates an ambiguous creation result.
	failCreate bool
	// loseDeleteResponse simulates a deletion committed before its response is lost.
	loseDeleteResponse bool
}

func (f *fixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if r.Header.Get("Authorization") != "Bearer echo_"+strings.Repeat("A", 43) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	path := strings.TrimPrefix(r.URL.Path, "/prefix/api/v1")
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodGet {
		f.read(w, path)
		return
	}
	f.writes = append(f.writes, r.Method+" "+path)
	if r.Method == http.MethodDelete {
		delete(f.rows, strings.Replace(path, "/admin/groups/", "/groups/", 1))
		if f.loseDeleteResponse {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var input map[string]any
	if json.NewDecoder(r.Body).Decode(&input) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if r.Method == http.MethodPut {
		f.update(w, path, input)
		return
	}
	if r.Method == http.MethodPost {
		f.create(w, path, input)
		return
	}
	w.WriteHeader(http.StatusMethodNotAllowed)
}

func TestInterruptedPruneRecovery(t *testing.T) {
	t.Parallel()
	t.Run("confirms a completed deletion without replaying it", func(t *testing.T) {
		f := &fixture{loseDeleteResponse: true, rows: map[string]map[string]any{
			"/groups/" + testGroup: {"id": testGroup, "name": "Infrastructure"},
		}}
		api := newFixture(t, f)
		filename := filepath.Join(t.TempDir(), "state.json")
		stored := state{Version: 1, Base: api.Base(), Entries: map[string]entry{"infra": {Kind: Group, ID: testGroup}}}
		require.NoError(t, saveState(filename, stored))
		manifest := Manifest{Version: 1, Prune: []string{"infra"}}

		require.ErrorContains(t, Apply(t.Context(), api, manifest, filename, true, io.Discard), "outcome unresolved")

		pending, err := readState(filename, api.Base())
		require.NoError(t, err)
		require.True(t, pending.Entries["infra"].Deleting)
		require.NoError(t, Apply(t.Context(), api, manifest, filename, true, io.Discard))

		recovered, err := readState(filename, api.Base())
		require.NoError(t, err)
		assert.NotContains(t, recovered.Entries, "infra")
		assert.Equal(t, testGroup, recovered.Pruned["infra"].ID)
		assert.Len(t, f.mutations(), 1)
	})
	t.Run("does not delete a possibly reused secret name", func(t *testing.T) {
		f := &fixture{rows: map[string]map[string]any{
			"/groups/" + testGroup:                         {"id": testGroup},
			"/groups/" + testGroup + "/secrets/credential": {"name": "credential"},
		}}
		api := newFixture(t, f)
		filename := filepath.Join(t.TempDir(), "state.json")
		stored := state{Version: 1, Base: api.Base(), Entries: map[string]entry{"secret": {Kind: Secret, Group: testGroup, ID: "credential", Deleting: true}}}
		require.NoError(t, saveState(filename, stored))

		err := Apply(t.Context(), api, Manifest{Version: 1, Prune: []string{"secret"}}, filename, true, io.Discard)
		require.ErrorIs(t, err, errPendingSecretDeletion)
		assert.Empty(t, f.mutations())
	})
	t.Run("retries a still-present UUID resource before its group", func(t *testing.T) {
		f := &fixture{rows: map[string]map[string]any{
			"/groups/" + testGroup:                            {"id": testGroup},
			"/groups/" + testGroup + "/signals/" + testSignal: {"id": testSignal, "group_id": testGroup},
		}}
		api := newFixture(t, f)
		filename := filepath.Join(t.TempDir(), "state.json")
		stored := state{Version: 1, Base: api.Base(), Entries: map[string]entry{
			"group":  {Kind: Group, ID: testGroup},
			"signal": {Kind: Signal, Group: testGroup, ID: testSignal, Deleting: true},
		}}
		require.NoError(t, saveState(filename, stored))
		require.NoError(t, Apply(t.Context(), api, Manifest{Version: 1, Prune: []string{"group", "signal"}}, filename, true, io.Discard))
		assert.Equal(t, []string{
			"DELETE /groups/" + testGroup + "/signals/" + testSignal,
			"DELETE /admin/groups/" + testGroup,
		}, f.mutations())
	})
}

func (f *fixture) read(w http.ResponseWriter, path string) {
	if row, ok := f.rows[path]; ok {
		_ = json.NewEncoder(w).Encode(row)
		return
	}
	collection := strings.Replace(path, "/admin/groups", "/groups", 1)
	if collection == "/groups" || strings.HasSuffix(collection, "/signals") || strings.HasSuffix(collection, "/receivers") || strings.HasSuffix(collection, "/secrets") {
		rows := make([]map[string]any, 0)
		for route, row := range f.rows {
			if strings.HasPrefix(route, collection+"/") && !strings.Contains(strings.TrimPrefix(route, collection+"/"), "/") {
				rows = append(rows, row)
			}
		}
		_ = json.NewEncoder(w).Encode(rows)
		return
	}
	w.WriteHeader(http.StatusNotFound)
}

func (f *fixture) create(w http.ResponseWriter, path string, input map[string]any) {
	if f.failCreate {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	id := ""
	switch {
	case path == "/admin/groups":
		id = testGroup
		path = "/groups"
	case strings.HasSuffix(path, "/receivers"):
		id = testReceiver
	case strings.HasSuffix(path, "/signals"):
		id = testSignal
	case strings.HasSuffix(path, "/secrets"):
		id, _ = input["name"].(string)
	}
	if id == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	row := input
	row["id"] = id
	if path != "/groups" {
		row["group_id"] = testGroup
	}
	f.rows[path+"/"+id] = row
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(row)
}

func (f *fixture) update(w http.ResponseWriter, path string, input map[string]any) {
	path = strings.Replace(path, "/admin/groups/", "/groups/", 1)
	row, ok := f.rows[path]
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	maps.Copy(row, input)
	w.WriteHeader(http.StatusNoContent)
}

func (f *fixture) mutations() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.writes...)
}

func newFixture(t *testing.T, f *fixture) *management.Client {
	t.Helper()
	if f.rows == nil {
		f.rows = make(map[string]map[string]any)
	}
	server := httptest.NewServer(f)
	t.Cleanup(server.Close)

	api, err := management.New(server.URL+"/prefix", "echo_"+strings.Repeat("A", 43), "echoctl/test", time.Second, false)
	require.NoError(t, err)
	return api
}

func desiredManifest() Manifest {
	return Manifest{
		Version: 1,
		Resources: []Resource{
			{Key: "backup", Kind: Signal, Group: "infra", Spec: map[string]any{"title": "Backup", "every": "24h", "receiver_ids": []string{"notify"}}},
			{Key: "notify", Kind: Receiver, Group: "infra", Spec: map[string]any{"name": "Notify", "kind": "webhook", "settings": map[string]any{"url": "${credential}"}}},
			{Key: "credential", Kind: Secret, Group: "infra", Spec: map[string]any{"name": "credential", "source": "encrypted", "value": "private-value"}},
			{Key: "infra", Kind: Group, Spec: map[string]any{"name": "Infrastructure"}},
		},
	}
}

func TestReconcile(t *testing.T) {
	t.Parallel()

	t.Run("plans without writes then applies dependencies and reuses state", func(t *testing.T) {
		t.Parallel()

		f := &fixture{}
		api := newFixture(t, f)
		filename := filepath.Join(t.TempDir(), "state.json")
		manifest := desiredManifest()
		require.NoError(t, manifest.validate())
		var output bytes.Buffer

		require.NoError(t, Plan(context.Background(), api, manifest, filename, &output))
		assert.Empty(t, f.mutations())
		assert.NotContains(t, output.String(), "private-value")
		_, err := os.Stat(filename)
		require.True(t, os.IsNotExist(err))

		require.NoError(t, Apply(context.Background(), api, manifest, filename, false, io.Discard))
		assert.Equal(t, []string{
			"POST /admin/groups", "POST /groups/" + testGroup + "/secrets", "POST /groups/" + testGroup + "/receivers", "POST /groups/" + testGroup + "/signals",
		}, f.mutations())

		stored, err := readState(filename, api.Base())
		require.NoError(t, err)
		assert.Equal(t, testSignal, stored.Entries["backup"].ID)

		data, err := os.ReadFile(filename)
		require.NoError(t, err)
		assert.NotContains(t, string(data), "private-value")

		info, err := os.Stat(filename)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())

		require.NoError(t, Apply(context.Background(), api, manifest, filename, false, io.Discard))
		assert.Equal(t, []string{"PUT /groups/" + testGroup + "/secrets/credential", "PUT /groups/" + testGroup + "/receivers/" + testReceiver}, f.mutations()[4:])

		manifest.Resources = nil
		manifest.Prune = []string{"infra", "credential", "notify", "backup"}
		require.ErrorContains(t, Apply(context.Background(), api, manifest, filename, false, io.Discard), "--prune")
		assert.Len(t, f.mutations(), 6)
		require.NoError(t, Apply(context.Background(), api, manifest, filename, true, io.Discard))
		assert.Equal(t, []string{
			"DELETE /groups/" + testGroup + "/signals/" + testSignal,
			"DELETE /groups/" + testGroup + "/receivers/" + testReceiver,
			"DELETE /groups/" + testGroup + "/secrets/credential",
			"DELETE /admin/groups/" + testGroup,
		}, f.mutations()[6:])
		require.NoError(t, Apply(context.Background(), api, manifest, filename, true, io.Discard))
		assert.Len(t, f.mutations(), 10)
	})

	t.Run("unresolved POST blocks replay", func(t *testing.T) {
		t.Parallel()

		f := &fixture{failCreate: true}
		api := newFixture(t, f)
		filename := filepath.Join(t.TempDir(), "state.json")
		manifest := Manifest{Version: 1, Resources: []Resource{{Key: "infra", Kind: Group, Spec: map[string]any{"name": "Infrastructure"}}}}

		require.ErrorContains(t, Apply(context.Background(), api, manifest, filename, false, io.Discard), "outcome unresolved")
		require.ErrorContains(t, Apply(context.Background(), api, manifest, filename, false, io.Discard), "unresolved creation")
		assert.Len(t, f.mutations(), 1)
	})

	t.Run("refuses to mutate managed resources", func(t *testing.T) {
		t.Parallel()

		f := &fixture{rows: map[string]map[string]any{"/groups/" + testGroup: {"id": testGroup, "name": "Infrastructure", "managed": true}}}
		api := newFixture(t, f)
		manifest := Manifest{Version: 1, Resources: []Resource{{Key: "infra", Kind: Group, ID: testGroup, Spec: map[string]any{"name": "Different"}}}}
		filename := filepath.Join(t.TempDir(), "state.json")

		require.ErrorContains(t, Apply(context.Background(), api, manifest, filename, false, io.Discard), "managed")
		assert.Empty(t, f.mutations())
	})

	t.Run("rejects pruning an untracked key", func(t *testing.T) {
		t.Parallel()

		f := &fixture{}
		api := newFixture(t, f)
		filename := filepath.Join(t.TempDir(), "state.json")
		manifest := Manifest{Version: 1, Prune: []string{"unknown"}}

		require.ErrorIs(t, Apply(context.Background(), api, manifest, filename, true, io.Discard), errNotOwned)
		assert.Empty(t, f.mutations())
	})

	t.Run("refuses group pruning with unselected remote resources", func(t *testing.T) {
		t.Parallel()

		f := &fixture{rows: map[string]map[string]any{
			"/groups/" + testGroup:                            {"id": testGroup, "name": "Infrastructure"},
			"/groups/" + testGroup + "/signals/" + testSignal: {"id": testSignal, "group_id": testGroup, "title": "External"},
		}}
		api := newFixture(t, f)
		filename := filepath.Join(t.TempDir(), "state.json")
		stored := state{Version: 1, Base: api.Base(), Entries: map[string]entry{"infra": {Kind: Group, ID: testGroup}}}
		require.NoError(t, saveState(filename, stored))
		manifest := Manifest{Version: 1, Prune: []string{"infra"}}

		require.ErrorContains(t, Apply(context.Background(), api, manifest, filename, true, io.Discard), "not explicitly selected")
		assert.Empty(t, f.mutations())
	})
}

func TestExport(t *testing.T) {
	t.Parallel()

	f := &fixture{rows: map[string]map[string]any{
		"/groups/" + testGroup:                                {"id": testGroup, "name": "Infrastructure"},
		"/groups/" + testGroup + "/receivers/" + testReceiver: {"id": testReceiver, "group_id": testGroup, "name": "Notify", "settings": map[string]any{"url": "private-webhook"}},
		"/groups/" + testGroup + "/secrets/credential":        {"name": "credential", "source": "encrypted", "value": "private-value"},
	}}
	api := newFixture(t, f)
	var output bytes.Buffer

	require.NoError(t, Export(context.Background(), api, testGroup, false, &output))
	assert.Contains(t, output.String(), `"kind": "Inventory"`)
	assert.Contains(t, output.String(), testReceiver)
	assert.Contains(t, output.String(), "credential")
	assert.NotContains(t, output.String(), "private-webhook")
	assert.NotContains(t, output.String(), "private-value")
	assert.Empty(t, f.mutations())
}

func TestReceiverResolution(t *testing.T) {
	t.Parallel()
	known := map[string]entry{"alerts": {Kind: Receiver, ID: testReceiver}}
	const existing = "018f1234-5678-4000-8000-000000000001"
	op := operation{target: entry{Kind: Signal}, resource: Resource{Spec: map[string]any{
		"receiver_ids":          []string{"alerts", existing},
		"disabled_receiver_ids": []string{"alerts"},
	}}}

	r := reconciler{known: known}
	payload, err := r.payload(op)
	require.NoError(t, err)
	assert.Equal(t, []string{testReceiver, existing}, payload["receiver_ids"])
	assert.Equal(t, []string{testReceiver}, payload["disabled_receiver_ids"])

	p := planner{known: known}
	assert.True(t, p.sameReceivers([]string{"alerts", existing}, []string{existing, testReceiver}))
	assert.False(t, p.sameReceivers([]string{"pending"}, []string{testReceiver}))
}
