// provision.go declares the messages by which a caller brings the farm to the Go version and OS packages its runs need.

package farmwire

// Provision names what the caller's runs need on the farm.
// The caller sends it once per connection, after the candidates.
type Provision struct {
	// GoVersion is the caller's `go env GOVERSION`; empty asks for none, and runs then use the farm's own go.
	GoVersion string `json:"go_version"`
	// SendsGo says the caller's Go distribution follows as the tar stream of FrameGoData frames, ended by FrameGoEnd.
	// The caller sends it when the farm's Hello lacks GoVersion.
	SendsGo bool `json:"sends_go"`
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
