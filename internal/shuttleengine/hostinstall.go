// hostinstall.go declares what an engine tells about its own installation on the machine:
// the programs a confined session must run and the directory of the user's own setup.

package shuttleengine

// HostInstall is one engine's installation on the machine, as far as it exists.
// Its zero value is an engine with nothing installed.
type HostInstall struct {
	// Programs lists the existing paths a session must read and execute: the launcher and its installed releases.
	Programs []string
	// ConfigHome is the directory of the user's own setup of the engine, which holds its login.
	ConfigHome string
	// MarketplaceList is the file that lists the plugin marketplaces the user's setup names.
	// It is empty for an engine with none.
	MarketplaceList string
}
