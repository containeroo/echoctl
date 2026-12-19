package declarative

import (
	"fmt"
	"maps"
)

// fieldChange describes a changed field and its safe display representation.
type fieldChange struct {
	// field is the manifest property name.
	field string
	// detail is the printable difference, with sensitive values omitted.
	detail string
}

// desiredSignalFields holds the typed desired values used by plan comparisons.
type desiredSignalFields struct {
	// signalFields contains observable signal properties.
	signalFields
	// replaceToken indicates that a write-only credential was supplied.
	replaceToken bool
	// invalidLabels indicates that a label value was not a string.
	invalidLabels bool
}

// fieldChanges describes observable changes without modifying reconciliation decisions.
func (p *planner) fieldChanges(resource Resource, remote metadata) []fieldChange {
	switch resource.Kind {
	case Group:
		return appendChange(nil, "name", remote.Name, text(resource.Spec, "name"))
	case Signal:
		return p.signalChanges(desiredSignal(resource.Spec), remote.signalFields)
	default:
		return []fieldChange{
			{
				field:  "configuration",
				detail: "replacement required; values not compared",
			},
		}
	}
}

// desiredSignal converts manifest values at the comparison boundary.
func desiredSignal(spec map[string]any) desiredSignalFields {
	desired := desiredSignalFields{
		signalFields: signalFields{
			Title:             text(spec, "title"),
			Description:       text(spec, "description"),
			PingAlias:         text(spec, "ping_alias"),
			Cron:              text(spec, "cron"),
			Timezone:          text(spec, "timezone"),
			Every:             text(spec, "every"),
			GracePeriod:       text(spec, "grace_period"),
			MaxRuntime:        text(spec, "max_runtime"),
			RuntimeWarning:    text(spec, "runtime_warning"),
			HeartbeatTimeout:  text(spec, "heartbeat_timeout"),
			ProgressTimeout:   text(spec, "progress_timeout"),
			Secure:            spec["secure"] == true,
			FailureMessages:   spec["failure_messages"] == true,
			SuccessSummaries:  spec["success_summaries"] == true,
			Receivers:         stringList(spec["receiver_ids"]),
			DisabledReceivers: stringList(spec["disabled_receiver_ids"]),
		},
		replaceToken: text(spec, "ping_token") != "",
	}

	desired.Labels, desired.invalidLabels = desiredLabels(spec["labels"])

	return desired
}

// desiredLabels converts manifest labels and reports invalid label values.
func desiredLabels(value any) (labels map[string]string, invalid bool) {
	raw, ok := value.(map[string]any)
	if !ok {
		return nil, false
	}

	labels = make(map[string]string, len(raw))

	for key, value := range raw {
		label, ok := value.(string)
		if !ok {
			invalid = true
			continue
		}

		labels[key] = label
	}

	return labels, invalid
}

// signalChanges describes schedule, monitoring and assignment changes.
func (p *planner) signalChanges(desired desiredSignalFields, remote signalFields) []fieldChange {
	var changes []fieldChange

	changes = appendChange(changes, "title", remote.Title, desired.Title)
	changes = appendChange(changes, "ping_alias", remote.PingAlias, desired.PingAlias)
	changes = appendChange(changes, "cron", remote.Cron, desired.Cron)

	if remote.Cron != "" {
		changes = appendChange(changes, "timezone", remote.Timezone, desired.Timezone)
	}

	changes = append(changes, redactedChanges(desired, remote)...)
	changes = append(changes, durationChanges(desired.signalFields, remote)...)
	changes = append(changes, optionChanges(desired.signalFields, remote)...)
	changes = append(changes, p.assignmentChanges(desired, remote)...)

	return changes
}

// redactedChanges describes changed properties without exposing their values.
func redactedChanges(desired desiredSignalFields, remote signalFields) []fieldChange {
	var changes []fieldChange

	if remote.Description != desired.Description {
		changes = append(changes, fieldChange{
			field:  "description",
			detail: "changed (values omitted)",
		})
	}

	if desired.invalidLabels || !maps.Equal(desired.Labels, remote.Labels) {
		changes = append(changes, fieldChange{
			field:  "labels",
			detail: "changed (values omitted)",
		})
	}

	return changes
}

// durationChanges compares normalized duration values.
func durationChanges(desired, remote signalFields) []fieldChange {
	var changes []fieldChange

	changes = appendChange(changes, "every", remote.Every, desired.Every, equalDuration)
	changes = appendChange(changes, "grace_period", remote.GracePeriod, desired.GracePeriod, equalDuration)
	changes = appendChange(changes, "max_runtime", remote.MaxRuntime, desired.MaxRuntime, equalDuration)
	changes = appendChange(changes, "runtime_warning", remote.RuntimeWarning, desired.RuntimeWarning, equalDuration)
	changes = appendChange(changes, "heartbeat_timeout", remote.HeartbeatTimeout, desired.HeartbeatTimeout, equalDuration)
	changes = appendChange(changes, "progress_timeout", remote.ProgressTimeout, desired.ProgressTimeout, equalDuration)

	return changes
}

// optionChanges describes changed boolean monitoring options.
func optionChanges(desired, remote signalFields) []fieldChange {
	var changes []fieldChange

	changes = appendChange(changes, "secure", remote.Secure, desired.Secure)
	changes = appendChange(changes, "failure_messages", remote.FailureMessages, desired.FailureMessages)
	changes = appendChange(changes, "success_summaries", remote.SuccessSummaries, desired.SuccessSummaries)

	return changes
}

// assignmentChanges reports assignment changes and write-only credential replacement.
func (p *planner) assignmentChanges(desired desiredSignalFields, remote signalFields) []fieldChange {
	var changes []fieldChange

	if !p.sameReceivers(desired.Receivers, remote.Receivers) {
		changes = append(changes, fieldChange{
			field:  "receiver_ids",
			detail: "assignments changed",
		})
	}

	if !p.sameReceivers(desired.DisabledReceivers, remote.DisabledReceivers) {
		changes = append(changes, fieldChange{
			field:  "disabled_receiver_ids",
			detail: "assignments changed",
		})
	}

	if desired.replaceToken {
		changes = append(changes, fieldChange{
			field:  "ping_token",
			detail: "replacement requested (redacted)",
		})
	}

	return changes
}

// appendChange records unequal values using an optional custom equality function.
func appendChange[T comparable](changes []fieldChange, field string, before, after T, equal ...func(T, T) bool) []fieldChange {
	same := before == after

	if len(equal) > 0 {
		same = equal[0](before, after)
	}

	if same {
		return changes
	}

	return append(changes, fieldChange{
		field:  field,
		detail: fmt.Sprintf("%#v -> %#v", before, after),
	})
}
