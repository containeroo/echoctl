//go:build e2e

package e2e

import (
	"testing"

	"github.com/stretchr/testify/require"
)

// testMonitoring checks child exit codes, persisted transitions and actual HTTP deliveries.
func testMonitoring(t *testing.T, f fixture) {
	w := provision(t, f, "monitor")
	w.run(t, 0, "run", "--fail-on-report-error", "--", "sh", "-c", "exit 0")
	w.assertSignal(t, "Scheduled job", "active")
	require.Equal(t, 1, w.events(t, "ping"))

	w.run(t, 17, "run", "--", "sh", "-c", "exit 17")
	w.assertSignal(t, "Scheduled job", "missing")
	require.Equal(t, 1, w.events(t, "missing"))
	w.awaitNotifications(t, "missing")

	w.run(t, 0, "run", "--fail-on-report-error", "--", "sh", "-c", "exit 0")
	w.assertSignal(t, "Scheduled job", "active")
	require.Equal(t, 1, w.events(t, "restored"))
	w.awaitNotifications(t, "missing", "restored")
}
