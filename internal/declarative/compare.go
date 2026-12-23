package declarative

import (
	"slices"
	"time"
)

// signalFields projects only observable configuration, never health or diagnostic history.
type signalFields struct {
	// Title is the display name.
	Title string `json:"title"`
	// Description documents the monitored activity.
	Description string `json:"description"`
	// Labels classify the signal.
	Labels map[string]string `json:"labels"`
	// PingAlias is the optional readable reporting path component.
	PingAlias string `json:"ping_alias"`
	// Every is the interval in Go duration syntax.
	Every string `json:"every"`
	// Cron is the alternative cron expression.
	Cron string `json:"cron"`
	// Timezone is the cron timezone.
	Timezone string `json:"timezone"`
	// GracePeriod is the permitted scheduling delay.
	GracePeriod string `json:"grace_period"`
	// MaxRuntime is the hard execution deadline.
	MaxRuntime string `json:"max_runtime"`
	// RuntimeWarning is the non-failing runtime threshold.
	RuntimeWarning string `json:"runtime_warning"`
	// HeartbeatTimeout bounds the liveness report gap.
	HeartbeatTimeout string `json:"heartbeat_timeout"`
	// ProgressTimeout bounds the progress report gap.
	ProgressTimeout string `json:"progress_timeout"`
	// FailureMessages controls diagnostic retention.
	FailureMessages bool `json:"failure_messages"`
	// SuccessSummaries controls successful execution summary retention.
	SuccessSummaries bool `json:"success_summaries"`
	// Secure requires signal bearer authentication.
	Secure bool `json:"secure"`
	// Receivers lists assigned receiver IDs.
	Receivers []string `json:"receiver_ids"`
	// DisabledReceivers lists muted receiver IDs.
	DisabledReceivers []string `json:"disabled_receiver_ids"`
}

// equalDuration treats omitted optional durations as zero and rejects malformed remote values.
func equalDuration(left, right string) bool {
	if left == "" {
		left = "0s"
	}

	if right == "" {
		right = "0s"
	}

	a, err := time.ParseDuration(left)
	b, remoteErr := time.ParseDuration(right)

	return err == nil && remoteErr == nil && a == b
}

// sameReceivers compares assignment sets independent of their order and symbolic spelling.
func (p *planner) sameReceivers(ids, remote []string) bool {
	var desired []string

	for _, id := range ids {
		id = resolveReceiver(id, p.known)
		if id == "" {
			return false
		}
		desired = append(desired, id)
	}

	actual := slices.Clone(remote)
	slices.Sort(desired)
	slices.Sort(actual)

	return slices.Equal(desired, actual)
}
