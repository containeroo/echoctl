package execution

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReportingFailurePolicy(t *testing.T) {
	t.Parallel()

	t.Run("successful child fails when start report fails", func(t *testing.T) {
		t.Parallel()
		failure := errors.New("unavailable")
		reporter := &testReporter{start: func(context.Context, string) error { return failure }}
		err := Run(t.Context(), reporter, Options{Args: []string{"/bin/true"}, FailOnReportError: true})
		require.ErrorIs(t, err, failure)
		assert.ErrorContains(t, err, "start report failed")
		assert.Equal(t, reporter.started, reporter.completed)
		assert.Zero(t, reporter.code)
	})

	t.Run("successful child fails when completion report fails", func(t *testing.T) {
		t.Parallel()
		failure := errors.New("unavailable")
		reporter := &testReporter{err: failure, start: func(context.Context, string) error { return nil }}
		err := Run(t.Context(), reporter, Options{Args: []string{"/bin/true"}, FailOnReportError: true})
		require.ErrorIs(t, err, failure)
		assert.ErrorContains(t, err, "completion report failed")
		assert.Zero(t, reporter.code)
	})

	t.Run("child failure takes precedence", func(t *testing.T) {
		t.Parallel()
		reporter := &testReporter{err: errors.New("unavailable")}
		err := Run(t.Context(), reporter, Options{Args: []string{"/bin/sh", "-c", "exit 17"}, FailOnReportError: true})
		var exit *ExitError
		require.ErrorAs(t, err, &exit)
		assert.Equal(t, 17, exit.Code)
		assert.Equal(t, 17, reporter.code)
	})

	t.Run("successful reporting preserves success", func(t *testing.T) {
		t.Parallel()
		require.NoError(t, Run(t.Context(), &testReporter{}, Options{Args: []string{"/bin/true"}, FailOnReportError: true}))
	})
}
