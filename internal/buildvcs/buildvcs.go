// buildvcs.go reads the VCS stamp the Go toolchain embeds in a lym binary.

package buildvcs

import (
	"debug/buildinfo"
	"fmt"
	"runtime/debug"
	"time"
)

// shortRevisionLength is how many leading characters of a revision a commit message and a log line carry.
const shortRevisionLength = 12

// stampImportPath is this package's import path, which a linker -X flag names a variable under.
const stampImportPath = "github.com/Knatte18/loomyard/internal/buildvcs"

// stampedRevision and stampedModified hold the identity of a build whose source carries no VCS data.
// Only the linker sets them, through -X.
var (
	stampedRevision string
	stampedModified string
)

// StampFlags returns the go build flags that make the built binary report id's revision and modified flag.
// They turn the toolchain's own VCS stamping off, and an id with an empty revision stamps nothing in its place.
func StampFlags(id Identity) []string {
	flags := []string{"-buildvcs=false"}
	if id.Revision == "" {
		return flags
	}
	return append(flags, fmt.Sprintf("-ldflags=-X %s.stampedRevision=%s -X %s.stampedModified=%t",
		stampImportPath, id.Revision, stampImportPath, id.Modified))
}

// Identity is the VCS stamp of a lym build.
// An empty Revision means the binary carries no VCS stamp, which makes the identity unknown.
// A zero Time means the build recorded no parseable commit time.
type Identity struct {
	Revision string    `json:"vcs_revision"`
	Modified bool      `json:"vcs_modified"`
	Time     time.Time `json:"vcs_time"`
}

// Clean reports a stamped, unmodified build: a non-empty Revision with Modified false.
func (id Identity) Clean() bool {
	return id.Revision != "" && !id.Modified
}

// Label renders the identity for a commit message and a log line:
// the first shortRevisionLength characters of the revision, or `unknown` when it is empty;
// a `-modified` suffix marks a modified build.
func (id Identity) Label() string {
	label := "unknown"
	if id.Revision != "" {
		label = id.Revision
		if len(label) > shortRevisionLength {
			label = label[:shortRevisionLength]
		}
	}
	if id.Modified {
		label += "-modified"
	}
	return label
}

// Running reads the running binary's VCS stamp, and returns the zero value when build info is unavailable.
// A binary built with no VCS data reports the identity linked into it, if any.
func Running() Identity {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return Identity{}
	}
	return identityOf(info.Settings, Identity{Revision: stampedRevision, Modified: stampedModified == "true"})
}

// OfFile reads the VCS stamp of the Go binary at path.
// A file that is not a Go binary returns the read error.
func OfFile(path string) (Identity, error) {
	info, err := buildinfo.ReadFile(path)
	if err != nil {
		return Identity{}, fmt.Errorf("buildvcs: read build info of %q: %w", path, err)
	}
	// A linked identity of another binary cannot be read from its build info.
	return identityOf(info.Settings, Identity{}), nil
}

// identityOf maps the vcs.revision, vcs.modified and vcs.time build settings onto an Identity;
// it ignores every other key.
// Settings that hold no vcs.revision yield stamped.
// A vcs.time that is not RFC 3339 leaves Time zero.
func identityOf(settings []debug.BuildSetting, stamped Identity) Identity {
	var id Identity
	for _, s := range settings {
		switch s.Key {
		case "vcs.revision":
			id.Revision = s.Value
		case "vcs.modified":
			id.Modified = s.Value == "true"
		case "vcs.time":
			if parsed, err := time.Parse(time.RFC3339, s.Value); err == nil {
				id.Time = parsed
			}
		}
	}
	if id.Revision == "" {
		return stamped
	}
	return id
}
