package declarative

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStateGuards(t *testing.T) {
	t.Parallel()

	t.Run("state cannot be reused on another deployment", func(t *testing.T) {
		t.Parallel()

		filename := filepath.Join(t.TempDir(), "state.json")
		stored := state{
			Version: 1,
			Base:    "https://echo.example.org",
			Entries: map[string]entry{"infra": {Kind: Group, ID: testGroup}},
		}
		require.NoError(t, saveState(filename, stored))

		_, err := readState(filename, "https://another.example.org")
		require.ErrorContains(t, err, "deployment URL does not match")
	})

	t.Run("explicit existing resource is not owned for pruning", func(t *testing.T) {
		t.Parallel()

		f := &fixture{rows: map[string]map[string]any{
			"/groups/" + testGroup: {"id": testGroup, "name": "Infrastructure"},
		}}
		api := newFixture(t, f)
		filename := filepath.Join(t.TempDir(), "state.json")
		manifest := Manifest{
			Version: 1,
			Resources: []Resource{{
				Key:  "infra",
				Kind: Group,
				ID:   testGroup,
				Spec: map[string]any{"name": "Renamed"},
			}},
		}

		require.NoError(t, Apply(context.Background(), api, manifest, filename, false, io.Discard))
		assert.Equal(t, []string{"PUT /admin/groups/" + testGroup}, f.mutations())

		manifest.Resources = nil
		manifest.Prune = []string{"infra"}
		require.ErrorContains(t, Apply(context.Background(), api, manifest, filename, true, io.Discard), "not owned")
		assert.Len(t, f.mutations(), 1)
	})

	t.Run("an active apply lock prevents another apply", func(t *testing.T) {
		t.Parallel()

		f := &fixture{}
		api := newFixture(t, f)
		filename := filepath.Join(t.TempDir(), "state.json")

		unlock, err := lockState(filename)
		require.NoError(t, err)
		defer unlock()

		require.ErrorContains(t, Apply(context.Background(), api, desiredManifest(), filename, false, io.Discard), "lock state")
		assert.Empty(t, f.mutations())
	})
}

func TestStateSizeLimitPreservesPreviousFile(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "state.json")
	stored := state{Version: 1, Base: "http://localhost", Entries: map[string]entry{}}
	require.NoError(t, saveState(filename, stored))

	before, err := os.ReadFile(filename)
	require.NoError(t, err)
	stored.Base = strings.Repeat("a", maxManifestBytes)
	require.ErrorContains(t, saveState(filename, stored), "state exceeds size limit")

	after, err := os.ReadFile(filename)
	require.NoError(t, err)
	assert.Equal(t, before, after)
}
