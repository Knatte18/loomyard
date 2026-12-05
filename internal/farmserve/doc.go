// doc.go carries the package-level doc comment for internal/farmserve.

// Package farmserve is the farm side of the gate farm.
// Its serve mode is the server on the farm machine that dials each paired hub's listener and holds a connection to it.
// Its runner mode runs one attempt of a tier in a run directory.
//
// # Start probes
//
// ProbeMachine refuses a machine set up wrongly for a farm.
// It reports a line per failed probe, naming its cause and way forward.
// The server runs it before it starts.
// A connect to a closed loopback port must be refused within a second, which WSL's mirrored networking hangs.
// The swap table must list no swap, and the WSL settings file must hold `[interop] enabled=false`.
// The interop probe reads that setting, never WSL's binfmt entry, which may stay registered for the whole VM.
// A run's protection from interop rests on neither: the runner masks /run and refuses a vsock socket.
// The mount table must hold no drvfs or 9p mount whose source is a Windows drive: a drive letter and a colon.
// A process of the server's binary, started as each runner is, must make a runner's namespaces.
// It must also take its mount steps, set its core file size and install its seccomp filter.
// A failed filter step names `wsl --update` as the way forward, since WSL2's kernel ships with WSL.
// The probes read their files and the closed port through one set, which tests point at recordings.
// SelfCheck runs the handshake between a farm end and a caller end of the binary over a fixed test token.
//
// # Lock, handoff and drain
//
// One server runs per install directory.
// Run takes an exclusive lock there before anything else.
// It then runs the start probes and writes its pid to a file beside the lock.
// It listens on a handoff socket in the install directory, which only its owner, root, may connect to.
// A start that finds the lock held reads its pairing and hands it to the running server over that socket, and then ends.
// The running server stores the pairing and serves it beside its others, so none of its live runs is cut;
// a pairing of a hub it serves already replaces that hub's for the next dial.
// A handoff of another handshake version, or one that names more slots than the server offers, makes it drain instead:
// it refuses every queued and later lease, and ends once no run holds slots.
// The handing start waits for the lock meanwhile, and then serves as any start does.
// A start whose handoff the socket answers on none of its tries, a second apart, returns ErrRunning.
// The error names the holder's pid and the command that stops it.
//
// # Update
//
// A caller whose farm server binary is of another build than the server's asks for an update by the binary's SHA-256.
// The server grants that caller no run from then on.
// It takes one update at a time, and takes the next as soon as the last one ended, with no gap between them.
// While it takes one, every new grant of every caller waits, and the queue report names the update as its hold.
// The binary arrives in chunks into a file in the install directory, and must match the SHA-256 asked for.
// Once no run holds slots and no provision runs, the server runs the binary's probe mode with its own flags.
// A probe refused at its start because the binary is open for writing is started again until it starts.
// The restarts stay within the probe's bound, after waits that grow to a second.
// A child the server forks while it writes the binary holds that file open until the child execs.
// A probe that passes and prints the server's handshake version puts the binary in place.
// The new binary takes the installed server's path, the server's own binary is kept as the previous one,
// and the process restarts as the new one with the swapped flag.
// A server the start script started as the previous binary keeps it in place.
// The restart keeps the pid, the namespaces and the RAM root, reads no pairing and serves the stored ones.
// It removes the previous binary once it has connected to a caller.
// A swapped start whose start probes fail puts the previous binary back and restarts as it.
// An update whose probe fails, or whose swapped start failed so, is refused for good, and its caller is told the cause.
// That refusal lasts until the caller's build changes.
// An update the farm cannot receive or put in place, for a cause on the farm machine, is refused for a retry span.
// The farm then closes that caller's connection, so its next one sends the update again.
// The install directory's update record keeps each build refused for good across restarts.
// It keeps the latest refused builds within a bound, each with its own cause, and drops the oldest past it.
// An update asked for while another is taken is refused, and its connection is closed once that one ends.
// A lost connection, a chunk out of order or a binary that does not match gives an update up before it arrived whole.
// A start removes the files of updates an earlier server left in the install directory.
//
// # RAM root
//
// The files of a run live in a tmpfs the server mounts, once it holds its lock.
// A tmpfs a killed server left mounted there is resized and reused.
// Everything in it but the prebuilt binaries and every language's caches is removed.
// In the non-root mode a server may keep every language's caches in a directory outside the root.
// The root then links to each cache there, so the test servers that name one such directory share their caches.
// A trim follows no such link, so no server removes a cache file another server's run may read.
// A resize below what it holds is refused by the kernel and leaves the old size.
// Each lease has a directory of its own in the root, emptied when a run under it ends and deleted when the lease ends.
// A server that cannot mount the root, such as one not run as root, serves without it.
// A hard core file size limit below 1 stops it first, except in the test-only non-root mode.
// Once the root is ready, the server's log lines and its runners' standard error go to a file in it.
// Lines before that go to the server's standard error.
// The logger's durable trace sink writes only inside a lym worktree.
// A server started from its install directory never runs in one.
// The log names connections, slots, updates and installs, never a command's output.
//
// # Run user
//
// A server run as root creates an unprivileged run user once, and every run's commands run as that user.
// It owns each run's directory, of mode 0700, and the directories the runs share in the root.
// The install directory is root's alone, and each language's toolchain directory beside it is readable by every user.
// A server that cannot make the run user serves without a root.
// The non-root mode, which tests run, makes no run user, and the commands keep the server's identity.
//
// # Pairing store
//
// A start reads one pairing and stores it as `<hub>.json` in the pairings directory under the install directory.
// The file is readable by its owner alone and replaces that hub's earlier pairing.
// It then serves every stored pairing; one it cannot read is warned about and left out.
// A caller that sends a new candidate list replaces the stored pairing's candidates,
// so the next dial reaches a caller whose address or port changed.
//
// # Dial loop
//
// Each pairing has one dial loop, which holds at most one connection to its caller.
// A pass dials the candidates in order and ends at the first one that completes the handshake;
// a candidate that refuses the dial or fails the handshake is closed, and the pass goes on.
// The farm then says Hello and serves the connection until it ends.
// A lost connection is redialled at once, but never within a second of the previous dial's start.
// A dial of one candidate gives up after 15 seconds, so an unreachable candidate delays a pass for no longer than that.
// A pass in which no candidate completes the handshake waits out a doubling backoff.
//
// # Leases
//
// One queue holds the slot requests of every caller, so the farm's slot count holds across them.
// A request waits behind those of a higher priority and those of its own that arrived before it.
// It is granted once it is first and its slots are free, and a grant comes with a new run directory.
// A farm with no RAM root refuses instead of granting.
// Every language's caches, the prebuilt binaries, the hubs' tree stores and kept builds, and the log share one bound.
// The bound is DefaultCacheBoundMB by default.
// A grant that finds them over it holds every new grant until no run holds slots.
// So does a grant that finds the root's free space under its floor.
// The queue report names the hold meanwhile.
// A trim then removes their least recently used items until they hold three quarters of the bound.
// It never removes a binary a live process runs.
// A file's last use is its modification time, which Go's build cache and the prebuilt binaries set on a use.
// A module the module cache holds extracted is one item, removed whole, and the log is emptied in place.
// So is a package version of the NuGet global packages folder.
// A hub's tree store is one item too, removed whole, and its last use is when it last took a tree.
// So is a kept build, whose last use is when it was kept or last laid out.
// A trim runs only while no run holds slots, so it never removes a kept build a run lays out.
// Bound: an extracted module or package counts as used when it was extracted.
// Neither Go nor NuGet marks a later use.
// After the trim a root whose free space is still under its floor answers busy; any other is granted.
// A grant names the dependencies of the request that the dependency cache of each one's language lacks:
// the request's language, or the language a dependency names of its own.
// It also names the trees the hub's tree store holds whole, the newest of them first.
// A Go module needed whole is lacking without its go.mod or its zip in the module cache's download directory;
// any other is lacking without its go.mod.
// A NuGet package lacks its `.nupkg.metadata` file in the global packages folder.
// A request of a language the farm does not run lacks every dependency it names.
// Each caller is sent the queue's state when it connects and whenever it changes.
//
// # Languages
//
// The farm runs each row of the language table built into its own binary that owns a farm block.
// The block names the form of the toolchain's versions, its program's path in a distribution and the run settings.
// It also names the added Go flags, whether a run prebuilds, the system packages, a toolchain kind and a dependency kind.
// The toolchain kind owns its caches in the RAM root and the settings it derives at run time.
// .NET's DOTNET_ROOT is one, resolved from the program the run uses.
// The dependency kind owns the dependency cache, the settings that point a run at it and the walk of its items.
// Go's toolchain is a Go distribution with its go binary at `bin/go`.
// Its version is a release as `go env GOVERSION` prints it.
// Its caches are the build cache and the module cache, and its dependency cache is the module cache's download directory.
// .NET's toolchain is a .NET distribution with its `dotnet` host at its root and one SDK, and its version is the SDK's.
// Its cache and dependency cache is one NuGet global packages folder.
// Each language's toolchains sit in a toolchain directory of its own, a version per directory,
// and the toolchain parent holds those directories.
//
// # Provisioning
//
// The Hello names the toolchains each language's toolchain directory holds a distribution of.
// It also names the Go versions alone.
// It also names the machine's git and tmux version lines.
// It names the packages the dpkg status holds as installed too, of those the caller's last connection asked for.
// Those include its language's own.
// It names the machine's hardware thread count too.
// A connection grants no lease until the caller's Provision is met.
// A Provision may name toolchains of other languages too, and the caller sends the distributions the Hello lacks in turn.
// A toolchain distribution the caller sends is spooled and unpacked in a staging directory.
// That directory lies under its language's toolchain directory.
// The distribution then takes its version's name there.
// One that holds no toolchain program where its language has it is refused.
// A version directory that holds no toolchain program is replaced by a distribution sent for that version.
// Its stream may carry regular files and directories alone.
// Whatever the server's umask, its directories and the files their owner may execute become mode 0755,
// and its other files 0644, since a run's commands run as another user.
// A root-mode start, and a send of a version already kept, open a distribution kept with closed modes the same way.
// A language the farm does not run is refused, as is a version that is no release of the language.
// Servers on one machine may share a toolchain parent, and each live one holds a lock in it shared.
// A start removes the staging directories an earlier server left only when no other live server shares the parent,
// so no server removes a distribution another is still unpacking.
// A distribution takes its version's name under a second lock in the parent.
// So two servers never replace a version the other just kept.
// Each package the caller names that the machine lacks is installed.
// So is each package of a library that a toolchain of the caller's languages loads at run time, such as ICU for .NET.
// So are git and tmux when a line fails lym's floor.
// A package name must match `[a-z0-9][a-z0-9+.-]*`, and a package comes only from the distribution's configured sources.
// The install runs `apt-get update` and then `apt-get install` of the packages, both with DEBIAN_FRONTEND=noninteractive.
// The install waits on the dpkg lock for AptLockBound.
// An update whose output names a held lock runs again every AptRetryPeriod, within the same bound.
// One install runs at a time, and a lost connection does not cut it short.
// The non-root mode installs no package unless a test names its package tool, since apt-get installs only as root;
// it serves without the packages the machine lacks.
// A git or tmux below lym's floor fails the Provision there too.
// A Provision that fails refuses every lease of its connection, and the farm's answer names the packages and the cause.
// No run starts an install.
// No provision starts while an update is put in place, and the update waits for those in progress.
// A provision that arrives meanwhile waits for the update to end, and fails once the server ends first.
//
// # Runs
//
// A started run's data frames carry its tree, ended by an empty run end frame.
// They are spooled to disk, so an unpack that lags never holds back the other runs' frames.
// When the request names a dependency stream, that stream comes first, of the length it names.
// Its files are kept in the dependency cache of the run's language, and a file the cache holds already stays.
// The request's dependency streams of other languages follow in order, each kept in its own language's cache.
// A file that marks a NuGet package whole is kept after every other file of the stream,
// so a run that reads the cache meanwhile never takes a part of a package for the whole.
// A file its owner may execute is kept executable by every user.
// A dependency stream that holds anything but the language's dependency files, or ends short, refuses the tree.
// A request that names no base tree sends the tar stream of the whole tree next.
// One that names a base tree sends a pack of tree objects next, which the hub's tree store keeps.
// The base tree is then checked out of the store, which lists it as held from then on.
// The paths the request names as removed are removed,
// and a tar stream of the files that differ is unpacked over the tree.
// Each hub's tree store is a repository under the RAM root's tree store directory, and it holds no commit.
// The unpack writes only below the run's tree, whatever the stream holds, and the tree becomes an empty repository.
// A request may name a build key, which names its first command as the caller's build.
// Once that command passed, the runner copies the tree into the run directory,
// and once the run ends the server keeps that copy under the key in the hub's build store.
// A key the store keeps already keeps its first copy.
// A later request of a kept key lays the kept tree out in place of the tree it sends, whose data is read and dropped.
// It runs the commands after the first, and its result reports the reuse.
// A kept tree that cannot be copied is cleared from the run's tree, and the run lays out the tree it sends and builds.
// A run whose tree cannot be cleared ends with no result.
// A key that is no single name, or one beside no command, is dropped, and the run neither reuses nor keeps a build.
// A runner then runs the request, and its result is the body of the run end frame the farm sends.
// A run that asks for its JUnit file sends it in results chunks ahead of its end frame, at most 32 MiB.
// The file is junit.xml in the run's temporary directory, outside its tree,
// and a file that is missing, linked or larger sends nothing.
// A run that has no result gets an empty one: its tree was refused, its runner did not start or gave none,
// or the run was cancelled.
// A cancel, a lost connection or an overdue runner kills the runner, which is the init of its PID namespace.
// That ends every process in the namespace, whatever group or environment it has.
// The runner's end is waited for, and the kernel ends it only once its namespace is empty;
// only then is the run directory emptied.
// The lease then keeps its slots and directory, and a further run request of it runs there as a follow-up run.
// The caller's cancel of the lease, or the end of its connection, removes the directory and releases the slots.
//
// # Runner
//
// A runner is a process of the server's own binary, so it carries the same guard code as the caller's build.
// The server starts it in new network, PID and mount namespaces, with no user namespace in production.
// Go makes every mount of its mount namespace private before it runs, so no mount it makes reaches the server.
// As its PID namespace's init it takes the mount steps, which PrepareRunNamespace holds.
// They mount a fresh /proc and an empty tmpfs over each masked path.
// They remount / and every disk mount read-only with bind remounts, and bring loopback up.
// A request that asks for its JUnit file gets that file's path in every command's environment.
// The variable that holds it is farmwire.JUnitFileEnv.
// The run's own setting wins over a sent entry of that name.
// It then sets its core file size to 1, soft and hard, as the server sets its own.
// The kernel ignores a limit of 0 for a core dump piped to a helper but aborts any dump at 1.
// A runner that may not raise its hard limit ends before any command.
// Only the test-only non-root mode keeps a hard limit below 1 as both limits instead.
// It then sets no_new_privs and installs a seccomp filter, which every process of the run inherits.
// The filter refuses a vsock socket, the transport to the Windows host.
// It also refuses io_uring_setup, whose rings can create sockets past the filter.
// It refuses every system call of a foreign ABI as well.
// The filter is built for amd64 and arm64; on another architecture the runner ends before any command.
// Bound: no test issues a call of another audit architecture, such as i386's int 0x80.
// A Go program cannot make such a call without assembly.
// On amd64 a probe row issues an x32 call.
// It keeps the core file size at 1: a command that sets it, such as `ulimit -c 0`, succeeds and leaves it at 1.
// A runner started as the start probe ends there.
// Any other then starts the commands' process as the run user with no supplementary group.
// That process starts without any run marker the runner inherited.
// A pid repeats across PID namespaces, so an inherited marker could name its own pid,
// and the process cap of its run would then count and kill it.
// It reaps every orphan of the namespace.
// A step that fails ends the runner before any command.
// In the non-root mode the namespaces sit in a further user namespace mapped to the server's uid.
// When the kernel refuses one, they sit in the server's own.
// Each read-only path the test names is first bound onto itself, standing in for a disk mount.
// The commands' process reads one run request from its input and runs the request's commands in the run's tree.
// The commands run under the guards and the timeout the request sends, with its grace added.
// A command's environment starts from a PATH.
// It holds the toolchain program's directory first.
// The directory of each extra toolchain's program the request names follows.
// The distribution's program directories come last.
// An extra toolchain is one of another language, such as the .NET SDK a Go hub's tests run;
// the run gets that language's settings too.
// It starts with a SHELL of /bin/bash and a LANG of C.UTF-8 too, which tmux needs to start a pane and to write tabs.
// Bash replaces itself with a pane's command, so tmux names the command a pane runs.
// The toolchain program is that of the toolchain the request names, in its language's toolchain directory;
// a request that names no version takes the language's program on the server's PATH.
// It then takes the entries the caller sent.
// Those hold every variable the gate set.
// Any other entry is there only when the caller's session does not hold it unchanged.
// A command's own sent entries, such as a build step's env, then replace those of the same names.
// The attempt's final override set then sets these, so none of them points outside the run:
// HOME, the XDG directories under it, TMPDIR, the run marker, the run's slot and the settings of the run's language.
// It also sets `farmwire.RunEnv`, by which a test tells that it runs inside a farm run.
// A Go run's settings are the Go caches and GOPROXY as a file proxy of the module cache.
// They leave GOTMPDIR unset, so `t.TempDir` follows TMPDIR as on a local run.
// They also turn GOSUMDB and GOTELEMETRY off, set GOTOOLCHAIN to local and append `-mod=readonly` to GOFLAGS.
// A .NET run's settings include DOTNET_ROOT, the resolved directory of its `dotnet`.
// They put the CLI's home in the run's HOME and name the global packages folder as NUGET_PACKAGES.
// They keep NuGet's other caches in the run's temp directory.
// They also turn off telemetry, first-run notices, the developer certificate, workload notices and build node reuse.
// A .NET restore so takes its packages from the global packages folder alone, since the run reaches no feed.
// The override set removes the session bus variables, which a sent entry could still carry.
// A command that sees one starts in a scope of that bus, which the farm has none of.
// The override set removes GOTMPDIR too, so a sent one cannot point a run's temp files outside the run.
// A sent entry or a tier env entry for any of these is overridden.
// The spawn lines of the build and the commands name the tier alone, with no directory, path or command.
// Every language's caches sit in the RAM root, so every run shares them.
// A prebuild builds lym with go, so a run of another language that asks for one is refused.
// It holds the one slot of a pool in the run's directory.
// The run's tree is a bare repository in no hub, so a nested gate call there takes no slot,
// and the run's own slot on the server bounds it.
// The input's end ends the commands' process tree, and a run ended so has no result.
// A run whose toolchain, or extra toolchain, its language's toolchain directory lacks is refused before anything runs.
// So is a run of a language the farm does not run,
// and a run that names no version on a machine with no program of its language on its PATH.
package farmserve
