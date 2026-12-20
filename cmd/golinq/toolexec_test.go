package main

import (
	"reflect"
	"testing"
)

func TestReplaceFilesSwapsOnlyTheFilesTheOverlayKnows(t *testing.T) {
	// arrange
	replacements := map[string]string{"/module/a.go": "/work/0/a.go"}

	// act
	replaced := replaceFiles([]string{"-mode", "set", "/module/a.go", "/module/b.go"}, replacements)

	// assert
	want := []string{"-mode", "set", "/work/0/a.go", "/module/b.go"}
	if !reflect.DeepEqual(replaced, want) {
		t.Errorf("got %v, want %v", replaced, want)
	}
}

func TestMarkedVersionAddsTheIdToAReleaseToolVersion(t *testing.T) {
	// act
	marked := markedVersion("cover version go1.27.5\n", "abc")

	// assert
	if want := "cover version go1.27.5 golinq=abc\n"; marked != want {
		t.Errorf("got %q, want %q", marked, want)
	}
}

func TestMarkedVersionKeepsTheVersionOfADevelopmentToolchain(t *testing.T) {
	// arrange
	version := "cover version devel go1.28-abc buildID=x/y/z/w\n"

	// act
	marked := markedVersion(version, "abc")

	// assert
	if marked != version {
		t.Errorf("got %q, want it unchanged", marked)
	}
}
