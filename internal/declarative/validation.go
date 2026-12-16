package declarative

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode"
	"unicode/utf8"

	"github.com/containeroo/echo/pkg/ascii"
	"github.com/containeroo/echo/pkg/protocol"
)

// validate checks the local shape and resolves only explicitly selected credential fields.
func (r Resource) validate() error {
	if !r.validEnvelope() {
		return errors.New("invalid kind, group or missing spec")
	}

	if !r.validExplicitID() {
		return errors.New("id must be an immutable lowercase UUID")
	}

	if err := r.resolveEnvironment(); err != nil {
		return err
	}

	switch r.Kind {
	case Group:
		return validateGroup(r.Spec)
	case Secret:
		return r.validateSecret()
	case Receiver:
		return validateReceiver(r.Spec)
	case Signal:
		return validateSignal(r.Spec)
	}

	return errors.New("unsupported resource kind")
}

// validEnvelope checks the kind, scope and presence of a specification.
func (r Resource) validEnvelope() bool {
	return rank(r.Kind) != 0 && r.validScope() && r.Spec != nil
}

// validExplicitID accepts an omitted ID, a secret name checked later, or a canonical UUID.
func (r Resource) validExplicitID() bool {
	return r.ID == "" || r.Kind == Secret || protocol.ValidRunID(r.ID)
}

// resolveEnvironment loads credential values without exposing them in diagnostics or state.
func (r Resource) resolveEnvironment() error {
	for field, name := range r.ValueFromEnv {
		if !r.allowedEnvironmentField(field) || name == "" {
			return errors.New("unsupported value_from_env field or empty environment name")
		}

		value, ok := os.LookupEnv(name)
		if !ok || value == "" {
			return errors.New("required credential environment variable is missing or empty")
		}

		if err := setEnvironmentValue(r.Spec, strings.Split(field, "."), value); err != nil {
			return err
		}
	}

	return nil
}

// allowedEnvironmentField limits environment injection to credential-bearing API fields.
func (r Resource) allowedEnvironmentField(field string) bool {
	switch r.Kind {
	case Secret:
		return field == "value"
	case Signal:
		return field == "ping_token"
	case Receiver:
		switch field {
		case "settings.url", "settings.signing_key", "settings.user", "settings.password":
			return true
		}
		return isReceiverMapField(field)
	}
	return false
}

// isReceiverMapField accepts individual entries in receiver header and variable maps.
func isReceiverMapField(field string) bool {
	parts := strings.Split(field, ".")
	if len(parts) != 3 || parts[0] != "settings" || parts[2] == "" {
		return false
	}

	return parts[1] == "headers" || parts[1] == "vars"
}

// setEnvironmentValue rejects conflicts instead of silently overriding literal credentials.
func setEnvironmentValue(spec map[string]any, parts []string, value string) error {
	for _, part := range parts[:len(parts)-1] {
		if spec[part] == nil {
			spec[part] = map[string]any{}
		}

		nested, ok := spec[part].(map[string]any)
		if !ok {
			return errors.New("value_from_env requires an object at each parent field")
		}

		spec = nested
	}

	key := parts[len(parts)-1]
	if _, exists := spec[key]; exists {
		return errors.New("value_from_env conflicts with a literal spec field")
	}

	spec[key] = value

	return nil
}

// validateGroup checks the group API input shape.
func validateGroup(spec map[string]any) error {
	if err := checkFields(spec, fieldSchema{
		"name": stringField,
	}); err != nil {
		return err
	}

	return requireText(spec, "name", 128)
}

// validateSecret checks immutable identity, source and the required write-only value.
func (r Resource) validateSecret() error {
	if err := checkFields(r.Spec, fieldSchema{
		"name":   stringField,
		"source": stringField,
		"value":  stringField,
	}); err != nil {
		return err
	}

	name := text(r.Spec, "name")
	if !validSecretIdentity(name, r.ID) {
		return errors.New("secret requires a valid name matching any explicit id")
	}

	source := text(r.Spec, "source")
	if !validSecretSource(source) {
		return errors.New("secret source must be encrypted, env or file")
	}

	if value := text(r.Spec, "value"); value == "" || len(value) > 8192 {
		return errors.New("secret requires a nonempty value of at most 8192 bytes")
	}

	return nil
}

// validSecretIdentity requires a valid name matching an optional explicit identity.
func validSecretIdentity(name, id string) bool {
	return validKey(name) && (id == "" || id == name)
}

// validSecretSource accepts the secret providers supported by the API.
func validSecretSource(source string) bool {
	switch source {
	case "encrypted", "env", "file":
		return true
	default:
		return false
	}
}

// validateReceiver checks the complete replacement envelope and settings field names.
func validateReceiver(spec map[string]any) error {
	if err := checkFields(spec, fieldSchema{
		"name":             stringField,
		"description":      stringField,
		"kind":             stringField,
		"icon":             stringField,
		"icon_data":        stringField,
		"skip_missing":     boolField,
		"skip_restored":    boolField,
		"keep_signing_key": boolField,
		"settings":         objectField,
	}); err != nil {
		return err
	}

	if err := requireText(spec, "name", 256); err != nil {
		return err
	}

	kind := text(spec, "kind")
	if kind != "webhook" && kind != "email" {
		return errors.New("receiver kind must be webhook or email")
	}

	settings, ok := spec["settings"].(map[string]any)
	if !ok || len(settings) == 0 {
		return errors.New("receiver requires complete settings")
	}

	if err := checkFields(settings, fieldSchema{
		"url":             stringField,
		"method":          stringField,
		"signing_key":     stringField,
		"host":            stringField,
		"user":            stringField,
		"password":        stringField,
		"from":            stringField,
		"tls":             stringField,
		"title":           stringField,
		"body":            stringField,
		"preset":          stringField,
		"to":              listField,
		"headers":         objectField,
		"vars":            objectField,
		"response":        objectField,
		"preset_metadata": objectField,
		"port":            intField,
	}); err != nil {
		return fmt.Errorf("receiver settings: %w", err)
	}

	for _, field := range []string{"headers", "vars"} {
		if err := validateStringMap(settings[field]); err != nil {
			return err
		}
	}

	if kind == "webhook" && text(settings, "url") == "" {
		return errors.New("webhook settings require url")
	}

	if kind == "email" && !completeEmailSettings(settings) {
		return errors.New("email settings require host, from and to")
	}

	return nil
}

// completeEmailSettings checks the required SMTP connection and addressing fields.
func completeEmailSettings(settings map[string]any) bool {
	return text(settings, "host") != "" &&
		text(settings, "from") != "" &&
		len(stringList(settings["to"])) > 0
}

// validateSignal checks the report-independent signal configuration and common schedule constraints.
func validateSignal(spec map[string]any) error {
	if err := checkFields(spec, fieldSchema{
		"title":                 stringField,
		"description":           stringField,
		"ping_alias":            stringField,
		"every":                 stringField,
		"cron":                  stringField,
		"timezone":              stringField,
		"grace_period":          stringField,
		"max_runtime":           stringField,
		"runtime_warning":       stringField,
		"heartbeat_timeout":     stringField,
		"progress_timeout":      stringField,
		"ping_token":            stringField,
		"failure_messages":      boolField,
		"success_summaries":     boolField,
		"start_immediately":     boolField,
		"secure":                boolField,
		"receiver_ids":          listField,
		"disabled_receiver_ids": listField,
		"labels":                objectField,
	}); err != nil {
		return err
	}

	if err := requireText(spec, "title", 256); err != nil {
		return err
	}

	if err := validateSignalMetadata(spec); err != nil {
		return err
	}

	if err := validateSchedule(spec); err != nil {
		return err
	}

	if err := validateDurations(spec); err != nil {
		return err
	}

	if !validSignalToken(spec) {
		return errors.New("ping_token requires secure: true and a valid signal token")
	}

	return validateReceiverLists(spec)
}

// validSignalToken permits an omitted token or a valid token for a secured signal.
func validSignalToken(spec map[string]any) bool {
	token := text(spec, "ping_token")
	return token == "" || (spec["secure"] == true && protocol.ValidatePingToken(token) == nil)
}

// validateSchedule checks interval syntax or the basic five-field cron envelope.
func validateSchedule(spec map[string]any) error {
	every, cron := text(spec, "every"), text(spec, "cron")
	if (every == "") == (cron == "") {
		return errors.New("choose exactly one of every or cron")
	}

	if every != "" {
		duration, err := time.ParseDuration(every)
		if err != nil || duration <= 0 {
			return errors.New("every must be a positive Go duration")
		}

		return nil
	}

	tz := text(spec, "timezone")
	if !validCronEnvelope(cron, tz) {
		return errors.New("cron requires five fields and an IANA timezone")
	}

	if _, err := time.LoadLocation(tz); err != nil {
		return errors.New("unknown cron timezone")
	}

	return nil
}

// validCronEnvelope checks basic cron syntax and requires an explicit timezone.
func validCronEnvelope(cron, timezone string) bool {
	return timezone != "" && timezone != "Local" &&
		len(strings.Fields(cron)) == 5 && !strings.Contains(cron, "=")
}

// validateDurations checks nonnegative monitoring limits and warning precedence.
func validateDurations(spec map[string]any) error {
	limits := make(map[string]time.Duration)
	for _, field := range []string{"grace_period", "max_runtime", "runtime_warning", "heartbeat_timeout", "progress_timeout"} {
		value := text(spec, field)
		if value == "" {
			continue
		}

		duration, err := time.ParseDuration(value)
		if err != nil || duration < 0 {
			return fmt.Errorf("%s must be a nonnegative Go duration", field)
		}

		limits[field] = duration
	}

	if maximum := limits["max_runtime"]; maximum > 0 && limits["runtime_warning"] >= maximum {
		return errors.New("runtime_warning must be below max_runtime")
	}

	return nil
}

// validateReceiverLists rejects duplicates and disabled assignments outside the desired set.
func validateReceiverLists(spec map[string]any) error {
	assigned := make(map[string]bool)
	for _, id := range stringList(spec["receiver_ids"]) {
		if assigned[id] {
			return errors.New("duplicate receiver_ids entry")
		}
		assigned[id] = true
	}

	for _, id := range stringList(spec["disabled_receiver_ids"]) {
		if !assigned[id] {
			return errors.New("disabled_receiver_ids must be a unique subset of receiver_ids")
		}
		assigned[id] = false
	}
	return nil
}

// text extracts a validated optional string value.
func text(spec map[string]any, field string) string {
	value, _ := spec[field].(string)
	return value
}

// requireText checks the length and presence of a required display field.
func requireText(spec map[string]any, field string, maximum int) error {
	value := text(spec, field)
	if strings.TrimSpace(value) == "" || len(value) > maximum {
		return fmt.Errorf("%s must contain 1–%d bytes", field, maximum)
	}

	return nil
}

// stringList converts a decoded YAML list to strings or returns nil for an invalid shape.
func stringList(value any) []string {
	if values, ok := value.([]string); ok {
		return values
	}

	items, ok := value.([]any)
	if !ok {
		return nil
	}

	values := make([]string, 0, len(items))
	for _, item := range items {
		s, ok := item.(string)
		if !ok {
			return nil
		}
		values = append(values, s)
	}

	return values
}

// validateStringMap checks labels, headers and template variables without exposing values.
func validateStringMap(value any) error {
	if value == nil {
		return nil
	}

	fields, ok := value.(map[string]any)
	if !ok {
		return errors.New("expected a string mapping")
	}

	for _, item := range fields {
		if _, ok := item.(string); !ok {
			return errors.New("mapping values must be strings")
		}
	}

	return nil
}

// validateSignalMetadata checks the documented alias and metadata boundaries locally.
func validateSignalMetadata(spec map[string]any) error {
	if alias := text(spec, "ping_alias"); alias != "" && !validAlias(alias) {
		return errors.New("ping_alias requires 1–32 lowercase letters, digits or hyphens, with alphanumeric ends")
	}

	if len(text(spec, "description")) > 2048 {
		return errors.New("description exceeds 2048 bytes")
	}

	if err := validateStringMap(spec["labels"]); err != nil {
		return err
	}

	labels, _ := spec["labels"].(map[string]any)

	if len(labels) > 32 {
		return errors.New("at most 32 labels are allowed")
	}

	for key, value := range labels {
		if !validLabelKey(key) {
			return errors.New("invalid label key")
		}
		label := value.(string)
		if !validLabelValue(label) {
			return errors.New("invalid label value")
		}
	}
	return nil
}

// validAlias checks the alias length, alphabet and alphanumeric boundaries.
func validAlias(alias string) bool {
	if len(alias) == 0 || len(alias) > 32 {
		return false
	}

	if !ascii.IsLowerAlphanumeric(alias[0]) || !ascii.IsLowerAlphanumeric(alias[len(alias)-1]) {
		return false
	}

	return ascii.All(alias, ascii.IsLowerAlphanumeric[byte], "-")
}

// validLabelKey checks the length and ASCII alphabet of a label name.
func validLabelKey(key string) bool {
	return len(key) >= 1 && len(key) <= 64 &&
		ascii.All(key, ascii.IsAlphanumeric[byte], "_.-")
}

// validLabelValue permits bounded text without control characters.
func validLabelValue(value string) bool {
	return utf8.RuneCountInString(value) <= 256 && !strings.ContainsFunc(value, unicode.IsControl)
}
