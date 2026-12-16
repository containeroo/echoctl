package declarative

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"strings"

	"github.com/containeroo/echoctl/internal/management"
)

// reconciler executes one checked plan and persists newly created identities after each mutation.
type reconciler struct {
	// api sends management mutations.
	api *management.Client
	// filename is the private local state file.
	filename string
	// stored holds the current state entries.
	stored state
	// known maps desired keys to resolved remote identities.
	known map[string]entry
}

// Apply checks the plan, reconciles desired resources and optionally prunes explicitly selected state keys.
func Apply(ctx context.Context, api *management.Client, manifest Manifest, filename string, prune bool, output io.Writer) error {
	if len(manifest.Prune) > 0 && !prune {
		return errors.New("manifest contains prune selections; use --prune to permit deletion")
	}

	unlock, err := lockState(filename)
	if err != nil {
		return err
	}
	defer unlock()

	stored, err := readState(filename, api.Base())
	if err != nil {
		return err
	}

	operations, err := buildPlan(ctx, api, manifest, stored)
	if err != nil {
		return err
	}

	if err := printPlan(output, operations); err != nil {
		return err
	}

	r := reconciler{
		api:      api,
		filename: filename,
		stored:   stored,
		known:    make(map[string]entry),
	}

	for _, op := range operations {
		if err := ctx.Err(); err != nil {
			return err
		}

		if err := r.execute(ctx, op); err != nil {
			return fmt.Errorf("%s %s: %w (earlier operations may already have committed)", op.action, op.key, err)
		}

		if _, err := fmt.Fprintf(output, "  %s %s: done\n", op.action, op.key); err != nil {
			return err
		}
	}

	return nil
}

// execute resolves dependency IDs after their creators have completed.
func (r *reconciler) execute(ctx context.Context, op operation) error {
	if op.action == deleteAction {
		return r.remove(ctx, op)
	}

	if op.action == unchangedAction {
		if op.resource.Key != "" {
			r.known[op.key] = op.target
		}
		return nil
	}

	target := op.target
	target.Group = resolveGroup(op.resource.Group, r.known)

	if !validResolvedScope(target.Kind, target.Group) {
		return errors.New("group identity is not resolved")
	}

	spec, err := r.payload(op)
	if err != nil {
		return err
	}

	target, err = r.writeResource(ctx, op, target, spec)
	if err != nil {
		return err
	}

	r.known[op.key] = target

	return nil
}

// writeResource creates or replaces a desired resource and returns its concrete identity.
func (r *reconciler) writeResource(ctx context.Context, op operation, target entry, spec map[string]any) (entry, error) {
	if op.action == createAction {
		return r.create(ctx, op.key, target, spec)
	}

	if err := r.api.Update(ctx, target.route(), spec); err != nil {
		return entry{}, err
	}

	return target, nil
}

// payload resolves receiver references and adapts create-only fields to replacement requests.
func (r *reconciler) payload(op operation) (map[string]any, error) {
	spec := maps.Clone(op.resource.Spec)
	if op.target.Kind == Secret && op.action == updateAction {
		return map[string]any{"value": spec["value"]}, nil
	}

	if op.target.Kind != Signal {
		return spec, nil
	}

	if op.action == updateAction {
		// Reconciliation must not arm an existing waiting signal again.
		delete(spec, "start_immediately")
	}

	for _, field := range []string{"receiver_ids", "disabled_receiver_ids"} {
		if value, ok := spec[field]; ok {
			ids, err := r.resolveReceivers(stringList(value))
			if err != nil {
				return nil, err
			}

			spec[field] = ids
		}
	}
	return spec, validateReceiverLists(spec)
}

// resolveReceivers replaces symbolic references with acknowledged receiver UUIDs.
func (r *reconciler) resolveReceivers(values []string) ([]string, error) {
	ids := make([]string, 0, len(values))

	for _, id := range values {
		if strings.HasPrefix(id, "@") {
			id = r.known[id[1:]].ID
			if id == "" {
				return nil, errors.New("receiver identity is not resolved")
			}
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// create journals a pending operation before POST and records the acknowledged identity atomically.
func (r *reconciler) create(ctx context.Context, key string, target entry, spec map[string]any) (entry, error) {
	// Reserve enough space for the longest possible acknowledged identity before POST.
	projected := r.stored
	projected.Entries = maps.Clone(r.stored.Entries)
	projected.Pruned = maps.Clone(r.stored.Pruned)
	delete(projected.Pruned, key)
	acknowledged := target
	acknowledged.ID = strings.Repeat("a", 64)
	projected.Entries[key] = acknowledged

	if _, err := encodeState(projected); err != nil {
		return entry{}, err
	}

	target.Pending = true
	delete(r.stored.Pruned, key)
	r.stored.Entries[key] = target

	if err := saveState(r.filename, r.stored); err != nil {
		return entry{}, err
	}

	var result metadata

	if err := r.api.Create(ctx, collection(target.Kind, target.Group), spec, &result); err != nil {
		return entry{}, fmt.Errorf("creation outcome unresolved; inspect Echo and recover state before retrying: %w", err)
	}

	target.ID = result.ID

	if target.Kind == Secret {
		target.ID = result.Name
		if target.ID != text(spec, "name") {
			return entry{}, errors.New("unexpected created secret identity; recover pending state")
		}
	}

	target.Pending = false
	if !target.valid() {
		return entry{}, errors.New("invalid created resource identity; recover pending state")
	}

	r.stored.Entries[key] = target

	if err := saveState(r.filename, r.stored); err != nil {
		return entry{}, fmt.Errorf("creation acknowledged but saving state failed; inspect Echo before retrying: %w", err)
	}

	return target, nil
}

// remove rechecks ownership and group contents immediately before an explicitly permitted deletion.
func (r *reconciler) remove(ctx context.Context, op operation) error {
	if op.alreadyDeleted {
		return r.recordDeletion(op)
	}

	if _, err := inspect(ctx, r.api, op.target); err != nil {
		return err
	}

	if op.target.Kind == Group {
		if err := checkGroupContents(ctx, r.api, op.target.ID, nil); err != nil {
			return err
		}
	}

	// Ensure the confirmed tombstone fits before making the remote deletion.
	projected := r.stored
	projected.Entries = maps.Clone(r.stored.Entries)
	projected.Pruned = maps.Clone(r.stored.Pruned)
	delete(projected.Entries, op.key)
	projected.Pruned[op.key] = op.target

	if _, err := encodeState(projected); err != nil {
		return err
	}

	journal := op.target
	journal.Deleting = true
	r.stored.Entries[op.key] = journal

	if err := saveState(r.filename, r.stored); err != nil {
		return err
	}

	if err := r.api.Delete(ctx, op.target.route()); err != nil {
		return fmt.Errorf("deletion outcome unresolved; rerun prune to inspect recovery (secrets may require manual resolution): %w", err)
	}

	return r.recordDeletion(op)
}

// recordDeletion makes a confirmed deletion durable and safe to repeat.
func (r *reconciler) recordDeletion(op operation) error {
	delete(r.stored.Entries, op.key)
	r.stored.Pruned[op.key] = op.target
	return saveState(r.filename, r.stored)
}
