package declarative

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckFields(t *testing.T) {
	t.Parallel()

	schema := fieldSchema{
		"name":     stringField,
		"enabled":  boolField,
		"ids":      listField,
		"settings": objectField,
		"port":     intField,
	}

	t.Run("accepts each supported field type", func(t *testing.T) {
		t.Parallel()

		spec := map[string]any{
			"name":     "Backup",
			"enabled":  true,
			"ids":      []any{"first", "second"},
			"settings": map[string]any{"url": "https://example.com"},
			"port":     587,
		}

		require.NoError(t, checkFields(spec, schema))
	})

	t.Run("rejects unknown fields without echoing input", func(t *testing.T) {
		t.Parallel()

		err := checkFields(map[string]any{"private-field": "private-value"}, schema)
		require.ErrorContains(t, err, "unknown spec field")
		assert.NotContains(t, err.Error(), "private-value")
		assert.NotContains(t, err.Error(), "private-field")
	})

	t.Run("rejects wrong scalar types", func(t *testing.T) {
		t.Parallel()

		require.ErrorContains(t, checkFields(map[string]any{"enabled": "true"}, schema), "invalid type for enabled")
		require.ErrorContains(t, checkFields(map[string]any{"port": 1.5}, schema), "invalid type for port")
		require.ErrorContains(t, checkFields(map[string]any{"name": nil}, schema), "invalid type for name")
	})

	t.Run("rejects mixed lists and incompatible nested values", func(t *testing.T) {
		t.Parallel()

		require.ErrorContains(t, checkFields(map[string]any{"ids": []any{"valid", 1}}, schema), "invalid type for ids")
		require.ErrorContains(t, checkFields(map[string]any{"settings": map[string]any{"bad": make(chan int)}}, schema), "JSON-compatible")
	})
}

func TestIdentifierValidation(t *testing.T) {
	t.Parallel()

	t.Run("local keys preserve lowercase ASCII rules", func(t *testing.T) {
		t.Parallel()

		assert.True(t, validKey("backup_01-west"))
		assert.True(t, validKey(strings.Repeat("a", 64)))
		assert.False(t, validKey(strings.Repeat("a", 65)))
		assert.False(t, validKey(""))
		assert.False(t, validKey("Backup"))
		assert.False(t, validKey("bäckup"))
		assert.False(t, validKey("backup/one"))
	})

	t.Run("ping aliases require alphanumeric boundaries", func(t *testing.T) {
		t.Parallel()

		assert.True(t, validAlias("a"))
		assert.True(t, validAlias("backup-01"))
		assert.False(t, validAlias("-backup"))
		assert.False(t, validAlias("backup-"))
		assert.False(t, validAlias("backup_01"))
		assert.False(t, validAlias("Backup"))
		assert.False(t, validAlias(""))
	})

	t.Run("labels accept uppercase ASCII and allowed separators", func(t *testing.T) {
		t.Parallel()

		assert.True(t, validLabelKey("Environment.name_01-west"))
		assert.False(t, validLabelKey("Environment/name"))
		assert.False(t, validLabelKey("é"))
		assert.False(t, validLabelKey(""))
	})
}
