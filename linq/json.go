package linq

import (
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"reflect"
)

// A field with the tag db:",json" (or IsJSON) is stored as JSON in one column. It can
// hold a struct, a map, a slice, or a pointer to one, and encoding/json reads and
// writes it. A nil pointer is a NULL.

// jsonValue is what a JSON field sends to the driver.
type jsonValue struct{ value any }

// Value implements driver.Valuer. The driver gets text, which both PostgreSQL
// (jsonb) and MySQL (json) take.
func (encoded jsonValue) Value() (driver.Value, error) {
	text, isNull, err := jsonText(encoded.value)
	if err != nil || isNull {
		return nil, err
	}

	return text, nil
}

// jsonText encodes a value, or says that it is a nil pointer, which is a NULL.
func jsonText(value any) (text string, isNull bool, err error) {
	if reflected := reflect.ValueOf(value); !reflected.IsValid() || (reflected.Kind() == reflect.Pointer && reflected.IsNil()) {
		return "", true, nil
	}

	encoded, err := json.Marshal(value)
	if err != nil {
		return "", false, fmt.Errorf("linq: a JSON field can't be encoded: %w", err)
	}

	return string(encoded), false, nil
}

// jsonReader scans a JSON column into a field.
type jsonReader struct{ target reflect.Value }

// Scan implements sql.Scanner.
func (reader *jsonReader) Scan(source any) error {
	if source == nil {
		reader.target.SetZero()
		return nil
	}

	var encoded []byte

	switch source := source.(type) {
	case []byte:
		encoded = source
	case string:
		encoded = []byte(source)
	default:
		return fmt.Errorf("linq: a JSON column gave a %T, not text", source)
	}

	decoded := reflect.New(reader.target.Type())
	if err := json.Unmarshal(encoded, decoded.Interface()); err != nil {
		return fmt.Errorf("linq: a JSON column can't be read into %s: %w", reader.target.Type(), err)
	}

	reader.target.Set(decoded.Elem())

	return nil
}

// argument is the value of a field to send to the driver.
func (field FieldMap) argument(value any) any {
	if field.JSON {
		return jsonValue{value}
	}

	return value
}

// destination is what the driver scans a column of the field into.
func (field FieldMap) destination(pointer any) any {
	if field.JSON {
		return &jsonReader{target: reflect.ValueOf(pointer).Elem()}
	}

	return pointer
}

// snapshotOf is what the Session remembers of a field to see if it changed. A
// JSON field is remembered as its text, because the value can change inside a
// map or a slice that a copy would share.
func (field FieldMap) snapshotOf(value reflect.Value) any {
	if field.JSON {
		text, isNull, _ := jsonText(value.Interface())
		if isNull {
			return nil
		}

		return text
	}

	return copyOf(value)
}

// changed tells whether a field is different from what the Session remembers.
func (field FieldMap) changed(value reflect.Value, remembered any) bool {
	if field.JSON {
		return field.snapshotOf(value) != remembered
	}

	return !reflect.DeepEqual(value.Interface(), remembered)
}

// restore puts what the Session remembers of a field into the field.
func (field FieldMap) restore(target reflect.Value, remembered any) {
	if !field.JSON {
		if value := reflect.ValueOf(remembered); value.IsValid() {
			target.Set(value)
		}

		return
	}

	if text, isText := remembered.(string); isText {
		decoded := reflect.New(target.Type())
		if json.Unmarshal([]byte(text), decoded.Interface()) == nil {
			target.Set(decoded.Elem())
		}
	}
}
