// provision.go declares the messages by which a caller brings the farm to the toolchain and OS packages its runs need.

package farmwire

// Provision names what the caller's runs need on the farm.
// The caller sends it once per connection, after the candidates.
type Provision struct {
	// Toolchain is the caller's toolchain; an empty version asks for none, and runs then use the farm's own.
	Toolchain Toolchain `json:"toolchain"`
	// SendsToolchain says the caller's toolchain distribution follows.
	// It travels as a tar stream of FrameToolchainData frames ended by FrameToolchainEnd.
	// The caller sends it when the farm's Hello lacks Toolchain.
	SendsToolchain bool `json:"sends_toolchain"`
	// ExtraToolchains are the caller's toolchains of other languages, which its runs need on PATH beside Toolchain.
	ExtraToolchains []Toolchain `json:"extra_toolchains"`
	// SendsExtraToolchains are those of ExtraToolchains whose distributions follow Toolchain's, in this order.
	// Each travels as Toolchain's does, ended by a FrameToolchainEnd of its own.
	// The caller sends those the farm's Hello lacks.
	SendsExtraToolchains []Toolchain `json:"sends_extra_toolchains"`
	// Packages are the OS packages a tier run of the caller's hub needs.
	Packages []string `json:"packages"`
}

// ProvisionState is the farm's answer to a Provision, or to a caller of another build.
// It says whether the caller's runs may be granted.
type ProvisionState struct {
	// Ready says the farm holds what the Provision named, so it grants the caller's leases.
	Ready bool `json:"ready"`
	// Installed are the packages the farm installed for the Provision.
	Installed []string `json:"installed"`
	// Down says why the farm takes no run of the caller, with the way forward; empty when it is ready.
	Down string `json:"down"`
}
