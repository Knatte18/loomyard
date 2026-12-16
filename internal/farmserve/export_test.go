// export_test.go exposes to the external tests the provisioning rule and its bounds.
// It also exposes the reader of the dpkg status, and how a runner's start falls back between user namespaces.

package farmserve

import "github.com/Knatte18/loomyard/internal/farmwire"

var (
	ProvisionPackages     = provisionPackages
	LackingPackages       = lackingPackages
	ReadInstalledPackages = readInstalledPackages
	MissingPackages       = missingPackages
)

// StorePairing stores pairing in the install directory installDir, as a server that joined it does.
var StorePairing = storePairing

// StartInNamespaces calls start as a runner's launch does.
// It starts in a user namespace of its own first, and on a refusal in the server's.
func StartInNamespaces(start func(nested bool) error) error { return launch{}.startInNamespaces(start) }

// ValidGoVersion reports whether version is a Go release the server keeps a distribution of.
func ValidGoVersion(version string) bool {
	lang, _ := languageOf(farmwire.LanguageGo)
	return lang.validVersion(version)
}
