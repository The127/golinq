package linq_test

import (
	"maps"
	"strings"
	"testing"

	"github.com/The127/golinq/linq"
)

func TestHstoreIsWrittenAsHstoreText(t *testing.T) {
	// arrange
	labels := linq.Hstore{"env": "prod"}

	// act
	written, err := labels.Value()

	// assert
	if err != nil || written != `"env"=>"prod"` {
		t.Errorf("got %v (%v)", written, err)
	}
}

func TestHstoreEscapesQuotesAndBackslashes(t *testing.T) {
	// arrange
	labels := linq.Hstore{`a"b`: `c\d`}

	// act
	written, _ := labels.Value()

	// assert
	if written != `"a\"b"=>"c\\d"` {
		t.Errorf("got %v", written)
	}
}

func TestANilHstoreIsNull(t *testing.T) {
	// act
	written, err := linq.Hstore(nil).Value()

	// assert
	if written != nil || err != nil {
		t.Errorf("got %v (%v), want NULL", written, err)
	}
}

func TestAnEmptyHstoreIsNotNull(t *testing.T) {
	// act
	written, _ := linq.Hstore{}.Value()

	// assert
	if written != "" {
		t.Errorf("got %#v, want empty text", written)
	}
}

func TestHstoreReadsWhatItWrites(t *testing.T) {
	for name, labels := range map[string]linq.Hstore{
		"one pair":      {"env": "prod"},
		"two pairs":     {"env": "prod", "team": "core"},
		"specials":      {`a"b`: `c\d`, "x=>y": "a, b"},
		"empty value":   {"k": ""},
		"empty map":     {},
		"unicode":       {"größe": "ä"},
		"spaces":        {"a key": " padded "},
		"the word NULL": {"NULL": "NULL"},
	} {
		t.Run(name, func(t *testing.T) {
			// arrange
			written, _ := labels.Value()

			var read linq.Hstore

			// act
			err := read.Scan(written)

			// assert
			if err != nil || !maps.Equal(read, labels) {
				t.Errorf("got %v (%v) from %v, want %v", read, err, written, labels)
			}
		})
	}
}

func TestHstoreReadsTheTextOfPostgres(t *testing.T) {
	// arrange
	var read linq.Hstore

	// act
	err := read.Scan([]byte(`"a"=>"1", "b"=>"2"`))

	// assert
	if err != nil || !maps.Equal(read, linq.Hstore{"a": "1", "b": "2"}) {
		t.Errorf("got %v (%v)", read, err)
	}
}

func TestHstoreReadsNullAsNil(t *testing.T) {
	// arrange
	read := linq.Hstore{"left": "over"}

	// act
	err := read.Scan(nil)

	// assert
	if err != nil || read != nil {
		t.Errorf("got %v (%v)", read, err)
	}
}

func TestHstoreRefusesWhatItCantRead(t *testing.T) {
	for name, source := range map[string]any{
		"a number":          1,
		"a null value":      `"k"=>NULL`,
		"no arrow":          `"k"`,
		"an open quote":     `"k"=>"v`,
		"no separator":      `"a"=>"1" "b"=>"2"`,
		"a bare word":       `k=>v`,
		"text after a pair": `"a"=>"1",`,
	} {
		t.Run(name, func(t *testing.T) {
			// arrange
			var read linq.Hstore

			// act
			err := read.Scan(source)

			// assert
			if err == nil || !strings.Contains(err.Error(), "hstore") {
				t.Errorf("got %v, want an error that says hstore", err)
			}
		})
	}
}
