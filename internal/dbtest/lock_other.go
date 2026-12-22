//go:build !unix

package dbtest

import "testing"

// lockNode does nothing here, so run the tests of rqlite one package at a time with -p 1.
func lockNode(*testing.T) {}
