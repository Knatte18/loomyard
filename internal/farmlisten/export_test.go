// export_test.go exposes to the external tests the rules that send a farm a toolchain distribution.
// It also exposes the stream the farm is sent and the parser of the toolchain listing.

package farmlisten

var (
	SendsToolchain     = sendsToolchain
	WriteToolchainRoot = writeToolchainRoot
	DotnetRoot         = dotnetRoot
)
