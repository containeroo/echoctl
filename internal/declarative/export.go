package declarative

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/containeroo/echo/pkg/protocol"
	"github.com/containeroo/echoctl/internal/management"
)

// inventory contains only the public API's read-only resource metadata.
type inventory struct {
	// Version selects the inventory format.
	Version int `json:"version"`
	// Kind distinguishes inventories from actionable manifests.
	Kind string `json:"kind"`
	// Groups contains the visible group inventories.
	Groups []groupInventory `json:"groups"`
	// Global contains optional administrator-visible resource metadata.
	Global *scopeInventory `json:"global,omitempty"`
}

// groupInventory combines a group's metadata with its scoped resources.
type groupInventory struct {
	// Group contains the public group response.
	Group json.RawMessage `json:"group"`
	// scopeInventory contains its signals, receivers and secret metadata.
	scopeInventory
}

// scopeInventory holds the server's metadata-only collection responses.
type scopeInventory struct {
	// Signals contains scoped signal metadata.
	Signals []json.RawMessage `json:"signals,omitempty"`
	// Receivers contains scoped receiver metadata, including visible globals in group scopes.
	Receivers []json.RawMessage `json:"receivers"`
	// Secrets contains named credential metadata, never secret values.
	Secrets []json.RawMessage `json:"secrets"`
}

// Export reads a selected group's or all visible groups' metadata without making mutations.
func Export(ctx context.Context, api *management.Client, group string, global bool, output io.Writer) error {
	groups, err := exportGroups(ctx, api, group)
	if err != nil {
		return err
	}

	result := inventory{
		Version: 1,
		Kind:    "Inventory",
		Groups:  make([]groupInventory, 0, len(groups)),
	}

	for _, raw := range groups {
		var info metadata
		if json.Unmarshal(raw, &info) != nil || !protocol.ValidRunID(info.ID) {
			return errors.New("invalid group inventory identity")
		}

		scope, err := readInventory(ctx, api, info.ID)
		if err != nil {
			return err
		}

		groupMetadata, err := projectMetadata(raw, Group)
		if err != nil {
			return err
		}

		result.Groups = append(result.Groups, groupInventory{
			Group:          groupMetadata,
			scopeInventory: scope,
		})
	}

	if global {
		scope, err := readInventory(ctx, api, "global")
		if err != nil {
			return err
		}

		result.Global = &scope
	}

	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")

	return encoder.Encode(result)
}

// exportGroups selects one immutable group or all groups visible to the supplied API token.
func exportGroups(ctx context.Context, api *management.Client, group string) ([]json.RawMessage, error) {
	if group == "" {
		var groups []json.RawMessage
		err := api.Get(ctx, "/groups", &groups)
		return groups, err
	}

	if !protocol.ValidRunID(group) {
		return nil, errors.New("group requires an immutable lowercase UUID")
	}

	var raw json.RawMessage

	if err := api.Get(ctx, "/groups/"+group, &raw); err != nil {
		return nil, err
	}

	var remote metadata
	if json.Unmarshal(raw, &remote) != nil || remote.ID != group {
		return nil, errors.New("group inventory identity does not match")
	}

	return []json.RawMessage{raw}, nil
}

// readInventory collects public metadata for one authorized group or global scope.
func readInventory(ctx context.Context, api *management.Client, scope string) (scopeInventory, error) {
	var result scopeInventory
	var err error

	if scope != "global" {
		result.Signals, err = readMetadata(ctx, api, Signal, scope)
		if err != nil {
			return scopeInventory{}, err
		}
	}

	result.Receivers, err = readMetadata(ctx, api, Receiver, scope)
	if err != nil {
		return scopeInventory{}, err
	}

	result.Secrets, err = readMetadata(ctx, api, Secret, scope)
	if err != nil {
		return scopeInventory{}, err
	}

	return result, nil
}

// readMetadata fetches a resource collection and projects each entry onto its public metadata.
func readMetadata(ctx context.Context, api *management.Client, kind Kind, scope string) ([]json.RawMessage, error) {
	var rows []json.RawMessage

	if err := api.Get(ctx, collection(kind, scope), &rows); err != nil {
		return nil, err
	}

	for i, raw := range rows {
		projected, err := projectMetadata(raw, kind)
		if err != nil {
			return nil, err
		}

		rows[i] = projected
	}

	return rows, nil
}

// projectMetadata excludes undocumented or future write-only fields from inventory output.
func projectMetadata(raw json.RawMessage, kind Kind) (json.RawMessage, error) {
	var values map[string]json.RawMessage
	if json.Unmarshal(raw, &values) != nil || values == nil {
		return nil, errors.New("invalid inventory resource")
	}

	fields := "managed id"

	switch kind {
	case Group:
		fields += " slug name role"
	case Secret:
		fields = "managed name source used_by"
	case Receiver:
		fields += " slug group_id global name description kind icon skip_missing skip_restored"
	case Signal:
		fields += " group_id title description labels ping_alias ping_path " +
			"permanent_ping_path every cron timezone grace_period max_runtime " +
			"runtime_warning heartbeat_timeout progress_timeout slow_count " +
			"failure_messages success_summaries last_ping status pause_mode " +
			"pause_until secure receiver_ids disabled_receiver_ids"
	}
	projected := make(map[string]json.RawMessage)

	for field := range strings.FieldsSeq(fields) {
		if value, ok := values[field]; ok {
			projected[field] = value
		}
	}

	return json.Marshal(projected)
}
