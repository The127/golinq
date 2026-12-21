package main

import "runtime/debug"

// version is set by the release build with -ldflags "-X main.version=...".
var version = ""

// buildVersion is the version of a release, or the one that go install put in the
// binary, or "dev" for a build from a checkout.
func buildVersion() string {
	if version != "" {
		return version
	}

	if info, hasInfo := debug.ReadBuildInfo(); hasInfo && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}

	return "dev"
}
