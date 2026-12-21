// Package declarative plans and reconciles explicitly selected API-managed resources.
package declarative

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"go.yaml.in/yaml/v4"

	"github.com/containeroo/echo/pkg/ascii"
	"github.com/containeroo/echo/pkg/protocol"
)

const (
	// maxManifestBytes limits the size of one desired configuration document.
	maxManifestBytes = 2 * 1024 * 1024
	// maxResources bounds the size of a single reconciliation.
	maxResources = 1024
)

// Kind selects one resource type supported by the existing REST API.
type Kind string

const (
	// Group identifies an instance-owned group.
	Group Kind = "Group"
	// Secret identifies a scoped named credential.
	Secret Kind = "Secret"
	// Receiver identifies a notification destination.
	Receiver Kind = "Receiver"
	// Signal identifies a monitored activity.
	Signal Kind = "Signal"
)

// Manifest contains the desired API resource definitions and opt-in prune selections.
type Manifest struct {
	// Version selects the local manifest format.
	Version int `yaml:"version"`
	// Resources lists desired objects in any order.
	Resources []Resource `yaml:"resources"`
	// Prune explicitly names previously created state keys to delete.
	Prune []string `yaml:"prune"`
}

// Resource associates a stable local key with one REST API input document.
type Resource struct {
	// Key identifies the resource in local state and references.
	Key string `yaml:"key"`
	// Kind identifies the API collection.
	Kind Kind `yaml:"kind"`
	// Group is a group UUID, a manifest key, or global for receivers and secrets.
	Group string `yaml:"group,omitempty"`
	// ID explicitly selects an existing UUID or secret name instead of creating an object.
	ID string `yaml:"id,omitempty"`
	// Spec contains the complete REST API input using JSON field names.
	Spec map[string]any `yaml:"spec"`
	// ValueFromEnv injects credential fields from local environment variables.
	ValueFromEnv map[string]string `yaml:"value_from_env,omitempty"`
}

// Load reads one strict, bounded YAML or JSON manifest and resolves local credentials.
func Load(filename string) (Manifest, error) {
	file, err := os.Open(filename)
	if err != nil {
		return Manifest{}, fmt.Errorf("open manifest: %w", err)
	}
	defer file.Close() // nolint:errcheck

	data, err := io.ReadAll(io.LimitReader(file, maxManifestBytes+1))
	if err != nil || len(data) > maxManifestBytes {
		return Manifest{}, errors.New("cannot read manifest or manifest exceeds size limit")
	}

	return decodeManifest(data)
}

// decodeManifest rejects unknown envelope fields and multiple documents.
func decodeManifest(data []byte) (Manifest, error) {
	var manifest Manifest

	if err := yaml.Load(data, &manifest, yaml.WithKnownFields(), yaml.WithUniqueKeys()); err != nil {
		return Manifest{}, errors.New("invalid manifest YAML, unknown or duplicate field, or multiple documents")
	}

	if err := manifest.validate(); err != nil {
		return Manifest{}, err
	}

	return manifest, nil
}

// validate checks resource definitions, local keys, scope references and prune selections.
func (m Manifest) validate() error {
	if m.Version != 1 || len(m.Resources)+len(m.Prune) > maxResources {
		return errors.New("manifest requires version 1 and at most 1024 resources and prune selections")
	}

	index, err := m.validateResources()
	if err != nil {
		return err
	}

	for _, resource := range m.Resources {
		if err := resource.validateReferences(index); err != nil {
			return fmt.Errorf("resource %s: %w", resource.Key, err)
		}
	}
	return validatePrune(m.Prune, index)
}

// validateResources checks individual definitions and builds an index of unique resource keys.
func (m Manifest) validateResources() (map[string]Resource, error) {
	index := make(map[string]Resource, len(m.Resources))
	aliases := make(map[string]bool)
	for _, resource := range m.Resources {
		if resource.Key == "global" || protocol.ValidRunID(resource.Key) {
			return nil, fmt.Errorf("reserved resource key %q: choose a key other than global or a UUID", resource.Key)
		}
		if !validKey(resource.Key) || index[resource.Key].Key != "" {
			return nil, errors.New("invalid or duplicate resource key")
		}

		if err := resource.validate(); err != nil {
			return nil, fmt.Errorf("resource %s: %w", resource.Key, err)
		}

		if resource.Kind == Signal {
			alias := text(resource.Spec, "ping_alias")
			if alias != "" && aliases[alias] {
				return nil, errors.New("duplicate signal ping_alias")
			}
			aliases[alias] = true
		}

		index[resource.Key] = resource
	}

	return index, nil
}

// validatePrune prevents repeated selections and deletion of desired resources.
func validatePrune(keys []string, index map[string]Resource) error {
	seen := make(map[string]bool, len(keys))
	for _, key := range keys {
		if !validPruneKey(key, seen, index) {
			return errors.New("prune keys must be unique, valid and absent from desired resources")
		}
		seen[key] = true
	}
	return nil
}

// validPruneKey permits only valid, unique keys absent from the desired manifest.
func validPruneKey(key string, seen map[string]bool, index map[string]Resource) bool {
	return isManifestKey(key) && !seen[key] && index[key].Key == ""
}

// validKey accepts bounded lowercase names suitable for state keys and secret paths.
func validKey(key string) bool {
	return len(key) >= 1 && len(key) <= 64 &&
		ascii.All(key, ascii.IsLowerAlphanumeric[byte], "_-")
}

// isManifestKey distinguishes local references from global scope and existing UUIDs.
func isManifestKey(value string) bool {
	return value != "global" && validKey(value) && !protocol.ValidRunID(value)
}

// validateScope checks the group syntax before resolving local references.
func (r Resource) validateScope() error {
	if r.Kind == Group {
		if r.Group != "" {
			return errors.New("group must be omitted for a Group resource")
		}
		return nil
	}

	if validResolvedScope(r.Kind, r.Group) || isManifestKey(r.Group) {
		return nil
	}

	expected := "a bare group key or a lowercase group UUID"
	if r.Kind == Receiver || r.Kind == Secret {
		expected = "a bare group key, a lowercase group UUID or global"
	}
	if r.Group == "" {
		return fmt.Errorf("missing group: expected %s", expected)
	}
	return fmt.Errorf("invalid group %.64q: expected %s", r.Group, expected)
}

// validateReferences checks group and receiver dependencies before contacting Echo.
func (r Resource) validateReferences(index map[string]Resource) error {
	if isManifestKey(r.Group) && index[r.Group].Kind != Group {
		return fmt.Errorf("group %q must reference a Group declared in this manifest", r.Group)
	}

	if r.Kind != Signal {
		return nil
	}

	for _, field := range []string{"receiver_ids", "disabled_receiver_ids"} {
		for _, id := range stringList(r.Spec[field]) {
			if protocol.ValidRunID(id) {
				continue
			}
			if !isManifestKey(id) {
				return fmt.Errorf("invalid %s entry %.64q: expected a bare receiver key or a lowercase receiver UUID", field, id)
			}
			if !receiverInScope(index[id], r) {
				return fmt.Errorf("%s: receiver reference %q must select a Receiver in the same group or global scope", field, id)
			}
		}
	}
	return nil
}

// receiverInScope checks a local receiver reference against the signal scope.
func receiverInScope(receiver, signal Resource) bool {
	return receiver.Kind == Receiver && (receiver.Group == "global" || receiver.Group == signal.Group)
}

// ordered returns a stable dependency-ordered copy of the desired resources.
func (m Manifest) ordered() []Resource {
	resources := slices.Clone(m.Resources)
	slices.SortStableFunc(resources, func(a, b Resource) int {
		return cmp.Compare(rank(a.Kind), rank(b.Kind))
	})
	return resources
}

// rank orders groups, secrets, receivers and signals by dependency direction.
func rank(kind Kind) int {
	switch kind {
	case Group:
		return 1
	case Secret:
		return 2
	case Receiver:
		return 3
	case Signal:
		return 4
	}
	return 0
}
