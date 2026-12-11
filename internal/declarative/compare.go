package declarative

import (
	"errors"
	"maps"
	"slices"
	"strings"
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

// matches detects unchanged groups and observable signals; write-only inputs require replacement.
func (p *planner) matches(resource Resource, remote metadata) bool {
	switch resource.Kind {
	case Group:
		return remote.Name == text(resource.Spec, "name")
	case Signal:
		return p.signalMatches(resource.Spec, remote.signalFields)
	}
	return false
}

// signalMatches compares normalized signal fields without assuming a supplied credential is unchanged.
func (p *planner) signalMatches(spec map[string]any, remote signalFields) bool {
	if text(spec, "ping_token") != "" {
		return false
	}

	if !sameSignalText(spec, remote) || !sameSignalDurations(spec, remote) {
		return false
	}

	if !sameSignalOptions(spec, remote) {
		return false
	}

	return p.sameReceivers(spec, "receiver_ids", remote.Receivers) && p.sameReceivers(spec, "disabled_receiver_ids", remote.DisabledReceivers)
}

// sameSignalText compares names, aliases, schedule fields and labels.
func sameSignalText(spec map[string]any, remote signalFields) bool {
	if !sameDisplayFields(spec, remote) || !sameCronFields(spec, remote) {
		return false
	}

	labels := make(map[string]string)
	if values, ok := spec["labels"].(map[string]any); ok {
		for key, value := range values {
			label, ok := value.(string)
			if !ok {
				return false
			}
			labels[key] = label
		}
	}

	return maps.Equal(labels, remote.Labels)
}

// sameDisplayFields compares readable signal metadata.
func sameDisplayFields(spec map[string]any, remote signalFields) bool {
	return text(spec, "title") == remote.Title &&
		text(spec, "description") == remote.Description &&
		text(spec, "ping_alias") == remote.PingAlias
}

// sameCronFields compares cron expressions and their timezone when a cron schedule is used.
func sameCronFields(spec map[string]any, remote signalFields) bool {
	return text(spec, "cron") == remote.Cron &&
		(remote.Cron == "" || text(spec, "timezone") == remote.Timezone)
}

// sameSignalDurations compares duration values rather than their textual representations.
func sameSignalDurations(spec map[string]any, remote signalFields) bool {
	return equalDuration(text(spec, "every"), remote.Every) &&
		equalDuration(text(spec, "grace_period"), remote.GracePeriod) &&
		equalDuration(text(spec, "max_runtime"), remote.MaxRuntime) &&
		equalDuration(text(spec, "runtime_warning"), remote.RuntimeWarning) &&
		equalDuration(text(spec, "heartbeat_timeout"), remote.HeartbeatTimeout) &&
		equalDuration(text(spec, "progress_timeout"), remote.ProgressTimeout)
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

// sameSignalOptions compares the boolean monitoring settings.
func sameSignalOptions(spec map[string]any, remote signalFields) bool {
	return (spec["secure"] == true) == remote.Secure &&
		(spec["failure_messages"] == true) == remote.FailureMessages &&
		(spec["success_summaries"] == true) == remote.SuccessSummaries
}

// sameReceivers compares assignment sets independent of their order and symbolic spelling.
func (p *planner) sameReceivers(spec map[string]any, field string, remote []string) bool {
	var desired []string

	for _, id := range stringList(spec[field]) {
		if strings.HasPrefix(id, "@") {
			id = p.known[id[1:]].ID
			if id == "" {
				return false
			}
		}
		desired = append(desired, id)
	}

	actual := slices.Clone(remote)
	slices.Sort(desired)
	slices.Sort(actual)

	return slices.Equal(desired, actual)
}

// checkPruneReceivers prevents a desired signal from assigning a receiver selected for deletion.
func (p *planner) checkPruneReceivers(desired, prunes []operation) error {
	selected := make(map[string]bool)
	for _, op := range prunes {
		if op.action == deleteAction && op.target.Kind == Receiver {
			selected[op.target.ID] = true
		}
	}
	for _, op := range desired {
		if op.target.Kind != Signal {
			continue
		}

		for _, id := range stringList(op.resource.Spec["receiver_ids"]) {
			if selected[id] {
				return errors.New("desired signal assigns a receiver selected for pruning")
			}
		}
	}

	return nil
}
