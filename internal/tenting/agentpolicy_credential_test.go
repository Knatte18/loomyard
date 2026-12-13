// agentpolicy_credential_test.go checks that lym's agent policy holds no `~/` grant reaching lym's credential directory.

package tenting_test

import (
	"path"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// policyStateDir is lym's per-user state directory as lym's agent policy names it, under the home directory.
const policyStateDir = "~/.local/state/lym"

// TestAgentPolicy_GrantsNoPathToTheCredentialDirectory pins that no grant of lym's agent policy reaches its target.
// The target is lym's credential directory: lym refuses every start whose tent can read it.
// It judges grants written under `~/`.
// A grant matches when its path names the directory, one above it or one beneath it.
// Any element of that path may be a pattern.
func TestAgentPolicy_GrantsNoPathToTheCredentialDirectory(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	credentials := path.Join(policyStateDir, lymdirs.CredentialDirName)
	credentialElements := strings.Split(credentials, "/")
	policy := parsePolicyFile(t, agentPolicyPath)
	for name, grant := range policy.Grants {
		elements := strings.Split(path.Clean(grant.Path), "/")
		// A pattern element matches no "/", so the two paths are compared down to the shorter one's depth.
		depth := min(len(elements), len(credentialElements))
		matched, err := path.Match(strings.Join(elements[:depth], "/"), strings.Join(credentialElements[:depth], "/"))
		if err != nil {
			t.Fatalf("grant %s of %s holds the malformed pattern %s: %v", name, agentPolicyPath, grant.Path, err)
		}
		if matched {
			t.Errorf("grant %s of %s on %s reaches lym's credential directory %s; want no grant reaching it", name, agentPolicyPath, grant.Path, credentials)
		}
	}
}
