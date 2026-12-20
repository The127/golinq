package linq

import (
	"fmt"
	"reflect"
)

// binaryUUIDDialect is a dialect that stores a UUID in 16 bytes, like MySQL's
// binary(16), and not in a type of its own like PostgreSQL's uuid. A database
// driver would send a UUID type as text, which doesn't fit, so linq sends and
// reads the bytes itself.
type binaryUUIDDialect interface {
	BinaryUUIDs() bool
}

// isUUIDType tells whether a Go type is a UUID: an array of 16 bytes, like
// uuid.UUID of github.com/google/uuid.
func isUUIDType(goType reflect.Type) bool {
	return goType.Kind() == reflect.Array && goType.Len() == 16 && goType.Elem().Kind() == reflect.Uint8
}

func usesBinaryUUIDs(dialect Dialect) bool {
	binary, isBinary := dialect.(binaryUUIDDialect)

	return isBinary && binary.BinaryUUIDs()
}

// argumentFor returns the value to send to the driver. A UUID becomes its 16 bytes on a dialect that stores them.
func argumentFor(dialect Dialect, value any) any {
	if !usesBinaryUUIDs(dialect) || value == nil {
		return value
	}

	reflected := reflect.ValueOf(value)
	if reflected.Kind() == reflect.Pointer && !reflected.IsNil() {
		reflected = reflected.Elem()
	} else if reflected.Kind() == reflect.Pointer {
		return nil
	}

	if !isUUIDType(reflected.Type()) {
		return value
	}

	bytes := make([]byte, 16)
	reflect.Copy(reflect.ValueOf(bytes), reflected)

	return bytes
}

func argumentsFor(dialect Dialect, values []any) []any {
	if !usesBinaryUUIDs(dialect) {
		return values
	}

	converted := make([]any, len(values))
	for index, value := range values {
		converted[index] = argumentFor(dialect, value)
	}

	return converted
}

// destinationFor returns what the driver scans a column into. For a UUID on a
// dialect that stores the bytes, it is a reader that fills the field.
func destinationFor(dialect Dialect, pointer any) any {
	if !usesBinaryUUIDs(dialect) {
		return pointer
	}

	target := reflect.ValueOf(pointer).Elem()

	switch {
	case isUUIDType(target.Type()):
		return &uuidBytes{target: target}
	case target.Kind() == reflect.Pointer && isUUIDType(target.Type().Elem()):
		return &uuidBytes{target: target}
	}

	return pointer
}

func destinationsFor(dialect Dialect, pointers []any) []any {
	if !usesBinaryUUIDs(dialect) {
		return pointers
	}

	converted := make([]any, len(pointers))
	for index, pointer := range pointers {
		converted[index] = destinationFor(dialect, pointer)
	}

	return converted
}

// uuidBytes scans 16 bytes into a UUID field, or into a pointer to one, where NULL gives nil.
type uuidBytes struct{ target reflect.Value }

// Scan implements sql.Scanner.
func (reader *uuidBytes) Scan(source any) error {
	isPointer := reader.target.Kind() == reflect.Pointer

	if source == nil {
		if !isPointer {
			return fmt.Errorf("linq: a NULL can't be read into the %s", reader.target.Type())
		}

		reader.target.SetZero()

		return nil
	}

	bytes, isBytes := source.([]byte)
	if !isBytes || len(bytes) != 16 {
		return fmt.Errorf("linq: a UUID is 16 bytes, not %v", source)
	}

	uuid := reader.target
	if isPointer {
		uuid = reflect.New(reader.target.Type().Elem())
		reader.target.Set(uuid)
		uuid = uuid.Elem()
	}

	reflect.Copy(uuid, reflect.ValueOf(bytes))

	return nil
}
