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
// A handoff of another handshake version makes the running server drain instead:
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
// Everything in it but the prebuilt binaries and the Go caches is removed.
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
// The install directory is root's alone, and the Go directory beside it is readable by every user.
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
// The Go build and module caches, the prebuilt binaries, the hubs' tree stores and the log share one bound.
// The bound is DefaultCacheBoundMB by default.
// A grant that finds them over it holds every new grant until no run holds slots.
// So does a grant that finds the root's free space under its floor.
// The queue report names the hold meanwhile.
// A trim then removes their least recently used items until they hold three quarters of the bound.
// It never removes a binary a live process runs.
// A file's last use is its modification time, which Go's build cache and the prebuilt binaries set on a use.
// A module the module cache holds extracted is one item, removed whole, and the log is emptied in place.
// A hub's tree store is one item too, removed whole, and its last use is when it last took a tree.
// Bound: an extracted module counts as used when it was extracted, since Go marks no later use of it.
// After the trim a root whose free space is still under its floor answers busy; any other is granted.
// A grant names the modules of the request that the module cache's download directory lacks.
// It also names the trees the hub's tree store holds whole, the newest of them first.
// A module needed whole lacks its go.mod or its zip there; any other lacks its go.mod.
// Each caller is sent the queue's state when it connects and whenever it changes.
//
// # Provisioning
//
// The Hello names the Go versions the Go directory holds a distribution of, and the machine's git and tmux version lines.
// It also names the packages the dpkg status holds as installed of those the caller named on its last connection.
// It names the machine's hardware thread count too.
// A connection grants no lease until the caller's Provision is met.
// A Go distribution the caller sends is spooled and unpacked in a staging directory under the Go directory.
// It then takes its version's name there, and a distribution that holds no go binary at `bin/go` is refused.
// A version directory that holds no go binary is replaced by a distribution sent for that version.
// Its stream may carry regular files and directories alone, and a version that is no Go release is refused.
// A start removes the staging directories an earlier server left.
// Each package the caller names that the machine lacks is installed.
// So are git and tmux when a line fails lym's floor.
// A package name must match `[a-z0-9][a-z0-9+.-]*`, and a package comes only from the distribution's configured sources.
// The install runs `apt-get update` and then `apt-get install` of the packages, both with DEBIAN_FRONTEND=noninteractive.
// The install waits on the dpkg lock for AptLockBound.
// An update whose output names a held lock runs again every AptRetryPeriod, within the same bound.
// One install runs at a time, and a lost connection does not cut it short.
// A Provision that fails refuses every lease of its connection, and the farm's answer names the packages and the cause.
// No run starts an install.
// No provision starts while an update is put in place, and the update waits for those in progress.
// A provision that arrives meanwhile waits for the update to end, and fails once the server ends first.
//
// # Runs
//
// A started run's data frames carry its tree, ended by an empty run end frame.
// They are spooled to disk, so an unpack that lags never holds back the other runs' frames.
// When the request names a module stream, that stream comes first, of the length it names.
// Its files are kept in the module cache's download directory, and a file the cache holds already stays.
// A module stream that holds anything but a module version's files, or ends short, refuses the tree.
// A request that names no base tree sends the tar stream of the whole tree next.
// One that names a base tree sends a pack of tree objects next, which the hub's tree store keeps.
// The base tree is then checked out of the store, which lists it as held from then on.
// The paths the request names as removed are removed,
// and a tar stream of the files that differ is unpacked over the tree.
// Each hub's tree store is a repository under the RAM root's tree store directory, and it holds no commit.
// The unpack writes only below the run's tree, whatever the stream holds, and the tree becomes an empty repository.
// A runner then runs the request, and its result is the body of the run end frame the farm sends.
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
// It reaps every orphan of the namespace.
// A step that fails ends the runner before any command.
// In the non-root mode the namespaces sit in a further user namespace mapped to the server's uid.
// When the kernel refuses one, they sit in the server's own.
// Each read-only path the test names is first bound onto itself, standing in for a disk mount.
// The commands' process reads one run request from its input and runs the request's commands in the run's tree.
// The commands run under the guards and the timeout the request sends, with its grace added.
// A command's environment starts from a PATH of Go's directory and the distribution's program directories.
// It starts with a SHELL of /bin/bash and a LANG of C.UTF-8 too, which tmux needs to start a pane and to write tabs.
// Bash replaces itself with a pane's command, so tmux names the command a pane runs.
// Go's directory is that of the Go version the request names, in the Go directory;
// a request that names none takes the go on the server's PATH.
// It then takes the entries the caller sent.
// Those hold every variable the gate set.
// Any other entry is there only when the caller's session does not hold it unchanged.
// The attempt's final override set then sets HOME, the XDG directories under it, TMPDIR and GOTMPDIR.
// It sets the Go caches, the run marker and the run's slot too, so none of these points outside the run.
// It also sets GOPROXY to a file proxy of the module cache, GOSUMDB off, GOTOOLCHAIN local and GOTELEMETRY off.
// It removes the session bus variables, which a sent entry could still carry.
// A command that sees one starts in a scope of that bus, which the farm has none of.
// It appends `-mod=readonly` to GOFLAGS.
// A sent entry or a tier env entry for any of these is overridden.
// The spawn lines of the build and the commands name the tier alone, with no directory, path or command.
// The Go build and module caches sit in the RAM root, so every run shares them.
// It holds the one slot of a pool in the run's directory.
// The run's tree is a bare repository in no hub, so a nested gate call there takes no slot,
// and the run's own slot on the server bounds it.
// The input's end ends the commands' process tree, and a run ended so has no result.
// A run whose Go version the Go directory lacks is refused before anything runs.
// So is a run that names none on a machine with no go on its PATH.
package farmserve
