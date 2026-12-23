// Command deploy installs lym and the loomyard plugins from a checkout of this repository.
//
// Production is the default and is what update-plugins.sh / update-plugins.cmd run:
// it puts the checked-out, committed code into production in one step.
// It refuses a dirty working tree or a HEAD that is not pushed to origin/main;
// it mirrors every installed loomyard plugin's git-tracked files into the Claude Code plugin cache,
// and it builds lym into the Go bin dir (`go env GOBIN`, else GOPATH/bin).
// Outside macOS every lym it builds, production or dev, is linked statically,
// so it runs on a machine whose C library differs from the builder's.
// A gate farm machine runs a hub's lym as its farm server, and a dev hub's lym is a dev build.
// Every deploy installs lym by writing it beside its target and renaming it over the target,
// so a process starting it while it deploys never finds the file open for writing.
// No pointer on origin records the deployed commit, since machines take a new build at different times.
//
// On a machine holding a release key, a production deploy tests the commit before it installs anything:
//
//  1. It reads the commit and the `ly` plugin's files, and builds lym into a temporary directory.
//  2. It runs the hub's release gate key on the checkout.
//  3. It checks that HEAD still names the commit, that the tree is still clean and that the built lym is stamped
//     with the commit.
//  4. It syncs the plugins, installs the lym it built, signs the release and starts the farm listeners.
//
// A failed build, release gate call or check fails the deploy and leaves the machine as it was.
// When HEAD has moved, the deploy installs nothing and succeeds, and the newer commit takes a deploy of its own.
//
// The lym already installed runs the release gate, so the hub's farm listener and config stay as they are.
// Its tests build the lym they test from the checkout.
// With no lym installed, the one the deploy built runs it, and that call runs on this machine alone.
//
// The deploy holds the machine's deploy lock from just before the install until it exits.
// A farm call that lacks only the release waits for it while the lock is held.
//
// The release is a manifest naming the commit, lym's digest and the `ly` plugin's tree hash, with the plugin's files.
// The key is the release's authority.
// A linked machine that pinned its public half installs the release its farm listener is offered.
// The farm listener of each hub whose farm is on, started on the new lym, carries the release to the farm.
// A machine without a key runs no release gate and writes no release.
//
// -dev (deploy-dev / deploy-dev.cmd) builds the working tree as-is for internal tests:
// it writes lym into <repoRoot>/.dev-bin (see tools/internal/devbin) and touches nothing else.
//
//	go run ./tools/deploy        # production: plugins + lym into the Go bin dir
//	go run ./tools/deploy -dev   # dev: lym into <repoRoot>/.dev-bin
//
// Run it from anywhere — it locates the module root itself.
package main
