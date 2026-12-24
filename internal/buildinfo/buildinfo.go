// buildinfo.go declares the ldflags-stamped build-channel variable and the exact-match accessors that read it.

package buildinfo

const (
	// ChannelProduction is the Channel value of a `tools/deploy` production-route build.
	ChannelProduction = "production"
	// ChannelDev is the Channel value of a `tools/deploy -dev` build.
	ChannelDev = "dev"
)

// Channel is the build channel, stamped through the linker's -X flag:
// ChannelDev under `tools/deploy -dev`, and ChannelProduction on the production route of `tools/deploy`.
// An unstamped binary leaves it empty: a plain `go build`, a `go install` or a `go test` binary.
// Empty is neither dev nor production.
var Channel string

// IsDev reports whether Channel is exactly ChannelDev.
func IsDev() bool {
	return Channel == ChannelDev
}

// IsProduction reports whether Channel is exactly ChannelProduction.
func IsProduction() bool {
	return Channel == ChannelProduction
}
