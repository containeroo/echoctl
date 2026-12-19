package declarative

import (
	"context"
	"errors"
	"net/url"

	"github.com/containeroo/echoctl/internal/management"
)

var (
	// errDeploymentManaged indicates that resource is managed by Echo deployment configuration.
	errDeploymentManaged = errors.New("resource is managed by Echo deployment configuration")

	// errRemoteIdentityMismatch indicates that remote resource identity or ownership does not match.
	errRemoteIdentityMismatch = errors.New("remote resource identity or ownership does not match")
)

// metadata describes only remote identity, ownership and immutable type fields.
type metadata struct {
	// ID is the resource UUID returned by Echo.
	ID string `json:"id"`
	// Name is the secret name or display name.
	Name string `json:"name"`
	// GroupID identifies actual receiver or signal ownership.
	GroupID string `json:"group_id"`
	// Global identifies a globally owned receiver.
	Global bool `json:"global"`
	// Managed reports whether server deployment YAML owns the resource.
	Managed bool `json:"managed"`
	// Kind is the immutable receiver delivery type.
	Kind string `json:"kind"`
	// Source is the immutable secret provider.
	Source string `json:"source"`
	// signalFields contains the observable signal configuration for no-op detection.
	signalFields
}

// collection selects a documented management route from a validated resource scope.
func collection(kind Kind, group string) string {
	if kind == Group {
		return "/admin/groups"
	}

	base := "/admin"
	if group != "global" {
		base = "/groups/" + url.PathEscape(group)
	}

	switch kind {
	case Secret:
		return base + "/secrets"
	case Receiver:
		return base + "/receivers"
	case Signal:
		return base + "/signals"
	}
	return ""
}

// route returns the concrete mutation path for an existing resource.
func (e entry) route() string {
	return collection(e.Kind, e.Group) + "/" + url.PathEscape(e.ID)
}

// readRoute uses the group detail read route instead of its administrator mutation route.
func (e entry) readRoute() string {
	if e.Kind == Group {
		return "/groups/" + url.PathEscape(e.ID)
	}
	return e.route()
}

// inspect verifies that a resource exists, is not deployment-managed and has the expected ownership.
func inspect(ctx context.Context, api *management.Client, target entry) (metadata, error) {
	var remote metadata

	if err := api.Get(ctx, target.readRoute(), &remote); err != nil {
		return metadata{}, err
	}

	if remote.Managed {
		return metadata{}, errDeploymentManaged
	}

	if !matchesIdentity(target, remote) {
		return metadata{}, errRemoteIdentityMismatch
	}

	return remote, nil
}

// matchesIdentity prevents group routes from accidentally adopting visible global receivers.
func matchesIdentity(target entry, remote metadata) bool {
	if target.Kind == Secret {
		return target.ID == remote.Name
	}

	if target.ID != remote.ID {
		return false
	}

	if target.Kind == Group {
		return true
	}

	if target.Group == "global" {
		return target.Kind == Receiver && remote.Global && remote.GroupID == ""
	}

	return !remote.Global && remote.GroupID == target.Group
}
