package declarative

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/containeroo/echo/pkg/protocol"
)

var (
	// errStateMismatch indicates that state version or deployment URL does not match.
	errStateMismatch = errors.New("state version or deployment URL does not match")

	// errInvalidState indicates that invalid state file.
	errInvalidState = errors.New("invalid state file")

	// errInvalidStateIdentity indicates that invalid or duplicate state identity.
	errInvalidStateIdentity = errors.New("invalid or duplicate state identity")

	// errInvalidPrunedIdentity indicates that invalid pruned state identity.
	errInvalidPrunedIdentity = errors.New("invalid pruned state identity")

	// errStateTooLarge indicates that state exceeds size limit.
	errStateTooLarge = errors.New("state exceeds size limit; use a separate state file for new resources")
)

// state associates locally created resource keys with their remote identities, never credentials.
type state struct {
	// Version selects the state file format.
	Version int `json:"version"`
	// Base binds identities to a single deployment URL.
	Base string `json:"base"`
	// Entries records created resources and unresolved creation attempts.
	Entries map[string]entry `json:"entries"`
	// Pruned records completed explicit deletions so reapplying a manifest is safe.
	Pruned map[string]entry `json:"pruned,omitempty"`
}

// entry identifies one resource created by this state file.
type entry struct {
	// Kind is the resource type.
	Kind Kind `json:"kind"`
	// Group is the resolved immutable group UUID or global scope.
	Group string `json:"group,omitempty"`
	// ID is the returned immutable UUID or secret name.
	ID string `json:"id,omitempty"`
	// Pending marks a create whose outcome is not yet durably recorded.
	Pending bool `json:"pending,omitempty"`
	// Deleting journals a deletion whose outcome may be uncertain.
	Deleting bool `json:"deleting,omitempty"`
}

// readState loads and validates the state file or initializes an empty in-memory state.
func readState(filename, base string) (state, error) {
	file, err := os.Open(filename)
	if errors.Is(err, os.ErrNotExist) {
		return state{
			Version: 1,
			Base:    base,
			Entries: make(map[string]entry),
			Pruned:  make(map[string]entry),
		}, nil
	}
	if err != nil {
		return state{}, fmt.Errorf("open state: %w", err)
	}
	defer file.Close() // nolint:errcheck

	data, err := io.ReadAll(io.LimitReader(file, maxManifestBytes+1))
	if err != nil || len(data) > maxManifestBytes {
		return state{}, errors.New("cannot read state or state exceeds size limit")
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()

	var stored state

	if err := decoder.Decode(&stored); err != nil {
		return state{}, errInvalidState
	}

	if err := decoder.Decode(new(any)); err != io.EOF {
		return state{}, errors.New("invalid state file trailing data")
	}

	if !stored.matchesDeployment(base) {
		return state{}, errStateMismatch
	}

	if stored.Pruned == nil {
		stored.Pruned = make(map[string]entry)
	}

	if err := stored.validate(); err != nil {
		return state{}, err
	}

	return stored, nil
}

// matchesDeployment checks the state format and its bound deployment.
func (s state) matchesDeployment(base string) bool {
	return s.Version == 1 && s.Base == base && s.Entries != nil
}

// validate rejects corrupt, duplicated or uncertain identities before any reconciliation.
func (s state) validate() error {
	seen := make(map[entry]bool)
	for key, resource := range s.Entries {
		identity := resource
		identity.Deleting = false
		if !validStateEntry(key, resource) || seen[identity] {
			return errInvalidStateIdentity
		}

		if resource.Pending {
			return fmt.Errorf("state contains an unresolved creation for %s; inspect Echo before recovering the state", key)
		}

		seen[identity] = true
	}

	for key, resource := range s.Pruned {
		if !s.validPrunedEntry(key, resource) {
			return errInvalidPrunedIdentity
		}
	}

	return nil
}

// validStateEntry checks the local key and its recorded resource address.
func validStateEntry(key string, resource entry) bool {
	return isManifestKey(key) && resource.valid()
}

// validPrunedEntry requires a completed deletion with no active state entry at the same key.
func (s state) validPrunedEntry(key string, resource entry) bool {
	return validStateEntry(key, resource) && !resource.Pending && !resource.Deleting && s.Entries[key].Kind == ""
}

// valid checks a stored immutable resource address independently of its local key.
func (e entry) valid() bool {
	if rank(e.Kind) == 0 || !validResolvedScope(e.Kind, e.Group) {
		return false
	}

	if e.Pending && e.Deleting {
		return false
	}
	if e.Pending {
		return e.ID == ""
	}

	if e.Kind == Secret {
		return validKey(e.ID)
	}

	return protocol.ValidRunID(e.ID)
}

// validResolvedScope accepts only concrete group addresses in persisted state.
func validResolvedScope(kind Kind, group string) bool {
	if kind == Group {
		return group == ""
	}

	if group == "global" {
		return kind == Secret || kind == Receiver
	}

	return protocol.ValidRunID(group)
}

// saveState atomically replaces the state file with a private, synced copy.
func saveState(filename string, stored state) error {
	data, err := encodeState(stored)
	if err != nil {
		return err
	}

	dir := filepath.Dir(filename)

	file, err := os.CreateTemp(dir, ".echoctl-state-*")
	if err != nil {
		return fmt.Errorf("create state: %w", err)
	}
	defer os.Remove(file.Name()) // nolint:errcheck
	defer file.Close()           // nolint:errcheck

	if _, err := file.Write(data); err != nil {
		return err
	}

	if err := file.Sync(); err != nil {
		return err
	}

	if err := file.Close(); err != nil {
		return err
	}

	if err := os.Rename(file.Name(), filename); err != nil {
		return err
	}

	// Sync the directory so the pending-create marker survives an interrupted process or host.
	parent, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer parent.Close() // nolint:errcheck

	return parent.Sync()
}

// encodeState ensures every successfully written state can also be read.
func encodeState(stored state) ([]byte, error) {
	var data bytes.Buffer
	encoder := json.NewEncoder(&data)
	encoder.SetIndent("", "  ")

	if err := encoder.Encode(stored); err != nil {
		return nil, err
	}

	if data.Len() > maxManifestBytes {
		return nil, errStateTooLarge
	}
	return data.Bytes(), nil
}

// lockState prevents two local apply operations from modifying the same state concurrently.
func lockState(filename string) (func(), error) {
	lock := filename + ".lock"

	if err := os.Mkdir(lock, 0o700); err != nil {
		return nil, fmt.Errorf("lock state (another apply may be running): %w", err)
	}

	return func() { _ = os.Remove(lock) }, nil
}
