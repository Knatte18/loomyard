// agentpolicy_test.go checks that lym's agent policy parses to the same policy as tenter's lym-agent test data.
// It reads that data from the tenter module the build requires, so tenter's escape tests prove lym's policy.
// It also checks that the policy grants no write on the code store or the records store.

package tenting_test

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/tenter"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	tenterModule = "github.com/Knatte18/tenter"
	// tenterAgentPolicyPath is tenter's lym-agent test data, relative to the tenter module's root.
	tenterAgentPolicyPath = "cli/testdata/lym-agent/grants.yaml"
)

// agentPolicyPath is lym's agent policy, relative to the package directory a test runs in.
var agentPolicyPath = filepath.Join("agentpolicy", tenting.GrantsFileName)

// TestAgentPolicy_MatchesTenterLymAgentTestData pins lym's agent policy to tenter's lym-agent test data.
// Comments do not count, and the data is read at the tenter version the build requires.
// It also pins network.local_tcp to allow, since a .NET test host binds a loopback port to talk to its runner.
func TestAgentPolicy_MatchesTenterLymAgentTestData(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	moduleDir := tenterModuleDir(t)
	ours := parsePolicyFile(t, agentPolicyPath)
	theirs := parsePolicyFile(t, filepath.Join(moduleDir, tenterAgentPolicyPath))

	if ours.Network.LocalTCP != tenter.LocalTCPAllow {
		t.Errorf("network.local_tcp of %s = %q; want %q", agentPolicyPath, ours.Network.LocalTCP, tenter.LocalTCPAllow)
	}

	if reflect.DeepEqual(ours, theirs) {
		return
	}

	// The whole-policy comparison decides; the sections only name where the policies differ.
	sections := []struct {
		name         string
		ours, theirs any
	}{
		{"required", ours.Required, theirs.Required},
		{"placeholders", ours.Placeholders, theirs.Placeholders},
		{"grants", ours.Grants, theirs.Grants},
		{"read_only", ours.ReadOnly, theirs.ReadOnly},
		{"private", ours.Private, theirs.Private},
		{"env", ours.Env, theirs.Env},
		{"network", ours.Network, theirs.Network},
	}
	namedDifference := false
	for _, section := range sections {
		if reflect.DeepEqual(section.ours, section.theirs) {
			continue
		}
		namedDifference = true
		t.Errorf("section %s of %s = %s; want %s, as tenter's %s at %s holds it",
			section.name, agentPolicyPath, indentedJSON(t, section.ours), indentedJSON(t, section.theirs),
			tenterAgentPolicyPath, moduleDir)
	}
	if !namedDifference {
		t.Errorf("%s differs from tenter's %s at %s in a field the section list does not name",
			agentPolicyPath, tenterAgentPolicyPath, moduleDir)
	}
}

// TestAgentPolicy_GrantsNoWriteOnEitherStore pins that no grant writes the code or records store's objects, refs or logs.
// Nor does one write the common dir that holds them, and the git shim directory is read and run alone.
func TestAgentPolicy_GrantsNoWriteOnEitherStore(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	commonDirs := []string{"${" + tenting.PlaceholderGitCommonDir + "}", "${" + tenting.PlaceholderBoltGitCommonDir + "}"}
	policy := parsePolicyFile(t, agentPolicyPath)

	for name, grant := range policy.Grants {
		if !slices.Contains(grant.Access, "write") {
			continue
		}
		granted := path.Clean(grant.Path)
		for _, commonDir := range commonDirs {
			for _, store := range []string{commonDir + "/objects", commonDir + "/refs", commonDir + "/logs"} {
				if granted == commonDir || granted == store || strings.HasPrefix(granted, store+"/") {
					t.Errorf("grant %s of %s writes %s; want no write grant reaching %s", name, agentPolicyPath, grant.Path, store)
				}
			}
		}
	}
	if got, want := policy.Grants["git-shim-dir"].Access, []string{"read", "exec"}; !slices.Equal(got, want) {
		t.Errorf("grant git-shim-dir of %s has access %q; want %q", agentPolicyPath, got, want)
	}
}

// indentedJSON renders value as indented JSON, which shows what a pointer field holds where %+v prints its address.
func indentedJSON(t *testing.T, value any) string {
	t.Helper()
	text, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		t.Fatalf("marshal %T: %v", value, err)
	}
	return string(text)
}

// tenterModuleDir answers the directory of the tenter module version the build requires, as go list reports it.
func tenterModuleDir(t *testing.T) string {
	t.Helper()
	lister := execkit.Command("go", "list", "-m", "-f", "{{.Dir}}", tenterModule)
	logger.Info("tenting test: spawning go list for the tenter module's directory")
	output, err := lister.Output()
	logger.Info("tenting test: go list for the tenter module's directory exited", "err", err)
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			t.Fatalf("go list -m %s: %v\n%s", tenterModule, err, exitErr.Stderr)
		}
		t.Fatalf("go list -m %s: %v", tenterModule, err)
	}
	dir := strings.TrimSpace(string(output))
	if dir == "" {
		t.Fatalf("go list -m %s names no directory; way forward: go mod download %s", tenterModule, tenterModule)
	}
	return dir
}

// parsePolicyFile parses the grants file at path with tenter's own parser.
func parsePolicyFile(t *testing.T, path string) tenter.Policy {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	policy, err := tenter.ParsePolicy(path, data)
	if err != nil {
		t.Fatalf("ParsePolicy(%s): %v", path, err)
	}
	return policy
}
