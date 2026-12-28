// Package gitkit is the below-fabric leaf holding test git plumbing.
// It provides the spawn, query and commit helpers and the hermetic git environment.
// WriteFixtureGitConfig gives a fixture repository its config keys.
// Among the commit helpers, CommitOnBare writes a commit straight into a bare repository.
// It stands for a push from another machine.
// It builds no repository fixture: a test that needs a hub takes a real one from internal/hubforge.
// It must never import fabric:
// TestMain files inside internal/fabriccli's dependency set call HermeticGitEnv,
// and a fabric import here would stop them compiling.
//
// Every new git spawn stays in gitkit.go, the file the spawn-observability guard allowlists.
// This package cannot import internal/logger.
//
// Leaf Invariant: internal/gitkit production code imports only the standard library and these packages:
// internal/lymtemp and internal/dotgit.
// Every feature package is so excluded, engine and cli alike.
// Feature packages' own tests import gitkit, so a reverse import would close a test-build cycle.
// internal/gitkit/leaf_enforcement_test.go (TestLeafInvariant_AllowlistOnly) enforces this.
// PATTERN-leaf-packages records it.
//
// Fixture marker: the environment variable FixtureGitEnv, value "1", tells fixture-building git from test git.
// Test git here means git the code under test runs.
// The spawn helpers in gitkit.go set it on the child's environment.
//
// Hermetic Git Test Environment: two layers keep git-spawning tests
// from depending on the operator's global or system gitconfig.
// Layer A (WriteFixtureGitConfig) is in the config of every template repository, so its copies are quiet too.
// Layer B (HermeticGitEnv, hermetic.go) is a process-wide override a package's TestMain calls before m.Run().
// It covers git spawned by raw `git init`/`git clone` inside tests, and any child process the test binary launches.
// It also lets git use only the file transport and refuses every credential prompt git or an askpass helper makes,
// so a test that wires a real push to a network origin fails at once, with no connection and no credential dialog.
// AllowHTTPTransport widens the transports for one repository.
// See PATTERN-test-isolation for the machine-enforced half of this contract.
package gitkit
