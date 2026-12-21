// Package declarative plans and reconciles explicitly selected API-managed resources.
package declarative

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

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
	// Group is a group UUID, @group-key, or global for receivers and secrets.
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
	return validKey(key) && !seen[key] && index[key].Key == ""
}

// validKey accepts bounded lowercase names suitable for state keys and secret paths.
func validKey(key string) bool {
	return len(key) >= 1 && len(key) <= 64 &&
		ascii.All(key, ascii.IsLowerAlphanumeric[byte], "_-")
}

// validateScope checks group syntax before resolving references against the manifest.
func (r Resource) validateScope() error {
	if r.Kind == Group {
		if r.Group != "" {
			return errors.New("group must be omitted for a Group resource")
		}
		return nil
	}

	if r.Group == "global" {
		if r.Kind == Signal {
			return errors.New(`invalid group "global": signals require a group UUID or an "@group-key" reference`)
		}
		return nil
	}

	if protocol.ValidRunID(r.Group) {
		return nil
	}

	if key, ok := strings.CutPrefix(r.Group, "@"); ok && validKey(key) {
		return nil
	}

	return r.invalidScopeError()
}

// invalidScopeError suggests the missing prefix only for syntactically valid keys.
func (r Resource) invalidScopeError() error {
	if validKey(r.Group) {
		return fmt.Errorf("invalid group %q: expected a group UUID or a manifest reference such as %q", r.Group, "@"+r.Group)
	}

	expected := `a lowercase group UUID or an "@group-key" reference`
	if r.Kind == Receiver || r.Kind == Secret {
		expected = `a lowercase group UUID, an "@group-key" reference or "global"`
	}

	if r.Group == "" {
		return fmt.Errorf("missing group: expected %s", expected)
	}

	return fmt.Errorf("invalid group %.64q: expected %s", r.Group, expected)
}

// validateReferences checks group and receiver dependencies before contacting Echo.
func (r Resource) validateReferences(index map[string]Resource) error {
	if strings.HasPrefix(r.Group, "@") && index[r.Group[1:]].Kind != Group {
		return errors.New("group reference must select a desired Group")
	}

	if r.Kind != Signal {
		return nil
	}

	for _, field := range []string{"receiver_ids", "disabled_receiver_ids"} {
		for _, id := range stringList(r.Spec[field]) {
			if protocol.ValidRunID(id) {
				continue
			}

			if !validReceiverReference(id, index, r) {
				return errors.New("receiver reference must select a desired Receiver in the same group or global scope")
			}
		}
	}
	return nil
}

// validReceiverReference checks that a symbolic receiver reference selects an in-scope resource.
func validReceiverReference(id string, index map[string]Resource, signal Resource) bool {
	key, ok := strings.CutPrefix(id, "@")
	return ok && receiverInScope(index[key], signal)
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
