// dependency.go declares the language of a farm run, its toolchains, and the dependencies a run may need.

package farmwire

// Language names the programming language of a hub's runs: a row of the language table that owns a farm block.
// It decides the toolchain a farm provisions, the dependency cache it keeps and the environment its runs get.
type Language string

// LanguageGo is Go's farm language, the only language with a version list of its own in a farm's first message.
const LanguageGo Language = "go"

// Toolchain is one version of a language's toolchain.
type Toolchain struct {
	Language Language `json:"language"`
	// Version is the version the toolchain's own command prints: `go env GOVERSION` or `dotnet --version`.
	// Empty names no version,
	// and a run then uses the toolchain on the farm server's PATH.
	Version string `json:"version"`
	// Digest names the content of the toolchain's distribution, as DistributionDigest gives it.
	// It is empty for a toolchain known by its version alone.
	Digest string `json:"digest,omitempty"`
}

// Dependency is one version of a library a run's builds may need from the farm's dependency cache:
// a Go module, a NuGet package, a Python package, an npm package or a Rust crate.
type Dependency struct {
	Name string `json:"name"`
	// Version is the dependency's version.
	// A Python package's is the version and the CPython tag its wheels fit, as `<version>/<tag>`.
	// An npm package's is the version and its tarball's SHA-512 in hex, as `<version>/<digest>`.
	Version string `json:"version"`
	// MetadataOnly says the run needs the version's metadata alone, as a go.sum line of a Go module's go.mod names it.
	MetadataOnly bool `json:"metadata_only"`
	// Language is the language whose dependency cache holds the dependency; empty for the language of the run that names it.
	Language Language `json:"language,omitempty"`
}

// LanguageIn returns the language of the dependency within a run of the language run: its own, or run when it names none.
func (d Dependency) LanguageIn(run Language) Language {
	if d.Language == "" {
		return run
	}
	return d.Language
}
