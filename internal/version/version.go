// Package version holds kalango's version, stamped in at build time.
package version

// version is set by the release build with -ldflags "-X ...version.version=v1.2.3".
var version = "dev"

// String returns the version kalango was built as: v1.2.3, or dev for a local build.
func String() string { return version }
