package declarative

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/containeroo/echo/pkg/protocol"
	"github.com/containeroo/echoctl/internal/management"
)

var (
	// errPendingDeletion indicates that resource has a pending deletion.
	errPendingDeletion = errors.New("resource has a pending deletion; resolve it before reconciling")

	// errDesiredIdentityMismatch indicates that desired identity differs from state.
	errDesiredIdentityMismatch = errors.New("desired identity differs from state; use a new key instead")

	// errIdentityAlreadyTracked indicates that resource identity is already tracked by another key.
	errIdentityAlreadyTracked = errors.New("resource identity is already tracked by another key")
)

// action describes the operation without serializing desired credentials.
type action string

const (
	// createAction allocates a new remote identity.
	createAction action = "create"
	// updateAction reconciles an existing full replacement definition.
	updateAction action = "update"
	// unchangedAction identifies an already matching or previously pruned resource.
	unchangedAction action = "unchanged"
	// deleteAction explicitly prunes a state-owned identity.
	deleteAction action = "delete"
)

// operation combines one plan action with its desired definition or prune target.
type operation struct {
	// action is the selected mutation.
	action action
	// key identifies the local resource.
	key string
	// resource holds the desired input for creates and updates.
	resource Resource
	// target identifies the existing resource or the resolved scope when available.
	target entry
	// changes describes observable differences without storing credentials.
	changes []fieldChange
	// alreadyDeleted marks a journaled deletion confirmed absent during planning.
	alreadyDeleted bool
}

// planner builds a read-only plan with dependency references and verified remote identities.
type planner struct {
	// api reads remote metadata without changing it.
	api *management.Client
	// stored contains state-owned identities.
	stored state
	// known maps desired keys to their already resolved UUIDs.
	known map[string]entry
	// targets detects multiple desired keys selecting one remote resource.
	targets map[entry]string
	// groups caches successful existing group lookups.
	groups map[string]bool
	// admin records a successful administrator collection read.
	admin bool
}

// Plan prints the proposed operations without making mutations or writing state.
func Plan(ctx context.Context, api *management.Client, manifest Manifest, filename string, output io.Writer) error {
	_, err := PlanWithChanges(ctx, api, manifest, filename, output)
	return err
}

// PlanWithChanges prints the plan and reports whether mutations are required.
func PlanWithChanges(ctx context.Context, api *management.Client, manifest Manifest, filename string, output io.Writer) (changed bool, err error) {
	stored, err := readState(filename, api.Base())
	if err != nil {
		return false, err
	}

	operations, err := buildPlan(ctx, api, manifest, stored)
	if err != nil {
		return false, err
	}

	if err := printPlan(output, operations); err != nil {
		return false, err
	}

	for _, op := range operations {
		if op.action != unchangedAction {
			return true, nil
		}
	}

	return false, nil
}

// buildPlan verifies all addressable resources before returning a dependency-ordered plan.
func buildPlan(ctx context.Context, api *management.Client, manifest Manifest, stored state) ([]operation, error) {
	p := planner{
		api:     api,
		stored:  stored,
		known:   make(map[string]entry),
		targets: make(map[entry]string),
		groups:  make(map[string]bool),
	}

	for key, identity := range stored.Entries {
		identity.Deleting = false
		p.targets[identity] = key
	}

	operations := make([]operation, 0, len(manifest.Resources)+len(manifest.Prune))
	for _, resource := range manifest.ordered() {
		op, err := p.desired(ctx, resource)
		if err != nil {
			return nil, fmt.Errorf("resource %s: %w", resource.Key, err)
		}

		operations = append(operations, op)
	}

	prunes, err := p.prunes(ctx, manifest, operations)
	if err != nil {
		return nil, err
	}

	return append(operations, prunes...), nil
}

// desired resolves a resource's identity and checks its current remote metadata.
func (p *planner) desired(ctx context.Context, resource Resource) (operation, error) {
	group := resolveGroup(resource.Group, p.known)
	target := entry{
		Kind:  resource.Kind,
		Group: group,
		ID:    resource.ID,
	}

	if stored, ok := p.stored.Entries[resource.Key]; ok {
		if stored.Deleting {
			return operation{}, errPendingDeletion
		}
		if !sameResource(stored, target) {
			return operation{}, errDesiredIdentityMismatch
		}
		target = stored
	}

	if err := p.checkScope(ctx, target); err != nil {
		return operation{}, err
	}

	if err := p.checkReceiverReferences(ctx, resource, target.Group); err != nil {
		return operation{}, err
	}

	op := operation{
		action:   createAction,
		key:      resource.Key,
		resource: resource,
		target:   target,
	}

	if target.ID == "" {
		if err := p.checkCreate(ctx, resource, target); err != nil {
			return operation{}, err
		}

		return op, nil
	}

	remote, err := p.checkUpdate(ctx, resource, target)
	if err != nil {
		return operation{}, err
	}

	p.known[resource.Key] = target
	op.action = updateAction

	if p.matches(resource, remote) {
		op.action = unchangedAction
	} else {
		op.changes = p.fieldChanges(resource, remote)
	}

	return op, nil
}

// sameResource preserves immutable state identity and prevents accidental scope changes.
func sameResource(stored, desired entry) bool {
	return stored.Kind == desired.Kind &&
		stored.Group == desired.Group &&
		(desired.ID == "" || stored.ID == desired.ID)
}

// resolveGroup preserves a new group's key until creation returns its UUID.
func resolveGroup(group string, known map[string]entry) string {
	if target := known[group]; target.Kind == Group && target.ID != "" {
		return target.ID
	}
	return group
}

// resolveReceiver returns an existing UUID or the acknowledged identity of a local receiver.
func resolveReceiver(id string, known map[string]entry) string {
	if protocol.ValidRunID(id) {
		return id
	}
	return known[id].ID
}

// checkScope verifies available scopes and administrator access before planning mutations.
func (p *planner) checkScope(ctx context.Context, target entry) error {
	if target.Kind == Group || target.Group == "global" {
		return p.checkAdminScope(ctx)
	}

	if isManifestKey(target.Group) {
		if target.ID != "" {
			return errors.New("existing resource cannot belong to an uncreated group")
		}
		return nil
	}

	if p.groups[target.Group] {
		return nil
	}

	var group metadata

	if err := p.api.Get(ctx, "/groups/"+target.Group, &group); err != nil {
		return err
	}

	if group.ID != target.Group {
		return errors.New("group identity does not match")
	}
	p.groups[target.Group] = true

	return nil
}

// checkAdminScope verifies administrator access once per plan.
func (p *planner) checkAdminScope(ctx context.Context) error {
	if p.admin {
		return nil
	}

	var groups []metadata

	if err := p.api.Get(ctx, "/admin/groups", &groups); err != nil {
		return err
	}

	p.admin = true

	return nil
}

// checkCreate rejects unsafe creation assumptions and secret-name collisions.
func (p *planner) checkCreate(ctx context.Context, resource Resource, target entry) error {
	if resource.requiresPingToken() {
		return errors.New("creating a secured signal requires ping_token")
	}

	if resource.Kind == Receiver && resource.Spec["keep_signing_key"] == true {
		return errors.New("keep_signing_key requires an existing receiver")
	}

	if resource.Kind != Secret {
		return nil
	}

	target.ID = text(resource.Spec, "name")

	if err := p.claim(resource.Key, target); err != nil {
		return err
	}

	if isManifestKey(target.Group) {
		return nil
	}

	var remote metadata

	err := p.api.Get(ctx, target.readRoute(), &remote)
	if management.IsNotFound(err) {
		return nil
	}

	if err != nil {
		return err
	}

	return errors.New("secret already exists; explicitly select its name with id to update it")
}

// checkUpdate ensures immutable fields match and the desired resource is not deployment-managed.
func (p *planner) checkUpdate(ctx context.Context, resource Resource, target entry) (metadata, error) {
	if err := p.claim(resource.Key, target); err != nil {
		return metadata{}, err
	}

	remote, err := inspect(ctx, p.api, target)
	if err != nil {
		return metadata{}, err
	}

	if err := checkReplacement(resource, target, remote); err != nil {
		return metadata{}, err
	}

	return remote, nil
}

// requiresPingToken reports whether a secured signal is missing a required credential.
func (r Resource) requiresPingToken() bool {
	return r.Kind == Signal && r.Spec["secure"] == true && text(r.Spec, "ping_token") == ""
}

// checkReplacement checks kind-specific restrictions when updating a resource.
func checkReplacement(resource Resource, target entry, remote metadata) error {
	switch target.Kind {
	case Secret:
		if !sameSecretIdentity(resource, target, remote) {
			return errors.New("secret name and source are immutable")
		}
	case Signal:
		if !remote.Secure && resource.requiresPingToken() {
			return errors.New("enabling signal authentication requires ping_token")
		}
	case Receiver:
		if remote.Kind != text(resource.Spec, "kind") {
			return errors.New("receiver kind is immutable")
		}
	}

	return nil
}

// sameSecretIdentity compares the immutable secret name and source.
func sameSecretIdentity(resource Resource, target entry, remote metadata) bool {
	return target.ID == text(resource.Spec, "name") && remote.Source == text(resource.Spec, "source")
}

// claim rejects duplicate desired targets or adoption of a different state-owned resource.
func (p *planner) claim(key string, target entry) error {
	if previous := p.targets[target]; previous != "" && previous != key {
		return errIdentityAlreadyTracked
	}
	p.targets[target] = key

	return nil
}

// checkReceiverReferences verifies explicitly addressed receivers are visible in the intended scope.
func (p *planner) checkReceiverReferences(ctx context.Context, resource Resource, group string) error {
	if resource.Kind != Signal {
		return nil
	}

	for _, id := range stringList(resource.Spec["receiver_ids"]) {
		if isManifestKey(id) {
			continue // Desired receivers are checked by their own plan operations.
		}

		scope := group
		if isManifestKey(group) {
			scope = "global" // A group that does not exist can only reference existing global receivers.
		}

		var remote metadata

		if err := p.api.Get(ctx, collection(Receiver, scope)+"/"+id, &remote); err != nil {
			return err
		}

		if remote.ID != id || !visibleReceiver(remote, scope) {
			return errors.New("receiver assignment is outside the intended scope")
		}
	}

	return nil
}

// visibleReceiver permits globals and receivers owned by the selected group.
func visibleReceiver(remote metadata, group string) bool {
	if remote.Global {
		return remote.GroupID == ""
	}
	return group != "global" && remote.GroupID == group
}
