// Command deploy installs lym and the loomyard plugins from a checkout of this repository.
//
// Production is the default and is what update-plugins.sh / update-plugins.cmd run:
// it puts the checked-out, committed code into production in one step.
// It refuses a dirty working tree or a HEAD that is not pushed to origin/main;
// it mirrors every installed loomyard plugin's git-tracked files into the Claude Code plugin cache,
// and it builds lymfarm, the static farm server, and then lym into the Go bin dir (`go env GOBIN`, else GOPATH/bin).
// lymfarm is installed first, so an installed lym never finds an older lymfarm beside it.
// Outside macOS the production lym is linked statically,
// so it runs on a machine whose C library differs from the builder's.
// Every deploy installs a binary by building it beside its target and renaming it over the target,
// so a process starting it while it deploys never finds the file open for writing.
// No pointer on origin records the deployed commit, since machines take a new build at different times.
//
// On a machine that holds a release key, a production deploy also signs a release:
// a manifest naming the commit, the binaries' digests and the `ly` plugin's tree hash, with the plugin's files.
// The key is the release's authority.
// A linked machine that pinned its public half installs the release its farm listener is offered.
// The deploy then brings the farm listener of each hub whose farm is on onto the new lym.
// That carries the release to the farm.
// A machine without a key writes no release.
//
// -dev (deploy-dev / deploy-dev.cmd) builds the working tree as-is for internal tests:
// it writes lymfarm and lym into <repoRoot>/.dev-bin (see tools/internal/devbin) and touches nothing else.
//
//	go run ./tools/deploy        # production: plugins + lymfarm and lym into the Go bin dir
//	go run ./tools/deploy -dev   # dev: lymfarm and lym into <repoRoot>/.dev-bin
//
// Run it from anywhere — it locates the module root itself.
package main
