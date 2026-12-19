package declarative

import (
	"fmt"
	"io"
)

// printPlan writes operations and observable configuration differences, excluding credentials.
func printPlan(output io.Writer, operations []operation) error {
	if _, err := fmt.Fprintln(output, "Resource plan:"); err != nil {
		return err
	}

	changes := 0
	for _, op := range operations {
		if err := printOperation(output, op); err != nil {
			return err
		}

		if op.action != unchangedAction {
			changes++
		}
	}

	_, err := fmt.Fprintf(output, "%d change(s), %d unchanged\n", changes, len(operations)-changes)

	return err
}

// printOperation writes one operation with its identity and relevant pruning notices.
func printOperation(output io.Writer, op operation) error {
	note := ""
	if op.action == deleteAction {
		note = " (requires --prune)"
	}

	if op.action == unchangedAction && op.resource.Key == "" {
		note = " (already pruned)"
	}

	if op.action == deleteAction && op.target.Kind == Group {
		note += " (also removes group memberships and tokens)"
	}

	identity := op.target.ID
	if identity != "" {
		identity = " [" + identity + "]"
	}

	if _, err := fmt.Fprintf(output, "  %-9s %-8s %s%s%s\n", op.action, op.target.Kind, op.key, identity, note); err != nil {
		return err
	}

	for _, change := range op.changes {
		if _, err := fmt.Fprintf(output, "    %s: %s\n", change.field, change.detail); err != nil {
			return err
		}
	}

	return nil
}
