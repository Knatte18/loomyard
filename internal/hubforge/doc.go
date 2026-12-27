// Package hubforge is the repo-wide real-hub fixture factory:
// every hub fixture it builds is real and fully wired, never a hand-assembled stand-in.
// It asserts nothing about fabric.
//
// A warp/weft bare-repo pair is built once per test binary and copied fresh into each scenario's own tb.TempDir().
// A hub itself cannot be copied the same way:
// its junctions carry absolute targets that a plain directory copy would leave pointing at the wrong tree.
// The same template-and-copy model extends to the hub through Shape and Registration.
// The first CopyHub, CopyRegistered or SharedHub of a key builds its template once per test binary.
// CopyHub and CopyRegistered relocate the template into the test's own tb.TempDir.
//
// A Registration whose Base carries Shape's OneRepository mark builds its template as a one-repository hub:
// one origin, copied from the code bare, holds the code, and the records and board the clone seeds under it.
// A copy never writes to origin's code branch.
// A one-repository template takes a registration of its own.
// NewOneRepoHub is for a one-off hub and for one on a code branch other than main.
//
// A build's process-wide calls are outside its TB's reach.
// They are os.Setenv, os.MkdirTemp, global git config, a package-global seam setter and a once-only registration.
// The TB's Context kept past the build is one too.
// Relocation rewrites only the template root, so any of those results reaches every later copy or test.
// So a build makes none of them, and review holds that line.
// A test that installs a process-global seam takes its copies first.
//
// Every hub this package builds or copies first installs fabric's required seams, once per test binary.
// InstallRequiredSeams does the same for a test whose hub comes from a clone call of its own.
//
// SharedHub returns a shape's template's own Hub for a test that only reads it.
// A write is anything that may change a file under the hub:
// a fabric mutating verb, SeedConfig, AddPair, any run of the lym binary or any in-process CLI verb.
// Any spawned git subcommand is one too.
// A write to a shared template poisons it, and the test that notices fails naming the fixture;
// the blame may land on a parallel sharer.
//
// RunVerbKilledAtMove runs a verb in a child of the test binary and kills it as git moves a branch.
// It serves a test of what a dead process leaves behind.
//
// Teardown contract: every junction under the hub root is unwired before Go's os.RemoveAll walks into it.
//
// No package inside internal/fabriccli's dependency set may import hubforge:
// such tests use an external *_test package or gitkit instead.
// See PATTERN-test-isolation for the machine-checked half of this contract.
package hubforge
