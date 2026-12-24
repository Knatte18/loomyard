// leaf_enforcement_test.go enforces the leaf half of the GitHub Auth Invariant with an allowlist of imports:
// production code in internal/githubclient never imports internal/output, cobra, internal/gitexec, internal/gitrepo
// or golang.org/x/oauth2, nor anything else outside the standard library and allowedImports.

package githubclient

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// allowedImports are the only non-stdlib import paths production code in this package may use.
var allowedImports = []string{
	"github.com/google/go-github/v75/github",
	"golang.org/x/sys/windows",
	"github.com/Knatte18/loomyard/internal/proc",
	"github.com/Knatte18/loomyard/internal/pauserecord",
	"github.com/Knatte18/loomyard/internal/standalonestate",
	// The two below are allowed for the credential directory.
	"github.com/Knatte18/loomyard/internal/lymdirs",
	"github.com/Knatte18/loomyard/internal/lock",
}

func TestLeafInvariant_AllowlistOnly(t *testing.T) {
	tiergate.Require(t, 0)
	scankit.AssertImportAllowlist(t, "internal/githubclient", allowedImports...)
}
