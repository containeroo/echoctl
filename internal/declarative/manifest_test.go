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
		manifest, err := decodeManifest(strings.NewReader(`version: 1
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

		_, err := decodeManifest(strings.NewReader("version: 1\nresources: []\nunknown: true\n"))
		require.Error(t, err)
	})

	t.Run("rejects multiple documents", func(t *testing.T) {
		t.Parallel()

		_, err := decodeManifest(strings.NewReader("version: 1\nresources: []\n---\nversion: 1\nresources: []\n"))
		require.Error(t, err)
	})

	t.Run("rejects invalid duration", func(t *testing.T) {
		t.Parallel()
		_, err := decodeManifest(strings.NewReader(`version: 1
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
		_, err := decodeManifest(strings.NewReader(`version: 1
resources:
  - key: backup
    kind: Signal
    group: 550e8400-e29b-41d4-a716-446655440000
    spec: {title: Backup, every: 1h, receiver_ids: ['@missing']}
`))
		require.ErrorContains(t, err, "receiver reference")
	})
}
