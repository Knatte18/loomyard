// Package gitkit is the below-fabric leaf holding test git plumbing.
// It provides the spawn, query and commit helpers, config seeding, and the hermetic git environment.
// Among the commit helpers, CommitOnBare writes a commit straight into a bare repository.
// It stands for a push from another machine.
// It also provides the primitive repo fixture CopyRepo.
// It must never import fabric:
// TestMain files inside internal/fabriccli's dependency set call HermeticGitEnv,
// and a fabric import here would stop them compiling.
//
// CopyRepo is pinned to internal/lymcwd alone.
// internal/gitkit/callerset_enforcement_test.go (TestCopyRepoCallerSet_LymcwdOnly) enforces the pin.
// Every other package takes a real hub from internal/hubforge instead.
// Every other export is unpinned, and any package may call it.
//
// Every new git spawn stays in gitkit.go, the file the spawn-observability guard allowlists.
// This package cannot import internal/logger.
//
// Leaf Invariant: internal/gitkit production code imports only the standard library and these packages:
// internal/lymcwd, internal/weftname, internal/configengine, internal/lymdirs, internal/lymtemp and internal/dotgit.
// internal/configreg is excluded by construction.
// So is every feature package, engine and cli alike.
// Feature packages' own tests import gitkit, so a reverse import would close a test-build cycle.
// internal/gitkit/leaf_enforcement_test.go (TestLeafInvariant_AllowlistOnly) enforces this.
// PATTERN-leaf-packages records it.
// SeedConfig takes a configreg-free map of module name to YAML content;
// convert configreg.Modules() or a feature's ConfigTemplate() at the test site.
//
// Fixture marker: the environment variable FixtureGitEnv, value "1", tells fixture-building git from test git.
// Test git here means git the code under test runs.
// The spawn helpers in gitkit.go set it on the child's environment.
//
// Hermetic Git Test Environment: two layers keep git-spawning tests
// from depending on the operator's global or system gitconfig.
// Layer A (template quiet-config) is in every template repo, so those repos and their copies are quiet.
// Layer B (HermeticGitEnv, hermetic.go) is a process-wide override a package's TestMain calls before m.Run().
// It covers git spawned by raw `git init`/`git clone` inside tests, and any child process the test binary launches.
// It also lets git use only the file transport and refuses every credential prompt git or an askpass helper makes,
// so a test that wires a real push to a network origin fails at once, with no connection and no credential dialog.
// AllowHTTPTransport widens the transports for one repository.
// See PATTERN-test-isolation for the machine-enforced half of this contract.
package gitkit
