// Package version holds build identification for easy-fdroid-repo.
package version

const (
	// Name is the application name.
	Name = "easy-fdroid-repo"
)

// Version is the semantic version of the application. Override at build
// time with -ldflags "-X github.com/zeront4e/easy-fdroid-repo/internal/version.Version=..."
// (must be a variable, not a const, for -X to apply).
var Version = "1.0.1"
