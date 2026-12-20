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
// Every deploy installs lym by building it beside its target and renaming it over the target,
// so a process starting it while it deploys never finds the file open for writing.
// No pointer on origin records the deployed commit, since machines take a new build at different times.
//
// On a machine holding a release key, a production deploy runs the hub's release gate key with the lym it installed.
// Under a farm gate host that call runs on this machine while every listed peer lacks only the release it precedes.
// From before the install until it exits, such a deploy holds the machine's deploy lock.
// A farm call that lacks only that release waits for it while the lock is held.
// When that call passes, it signs a release:
// a manifest naming the commit, lym's digest and the `ly` plugin's tree hash, with the plugin's files.
// The deploy reads that commit and those files before it builds lym,
// and it signs only when HEAD still names the commit after that call passes.
// When the build and that call pass but HEAD has moved, the deploy writes no release and succeeds.
// The newer commit is then released by a deploy of its own.
// A failed build or call fails the deploy, whether or not HEAD moved.
// It refuses a lym whose stamp names another commit.
// The key is the release's authority.
// A linked machine that pinned its public half installs the release its farm listener is offered.
// The deploy then brings the farm listener of each hub whose farm is on onto the new lym.
// That carries the release to the farm.
// A machine without a key writes no release.
//
// -dev (deploy-dev / deploy-dev.cmd) builds the working tree as-is for internal tests:
// it writes lym into <repoRoot>/.dev-bin (see tools/internal/devbin) and touches nothing else.
//
//	go run ./tools/deploy        # production: plugins + lym into the Go bin dir
//	go run ./tools/deploy -dev   # dev: lym into <repoRoot>/.dev-bin
//
// Run it from anywhere — it locates the module root itself.
package main
