package declarative

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFieldChanges(t *testing.T) {
	t.Parallel()

	t.Run("omits unchanged signal configuration", func(t *testing.T) {
		t.Parallel()

		p := planner{}
		resource := Resource{
			Kind: Signal,
			Spec: map[string]any{
				"title":    "Backup",
				"every":    "60m",
				"timezone": "Europe/Zurich",
			},
		}
		remote := metadata{signalFields: signalFields{
			Title:    "Backup",
			Every:    "1h",
			Timezone: "UTC",
		}}

		assert.Empty(t, p.fieldChanges(resource, remote))
	})

	t.Run("normalizes durations and redacts credentials", func(t *testing.T) {
		t.Parallel()

		p := planner{}
		resource := Resource{
			Kind: Signal,
			Spec: map[string]any{
				"every":        "60m",
				"grace_period": "5m",
				"ping_token":   "private-token",
				"description":  "private-description",
			},
		}
		remote := metadata{
			signalFields: signalFields{
				Every:       "1h",
				GracePeriod: "1m",
			},
		}

		changes := p.fieldChanges(resource, remote)

		var output bytes.Buffer
		require.NoError(t, printPlan(&output, []operation{
			{
				action:  updateAction,
				changes: changes,
			},
		}))

		assert.Contains(t, output.String(), `grace_period: "1m" -> "5m"`)
		assert.Contains(t, output.String(), "ping_token: replacement requested (redacted)")
		assert.Contains(t, output.String(), "description: changed (values omitted)")
		assert.NotContains(t, output.String(), "every:")
		assert.NotContains(t, output.String(), "private-token")
		assert.NotContains(t, output.String(), "private-description")
	})

	t.Run("does not expose receiver settings", func(t *testing.T) {
		t.Parallel()

		p := planner{}
		resource := Resource{
			Kind: Receiver,
			Spec: map[string]any{
				"settings": map[string]any{
					"url": "private-url",
				},
			},
		}

		changes := p.fieldChanges(resource, metadata{})

		assert.Equal(t, []fieldChange{
			{
				field:  "configuration",
				detail: "replacement required; values not compared",
			},
		}, changes)
	})

	t.Run("reports group name changes", func(t *testing.T) {
		t.Parallel()

		p := planner{}
		resource := Resource{
			Kind: Group,
			Spec: map[string]any{
				"name": "new-name",
			},
		}
		remote := metadata{
			Name: "old-name",
		}

		changes := p.fieldChanges(resource, remote)

		assert.Equal(t, []fieldChange{
			{
				field:  "name",
				detail: `"old-name" -> "new-name"`,
			},
		}, changes)
	})

	t.Run("omits unchanged group name", func(t *testing.T) {
		t.Parallel()

		p := planner{}
		resource := Resource{
			Kind: Group,
			Spec: map[string]any{
				"name": "infrastructure",
			},
		}
		remote := metadata{
			Name: "infrastructure",
		}

		changes := p.fieldChanges(resource, remote)

		assert.Empty(t, changes)
	})

	t.Run("reports changed monitoring options", func(t *testing.T) {
		t.Parallel()

		p := planner{}
		resource := Resource{
			Kind: Signal,
			Spec: map[string]any{
				"secure":            true,
				"failure_messages":  true,
				"success_summaries": true,
			},
		}

		changes := p.fieldChanges(resource, metadata{})

		assert.Equal(t, []fieldChange{
			{
				field:  "secure",
				detail: "false -> true",
			},
			{
				field:  "failure_messages",
				detail: "false -> true",
			},
			{
				field:  "success_summaries",
				detail: "false -> true",
			},
		}, changes)
	})

	t.Run("redacts changed labels", func(t *testing.T) {
		t.Parallel()

		p := planner{}
		resource := Resource{
			Kind: Signal,
			Spec: map[string]any{
				"labels": map[string]any{
					"environment": "private-environment",
				},
			},
		}
		remote := metadata{
			signalFields: signalFields{
				Labels: map[string]string{
					"environment": "production",
				},
			},
		}

		changes := p.fieldChanges(resource, remote)

		assert.Equal(t, []fieldChange{
			{
				field:  "labels",
				detail: "changed (values omitted)",
			},
		}, changes)
	})

	t.Run("omits unchanged labels", func(t *testing.T) {
		t.Parallel()

		p := planner{}
		resource := Resource{
			Kind: Signal,
			Spec: map[string]any{
				"labels": map[string]any{
					"environment": "production",
				},
			},
		}
		remote := metadata{
			signalFields: signalFields{
				Labels: map[string]string{
					"environment": "production",
				},
			},
		}

		changes := p.fieldChanges(resource, remote)

		assert.Empty(t, changes)
	})

	t.Run("reports invalid labels without exposing values", func(t *testing.T) {
		t.Parallel()

		p := planner{}
		resource := Resource{
			Kind: Signal,
			Spec: map[string]any{
				"labels": map[string]any{
					"environment": 42,
				},
			},
		}

		changes := p.fieldChanges(resource, metadata{})

		assert.Equal(t, []fieldChange{
			{
				field:  "labels",
				detail: "changed (values omitted)",
			},
		}, changes)
	})

	t.Run("reports removed receiver assignments", func(t *testing.T) {
		t.Parallel()

		p := planner{}
		resource := Resource{
			Kind: Signal,
		}
		remote := metadata{
			signalFields: signalFields{
				Receivers:         []string{"receiver-one"},
				DisabledReceivers: []string{"receiver-two"},
			},
		}

		changes := p.fieldChanges(resource, remote)

		assert.Equal(t, []fieldChange{
			{
				field:  "receiver_ids",
				detail: "assignments changed",
			},
			{
				field:  "disabled_receiver_ids",
				detail: "assignments changed",
			},
		}, changes)
	})

	t.Run("omits unchanged signal fields", func(t *testing.T) {
		t.Parallel()

		p := planner{}
		resource := Resource{
			Kind: Signal,
		}

		changes := p.fieldChanges(resource, metadata{})

		assert.Empty(t, changes)
	})
}

func TestDesiredSignal(t *testing.T) {
	t.Parallel()

	t.Run("converts manifest fields", func(t *testing.T) {
		t.Parallel()

		spec := map[string]any{
			"title":                 "Database backup",
			"description":           "Daily backup",
			"ping_alias":            "database-backup",
			"cron":                  "0 2 * * *",
			"timezone":              "Europe/Zurich",
			"every":                 "24h",
			"grace_period":          "5m",
			"max_runtime":           "30m",
			"runtime_warning":       "20m",
			"heartbeat_timeout":     "2m",
			"progress_timeout":      "10m",
			"secure":                true,
			"failure_messages":      true,
			"success_summaries":     true,
			"ping_token":            "private-token",
			"receiver_ids":          []any{"receiver-one"},
			"disabled_receiver_ids": []any{"receiver-two"},
			"labels": map[string]any{
				"environment": "production",
			},
		}

		desired := desiredSignal(spec)

		assert.Equal(t, signalFields{
			Title:             "Database backup",
			Description:       "Daily backup",
			PingAlias:         "database-backup",
			Cron:              "0 2 * * *",
			Timezone:          "Europe/Zurich",
			Every:             "24h",
			GracePeriod:       "5m",
			MaxRuntime:        "30m",
			RuntimeWarning:    "20m",
			HeartbeatTimeout:  "2m",
			ProgressTimeout:   "10m",
			Secure:            true,
			FailureMessages:   true,
			SuccessSummaries:  true,
			Receivers:         []string{"receiver-one"},
			DisabledReceivers: []string{"receiver-two"},
			Labels: map[string]string{
				"environment": "production",
			},
		}, desired.signalFields)

		assert.True(t, desired.replaceToken)
		assert.False(t, desired.invalidLabels)
	})

	t.Run("does not request token replacement for empty token", func(t *testing.T) {
		t.Parallel()

		desired := desiredSignal(map[string]any{
			"ping_token": "",
		})

		assert.False(t, desired.replaceToken)
	})

	t.Run("detects invalid labels", func(t *testing.T) {
		t.Parallel()

		desired := desiredSignal(map[string]any{
			"labels": map[string]any{
				"valid":   "production",
				"invalid": 42,
			},
		})

		assert.True(t, desired.invalidLabels)
		assert.Equal(t, map[string]string{
			"valid": "production",
		}, desired.Labels)
	})
}

func TestDesiredLabels(t *testing.T) {
	t.Parallel()

	t.Run("converts string labels", func(t *testing.T) {
		t.Parallel()

		labels, invalid := desiredLabels(map[string]any{
			"environment": "production",
			"region":      "eu",
		})

		assert.False(t, invalid)
		assert.Equal(t, map[string]string{
			"environment": "production",
			"region":      "eu",
		}, labels)
	})

	t.Run("detects non-string values", func(t *testing.T) {
		t.Parallel()

		labels, invalid := desiredLabels(map[string]any{
			"valid":   "production",
			"invalid": true,
		})

		assert.True(t, invalid)
		assert.Equal(t, map[string]string{
			"valid": "production",
		}, labels)
	})

	t.Run("handles absent labels", func(t *testing.T) {
		t.Parallel()

		labels, invalid := desiredLabels(nil)

		assert.Nil(t, labels)
		assert.False(t, invalid)
	})
}

func TestAppendChange(t *testing.T) {
	t.Parallel()

	t.Run("appends changed string", func(t *testing.T) {
		t.Parallel()

		changes := appendChange(nil, "title", "old", "new")

		assert.Equal(t, []fieldChange{
			{
				field:  "title",
				detail: `"old" -> "new"`,
			},
		}, changes)
	})

	t.Run("omits unchanged string", func(t *testing.T) {
		t.Parallel()

		changes := appendChange(nil, "title", "same", "same")

		assert.Empty(t, changes)
	})

	t.Run("appends changed boolean", func(t *testing.T) {
		t.Parallel()

		changes := appendChange(nil, "secure", false, true)

		assert.Equal(t, []fieldChange{
			{
				field:  "secure",
				detail: "false -> true",
			},
		}, changes)
	})

	t.Run("omits unchanged boolean", func(t *testing.T) {
		t.Parallel()

		changes := appendChange(nil, "secure", true, true)

		assert.Empty(t, changes)
	})

	t.Run("appends changed integer", func(t *testing.T) {
		t.Parallel()

		changes := appendChange(nil, "count", 10, 20)

		assert.Equal(t, []fieldChange{
			{
				field:  "count",
				detail: "10 -> 20",
			},
		}, changes)
	})

	t.Run("omits equivalent durations", func(t *testing.T) {
		t.Parallel()

		changes := appendChange(nil, "every", "60m", "1h", equalDuration)

		assert.Empty(t, changes)
	})

	t.Run("appends different durations", func(t *testing.T) {
		t.Parallel()

		changes := appendChange(nil, "every", "1h", "2h", equalDuration)

		assert.Equal(t, []fieldChange{
			{
				field:  "every",
				detail: `"1h" -> "2h"`,
			},
		}, changes)
	})

	t.Run("preserves existing changes", func(t *testing.T) {
		t.Parallel()

		changes := []fieldChange{
			{
				field:  "title",
				detail: `"old" -> "new"`,
			},
		}

		changes = appendChange(changes, "secure", false, true)

		assert.Equal(t, []fieldChange{
			{
				field:  "title",
				detail: `"old" -> "new"`,
			},
			{
				field:  "secure",
				detail: "false -> true",
			},
		}, changes)
	})

	t.Run("preserves existing changes for equal values", func(t *testing.T) {
		t.Parallel()

		existing := []fieldChange{
			{
				field:  "title",
				detail: `"old" -> "new"`,
			},
		}

		changes := appendChange(existing, "secure", true, true)

		assert.Equal(t, existing, changes)
	})
}
