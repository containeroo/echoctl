package declarative

import (
	"encoding/json"
	"errors"
	"fmt"
)

// fieldType describes the expected JSON-compatible shape of a manifest field.
type fieldType uint8

const (
	// stringField accepts text.
	stringField fieldType = iota + 1
	// boolField accepts a boolean.
	boolField
	// listField accepts a list of strings.
	listField
	// objectField accepts a string-keyed object.
	objectField
	// intField accepts an integer.
	intField
)

// fieldSchema names every accepted field and its expected type.
type fieldSchema map[string]fieldType

// checkFields rejects unknown fields, incompatible types and non-JSON values.
func checkFields(spec map[string]any, schema fieldSchema) error {
	for field, value := range spec {
		expected, ok := schema[field]
		if !ok {
			return errors.New("unknown spec field")
		}

		if !expected.matches(value) {
			return fmt.Errorf("invalid type for %s", field)
		}
	}

	if _, err := json.Marshal(spec); err != nil {
		return errors.New("spec must contain JSON-compatible values")
	}

	return nil
}

// matches checks the shape of a single decoded manifest value.
func (f fieldType) matches(value any) bool {
	switch f {
	case stringField:
		_, ok := value.(string)
		return ok
	case boolField:
		_, ok := value.(bool)
		return ok
	case listField:
		return stringList(value) != nil
	case objectField:
		_, ok := value.(map[string]any)
		return ok
	case intField:
		_, ok := value.(int)
		return ok
	default:
		return false
	}
}
