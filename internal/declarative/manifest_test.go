package declarative

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDecodeManifest(t *testing.T) {
	t.Run("YAML references and credential environment", func(t *testing.T) {
		t.Setenv("BACKUP_TOKEN", strings.Repeat("a", 32))
		manifest, err := decodeManifest([]byte(`version: 1
resources:
  - key: infra
    kind: Group
    spec: {name: Infrastructure}
  - key: backup
    kind: Signal
    group: '@infra'
    spec: {title: Backup, every: 24h, secure: true}
    value_from_env: {ping_token: BACKUP_TOKEN}
`))
		require.NoError(t, err)
		assert.Len(t, manifest.Resources, 2)
		assert.Equal(t, strings.Repeat("a", 32), manifest.Resources[1].Spec["ping_token"])
	})

	t.Run("rejects unknown envelope fields", func(t *testing.T) {
		t.Parallel()

		_, err := decodeManifest([]byte("version: 1\nresources: []\nunknown: true\n"))
		require.Error(t, err)
	})

	t.Run("rejects multiple documents", func(t *testing.T) {
		t.Parallel()

		_, err := decodeManifest([]byte("version: 1\nresources: []\n---\nversion: 1\nresources: []\n"))
		require.Error(t, err)
	})

	t.Run("rejects duplicate keys", func(t *testing.T) {
		t.Parallel()

		_, err := decodeManifest([]byte("version: 1\nversion: 1\nresources: []\n"))
		require.Error(t, err)
	})

	t.Run("rejects duplicate nested keys", func(t *testing.T) {
		t.Parallel()

		_, err := decodeManifest([]byte(`version: 1
resources:
  - key: infra
    kind: Group
    spec: {name: Infrastructure, name: Other}
`))
		require.Error(t, err)
	})

	t.Run("accepts JSON manifests", func(t *testing.T) {
		t.Parallel()

		manifest, err := decodeManifest([]byte(`{"version":1,"resources":[{"key":"infra","kind":"Group","spec":{"name":"Infrastructure"}}]}`))
		require.NoError(t, err)
		require.Len(t, manifest.Resources, 1)
		assert.Equal(t, "Infrastructure", manifest.Resources[0].Spec["name"])
	})

	t.Run("rejects invalid duration", func(t *testing.T) {
		t.Parallel()
		_, err := decodeManifest([]byte(`version: 1
resources:
  - key: backup
    kind: Signal
    group: 550e8400-e29b-41d4-a716-446655440000
    spec: {title: Backup, every: -1s}
`))
		require.ErrorContains(t, err, "positive Go duration")
	})

	t.Run("rejects unknown receiver reference", func(t *testing.T) {
		t.Parallel()
		_, err := decodeManifest([]byte(`version: 1
resources:
  - key: backup
    kind: Signal
    group: 550e8400-e29b-41d4-a716-446655440000
    spec: {title: Backup, every: 1h, receiver_ids: ['@missing']}
`))
		require.ErrorContains(t, err, "receiver reference")
	})
}

func TestManifestDiagnostics(t *testing.T) {
	t.Parallel()

	t.Run("suggests a quoted reference for a bare group key", func(t *testing.T) {
		t.Parallel()
		_, err := decodeManifest([]byte(`version: 1
resources:
  - key: infrastructure
    kind: Group
    spec: {name: Infrastructure}
  - key: backup
    kind: Signal
    group: "infrastructure"
    spec: {title: Daily backup, every: 24h}
`))
		require.EqualError(t, err, `resource backup: invalid group "infrastructure": expected a group UUID or a manifest reference such as "@infrastructure"`)
	})

	t.Run("signals cannot use global scope", func(t *testing.T) {
		t.Parallel()
		err := Resource{Kind: Signal, Group: "global"}.validateScope()
		require.ErrorContains(t, err, `invalid group "global": signals require a group UUID`)
	})

	t.Run("missing receiver scope includes global", func(t *testing.T) {
		t.Parallel()
		err := Resource{Kind: Receiver}.validateScope()
		require.ErrorContains(t, err, "missing group")
		require.ErrorContains(t, err, `"global"`)
	})

	t.Run("malformed references do not suggest another prefix", func(t *testing.T) {
		t.Parallel()
		err := Resource{Kind: Signal, Group: "@bad key"}.validateScope()
		require.ErrorContains(t, err, `invalid group "@bad key"`)
		assert.NotContains(t, err.Error(), "@@")
	})

	t.Run("missing spec", func(t *testing.T) {
		t.Parallel()
		require.EqualError(t, Resource{Kind: Group}.validate(), "missing spec")
	})

	t.Run("unsupported kind", func(t *testing.T) {
		t.Parallel()
		require.EqualError(t, Resource{Kind: "Job"}.validate(), `unsupported resource kind "Job"`)
	})
}
