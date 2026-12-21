package linq

import (
	"database/sql/driver"
	"fmt"
	"sort"
	"strings"
)

// Hstore is a PostgreSQL hstore column: text keys with text values. A field of
// this type needs no tag. Migrations make the column hstore, so the database
// needs the hstore extension (CREATE EXTENSION hstore). A nil map is a NULL.
//
// A NULL value inside the hstore can't be read into the map, so reading one is
// an error.
type Hstore map[string]string

// Value implements driver.Valuer. The driver gets the text form of hstore, like
// "env"=>"prod", which PostgreSQL reads in any column of type hstore.
func (labels Hstore) Value() (driver.Value, error) {
	if labels == nil {
		return nil, nil //nolint:nilnil // a nil map is a NULL, which driver.Value says with nil
	}

	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}

	// Sorted, so the same map is always the same text.
	sort.Strings(keys)

	pairs := make([]string, len(keys))
	for index, key := range keys {
		pairs[index] = hstoreQuote(key) + "=>" + hstoreQuote(labels[key])
	}

	return strings.Join(pairs, ", "), nil
}

func hstoreQuote(text string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(text) + `"`
}

// Scan implements sql.Scanner.
func (labels *Hstore) Scan(source any) error {
	var text string

	switch source := source.(type) {
	case nil:
		*labels = nil
		return nil
	case string:
		text = source
	case []byte:
		text = string(source)
	default:
		return fmt.Errorf("linq: an hstore column gave a %T, not text", source)
	}

	read, err := parseHstore(text)
	if err != nil {
		return err
	}

	*labels = read

	return nil
}

// parseHstore reads the text form that PostgreSQL writes: "a"=>"1", "b"=>"2".
func parseHstore(text string) (Hstore, error) {
	labels := Hstore{}
	position := 0

	for {
		position = skipSpaces(text, position)
		if position == len(text) {
			return labels, nil
		}

		key, next, err := readHstoreText(text, position)
		if err != nil {
			return nil, err
		}

		position = skipSpaces(text, next)
		if !strings.HasPrefix(text[position:], "=>") {
			return nil, fmt.Errorf("linq: the hstore %q has no => after the key %q", text, key)
		}

		position = skipSpaces(text, position+2)
		if strings.HasPrefix(text[position:], "NULL") {
			return nil, fmt.Errorf("linq: the hstore %q has a NULL value for the key %q, which a map can't hold", text, key)
		}

		value, next, err := readHstoreText(text, position)
		if err != nil {
			return nil, err
		}

		labels[key] = value

		position = skipSpaces(text, next)
		if position == len(text) {
			return labels, nil
		}

		if text[position] != ',' {
			return nil, fmt.Errorf("linq: the hstore %q needs a comma after the value %q", text, value)
		}

		position++

		if skipSpaces(text, position) == len(text) {
			return nil, fmt.Errorf("linq: the hstore %q ends with a comma", text)
		}
	}
}

func skipSpaces(text string, position int) int {
	for position < len(text) && text[position] == ' ' {
		position++
	}

	return position
}

// readHstoreText reads one quoted key or value and says where it ends.
func readHstoreText(text string, position int) (read string, end int, err error) {
	if position >= len(text) || text[position] != '"' {
		return "", 0, fmt.Errorf("linq: the hstore %q needs a quoted text at %d", text, position)
	}

	var builder strings.Builder

	for index := position + 1; index < len(text); index++ {
		switch text[index] {
		case '"':
			return builder.String(), index + 1, nil
		case '\\':
			index++
			if index == len(text) {
				return "", 0, fmt.Errorf("linq: the hstore %q ends inside an escape", text)
			}

			builder.WriteByte(text[index])
		default:
			builder.WriteByte(text[index])
		}
	}

	return "", 0, fmt.Errorf("linq: the hstore %q has a quote that never closes", text)
}
