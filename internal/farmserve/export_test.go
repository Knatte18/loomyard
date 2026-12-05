// export_test.go exposes to the external tests the provisioning rule and its bounds.
// It also exposes the package tool's commands and the reader of the dpkg status.

package farmserve

import (
	"context"

	"github.com/Knatte18/loomyard/internal/farmwire"
)

var (
	ProvisionPackages     = provisionPackages
	PackagesToInstall     = packagesToInstall
	ValidPackageName      = validPackageName
	AptUpdateArgs         = aptUpdateArgs
	AptInstallArgs        = aptInstallArgs
	AptEnv                = aptEnv
	ReadInstalledPackages = readInstalledPackages
)

// ValidGoVersion reports whether version is a Go release the server keeps a distribution of.
func ValidGoVersion(version string) bool {
	lang, _ := languageOf(farmwire.LanguageGo)
	return lang.validVersion(version)
}

// NamesHeldLock reports whether an apt-get answer of stdout and stderr names a held lock, as the installer reads it.
func NamesHeldLock(stdout, stderr string) bool {
	return namesHeldLock(aptAnswer{stdout: stdout, stderr: stderr})
}

// AptCause returns the cause the installer names for an apt-get answer of stdout and stderr.
func AptCause(stdout, stderr string) string {
	return aptCause(aptAnswer{stdout: stdout, stderr: stderr})
}

// InstallWith installs packages with the package tool program, as the server does.
func InstallWith(ctx context.Context, program string, packages []string) error {
	return (&installer{program: program}).install(ctx, packages)
}
