package declarative

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/containeroo/echoctl/internal/management"
)

var (
	// errNotOwned indicates that a resource is not owned by this state.
	errNotOwned = errors.New("not owned by this state")

	// errPendingSecretDeletion prevents retrying a deletion against a potentially reused secret name.
	errPendingSecretDeletion = errors.New("pending secret deletion requires manual recovery; its name may have been reused")
)

// prunes verifies explicit state-owned removals and orders them after all desired mutations.
func (p *planner) prunes(ctx context.Context, manifest Manifest, desired []operation) ([]operation, error) {
	operations := make([]operation, 0, len(manifest.Prune))

	for _, key := range manifest.Prune {
		op, err := p.planPrune(ctx, key)
		if err != nil {
			return nil, fmt.Errorf("prune %s: %w", key, err)
		}

		operations = append(operations, op)
	}

	slices.SortStableFunc(operations, func(a, b operation) int {
		return cmp.Compare(rank(b.target.Kind), rank(a.target.Kind))
	})

	if err := p.checkPruneReceivers(desired, operations); err != nil {
		return nil, err
	}

	if err := p.checkPruneGroups(ctx, desired, operations); err != nil {
		return nil, err
	}

	return operations, nil
}

// planPrune verifies ownership and resolves an interrupted deletion without replaying a reused secret name.
func (p *planner) planPrune(ctx context.Context, key string) (operation, error) {
	target, ok := p.stored.Entries[key]
	if !ok {
		if previous, pruned := p.stored.Pruned[key]; pruned {
			return operation{action: unchangedAction, key: key, target: previous}, nil
		}
		return operation{}, errNotOwned
	}

	deleting := target.Deleting
	target.Deleting = false

	if err := p.checkScope(ctx, target); err != nil {
		return operation{}, err
	}

	_, err := inspect(ctx, p.api, target)
	absent := deleting && management.IsNotFound(err)
	if err != nil && !absent {
		return operation{}, err
	}

	if deleting && !absent && target.Kind == Secret {
		return operation{}, errPendingSecretDeletion
	}
	return operation{action: deleteAction, key: key, target: target, alreadyDeleted: absent}, nil
}

// checkPruneGroups refuses implicit cascades of signals, receivers or secrets.
func (p *planner) checkPruneGroups(ctx context.Context, desired, prunes []operation) error {
	selected := make(map[entry]bool)
	for _, op := range prunes {
		if op.action == deleteAction {
			selected[op.target] = true
		}
	}

	for _, op := range prunes {
		if op.action != deleteAction || op.alreadyDeleted || op.target.Kind != Group {
			continue
		}

		if err := p.checkGroupPrune(ctx, op.target.ID, desired, selected); err != nil {
			return fmt.Errorf("prune %s: %w", op.key, err)
		}
	}
	return nil
}

// checkGroupPrune rejects desired or unselected resources before inspecting the remote group.
func (p *planner) checkGroupPrune(ctx context.Context, group string, desired []operation, selected map[entry]bool) error {
	for _, wanted := range desired {
		if wanted.target.Group == group {
			return errors.New("cannot prune a group containing a desired resource")
		}
	}

	for _, stored := range p.stored.Entries {
		stored.Deleting = false
		if stored.Group == group && !selected[stored] {
			return errors.New("cannot prune a group containing an unselected state resource")
		}
	}

	return checkGroupContents(ctx, p.api, group, selected)
}

// checkGroupContents requires every actual group resource to be explicitly selected for deletion.
func checkGroupContents(ctx context.Context, api *management.Client, group string, selected map[entry]bool) error {
	for _, kind := range []Kind{Signal, Receiver, Secret} {
		if err := checkCollectionContents(ctx, api, group, kind, selected); err != nil {
			return err
		}
	}
	return nil
}

// checkCollectionContents checks that each owned resource is selected for deletion.
func checkCollectionContents(ctx context.Context, api *management.Client, group string, kind Kind, selected map[entry]bool) error {
	var rows []metadata

	if err := api.Get(ctx, collection(kind, group), &rows); err != nil {
		return err
	}

	for _, row := range rows {
		if kind == Receiver && row.Global {
			continue
		}

		id := row.ID
		if kind == Secret {
			id = row.Name
		}

		target := entry{
			Kind:  kind,
			Group: group,
			ID:    id,
		}
		if !selected[target] {
			return errors.New("group contains resources not explicitly selected for pruning")
		}
	}

	return nil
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
