// export_test.go exposes to the external tests the provisioning rule and its bounds.
// It also exposes the reader of the dpkg status.

package farmserve

import "github.com/Knatte18/loomyard/internal/farmwire"

var (
	ProvisionPackages     = provisionPackages
	LackingPackages       = lackingPackages
	ReadInstalledPackages = readInstalledPackages
)

// ValidGoVersion reports whether version is a Go release the server keeps a distribution of.
func ValidGoVersion(version string) bool {
	lang, _ := languageOf(farmwire.LanguageGo)
	return lang.validVersion(version)
}
