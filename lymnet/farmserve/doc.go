// doc.go carries the package-level doc comment for farmserve.

// Package farmserve is the farm side of the gate farm.
// Its serve mode is the server on the farm machine that holds a connection to the farm listener of each hub it serves.
// The machine's peer service hands it those connections, so the server itself dials nothing.
// Its runner mode runs one attempt of a tier in a run directory.
//
// # Modes
//
// RunMode serves the command lines of the farm server's modes, and ModeArgs tells which command lines are those.
// The program that runs them hands in a Host: its jobs, language facts, tool floors and build kind,
// and the functions that find its path, the machine's name, its peer link and its temp directory.
// The watch view of the status record is the program's own.
// Its keys mode prints the farm user's authorized keys from the policy, for sshd to ask at each login.
// Its peer-service mode, RunPeerService, runs until a signal and keeps the policy file in step with the peer record:
// it syncs at its start, at each change of the record and once a minute,
// so a policy directory made later gets the policy.
// On a machine with the farm user each sync also shares the release the machine holds, and its lym.
// It copies them into the release share the peer setup script makes, for the farm user's server to follow.
// It also runs peer discovery, with the hubs the Host's HubFacts returns.
// Discovery hands the farm connections of its peers' hubs to this machine's farm server.
// Its links carry the mail of the Host's Mail, and none when the Host has no Mail.
// Once the installed lym is another build than its own, discovery waits for the runs it relays and ends the service.
// The mode then restarts as the installed lym under the same arguments, so its unit's main process stays.
// On a machine that has not joined, discovery ends the service too.
// The mode then exits with RunningExit, which the unit never restarts.
// The mode's `-test-listen`, `-test-peer` and `-test-recheck` flags have two services meet over loopback addresses.
// A second peer service ends with ErrRunning.
// In a WSL distribution with no tailscale of its own the mode has discovery read the Windows host's status feed.
// The tailnet-feed mode writes that feed.
// In any WSL distribution the Windows host announces and listens on the local network for discovery.
// The local-network mode is the host's exchange with it.
//
// # Server steps
//
// The peer service also keeps its machine's own farm server, through ServerSteps.
// It starts the server while the peer record holds a farm role.
// Once the role goes it stops the server when no run is active and its disk root holds no peer's files.
// The server's status record says whether it holds any.
// In own-user mode it acts through the server's unit, and otherwise through the login to the farm user.
// It does nothing until the unit is loaded, or the peer setup script of this build has run.
// It puts the shared release in through the login when no server runs.
// It does so too when a server that holds no run has let ten minutes pass without taking or refusing the release.
// A server that serves first holds its grants, so no run is ended for a release.
// A release whose server fails to start is recorded as failed.
// The farm then stays down until a newer release is shared or the record is lifted.
// A lift during the failing start counts too: the failure is then not recorded, and the release is tried again.
// A failed step is tried again later, and at once after a change of the peer record.
//
// # Units
//
// On a machine with systemd the peer service and the own-user server run as units of the operator's user.
// UserUnits writes, enables, starts and restarts them, and turns lingering on so they run with no login.
// UnitStarts is the one choice between a start through a unit and a detached process.
// It also restarts a peer service through its unit, and reports one that runs outside it.
// The units' processes run under no memory cap of their starter, and bound themselves as the server does.
// The server's unit sets MemorySwapMax=0.
// The server, its runs and the files they write in the RAM root then stay out of swap.
// The memory of a run of a hub on disk stays out of it too.
//
// # Start probes
//
// ProbeMachine refuses a machine set up wrongly for a farm.
// It reports a line per failed probe, naming its cause and way forward.
// The server runs it before it starts.
// The server must not run as root, since root in the farm's distribution reaches the Windows host's files.
// A connect to a closed loopback port must be refused within a second, which WSL's mirrored networking hangs.
// The swap table must list no swap, since a run's files live in memory and a swap would page them to disk.
// A listed swap passes where the server's cgroup, or one above it, holds a memory.swap.max of 0.
// The probe that runs ahead of a start through the own-user server's unit is in another cgroup than the server will be.
// It asks instead whether the user's systemd manager holds the memory controller, without which the unit limits nothing.
// The way forward turns swap off in WSL's settings in a WSL distribution.
// On another machine it names /etc/fstab and the systemd swap or zram units.
// Only in a WSL distribution do the interop and Windows drive probes run; another machine has neither to probe.
// There the WSL settings file must hold `[interop] enabled=false`.
// The interop probe judges by that setting, never by the binfmt entry, which may stay registered for the whole VM.
// A run's protection from interop rests on neither: the runner masks /run and refuses a vsock socket.
// The mount table must hold no drvfs or 9p mount whose source is a Windows drive: a drive letter and a colon.
// A process of the server's binary, started as each runner is, must make a runner's namespaces.
// It must also take its mount steps, set its core file size and install its seccomp filter.
// A failed filter step names `wsl --update` as the way forward, since WSL2's kernel ships with WSL.
// SelfCheck runs the handshake between a farm end and a caller end of the binary over a fixed test token.
//
// # Lock
//
// One server runs per install directory, and it serves every peer.
// Run holds an exclusive lock there, runs the start probes and writes its pid to a file beside the lock.
// A start that finds the lock held by a server that takes farm connections returns ErrRunning at once.
// A holder that takes none is starting or ending, so the start waits a bounded time for the lock.
//
// # Update
//
// The server changes its binary only by a release a caller pushes: the signed manifest, the plugin tar and the lym.
// A farm user's server also follows the release its machine shares, which it judges and puts in place as a push.
// Shared release below covers that.
// A push is refused, and its caller granted no run, when its release fails a check.
// The release must verify against the release key the farm's machine trusts and be of the server's platform.
// Its serial must be above the running and pending ones, and the farm must not refuse it for an earlier failure.
// The farm judges the release so again once its plugin tar arrived,
// and it neither stores nor swaps to a release below the stored one's serial.
// A push of the release the server runs closes the connection.
// A push of the release the farm takes from another caller is refused, and its connection closed once that update ends.
// The plugin tar must unpack to the manifest's tree hash.
// A release that fails that check, or the key's once more, is dropped and its connection closed.
// A release whose lym the server runs already comes without it.
// The server stores that release at once and closes the connection.
// It takes one update at a time, and takes the next as soon as the last one ended, with no gap between them.
// While it takes one, every new grant of every caller waits, and the queue report names the update as its hold.
// The lym arrives in chunks and must match the manifest's SHA-256.
// Once no run holds slots and no provision runs, the server runs the binary's probe mode with its own flags.
// A probe that passes and prints the server's handshake version puts the binary in place.
// The new binary takes the installed server's path, the pushed release becomes the stored one,
// and the process restarts as the new binary with the swapped flag.
// It replaces the installed server in one step, so a server killed meanwhile leaves a binary to start the farm from.
// A server that ran a release keeps a copy of its own binary as the previous one, with that release's record.
// One that ran none keeps no previous binary, unless a start script of an earlier build started it as that binary.
// A release that cannot be put in place leaves the binaries and both releases' records as they were.
// One that cannot be stored leaves the previous binary and the records so,
// and the server's own binary at the installed path.
// The restart keeps the pid, the namespaces and the RAM root, and the peer service then hands each hub over anew.
// Once it has connected to a caller it removes the previous binary, unless that is an earlier release's lym.
// A swapped start whose start probes fail puts the previous binary back and restarts as it.
// A release whose lym fails the probe, or whose swapped start failed so, is refused for good by its build and serial,
// and its caller is told the cause.
// When the machine failed a start probe, or the probe did not end in time, the build itself is not refused for good:
// a release of a newer serial brings it to the probe again.
// An update the farm cannot receive or put in place, for a cause on the farm machine, is refused for a retry span.
// The farm then closes that caller's connection, so its next one pushes again.
// The install directory's update record keeps each release refused for good across restarts.
// It keeps the latest refused builds within a bound, each with its own cause, and drops the oldest past it.
// A release pushed while another is taken is refused, and its connection is closed once that one ends.
// A lost connection, a chunk out of order or a binary that does not match gives an update up before it arrived whole.
// A start removes what an earlier server left in the install directory of releases it received or stored.
//
// # Release
//
// The farm takes releases of one key, the one its machine trusts, and never one of a caller.
// A farm user's server reads that key in the policy, and an own-user server in its machine's own pin.
// A caller of another key is granted no run, and is told both keys.
// Its connection closes after a wait, so it connects again and is judged anew.
// The farm keeps at most one stored release in its install directory.
// It keeps the record of one earlier release too, the release whose lym is the previous binary.
// A stored release of a key the machine no longer trusts holds back no other release, whatever its serial.
// The farm runs the stored release when it verifies against that key and its lym is the server's own build.
// A farm user's server unpacks the stored plugin tar at its start.
// It never runs a release whose tar does not match the manifest's tree hash.
// It offers the release it runs, as the signed manifest alone, to each caller that reports an older one or none.
// A caller of another release key is offered nothing, and neither is one that holds a newer release.
// When the farm stores a release, it offers it again to each connected caller.
// A caller that fetches the offered release is sent its plugin tar and the server's own binary.
// A caller that fetches the running release unoffered is sent its offer first, so it gets the signed manifest.
// The Hello names the trusted key, the running release's serial, the pending one's,
// and each release refused above the running one with its cause.
// A release is refused by its lym's build and its serial, in the update record, as Update above covers.
// Giving the stored release up records it so, and then makes the earlier release the stored one or removes both.
// A swapped start that runs the stored release and fails its start probes gives it up.
// When that cannot be recorded it puts nothing back and ends with the error.
//
// # Shared release
//
// A farm user's server reads the release share of its machine at its start, at each change of the share and on a timer.
// The operator's peer service copies the release the machine holds there, with its lym, which the farm user may read.
// The server takes the release there when it verifies against the trusted key for this platform.
// Its serial must be above the stored, running and pending ones, and the update record must not refuse it.
// It copies the plugin tar into the install directory, which must unpack to the manifest's tree hash.
// A release whose lym the server runs already is then stored, and offered to each caller as a stored release is.
// For any other it copies the lym too, which must match the manifest's SHA-256, and takes it as an update.
// A release whose parts fail such a check is not staged again until the share is written anew.
// That update waits, probes, swaps and restarts as a pushed one does, and a failed probe refuses it as it does a push.
// A release refused, or one that cannot be put in place, leaves the server following the share for the next.
//
// # Two roots
//
// The files of a run live in one of two roots.
// The RAM root is a tmpfs, and the disk root is a directory below the install directory.
// Each lease request names the storage its hub wants, and its grant names the one it got.
// A request that names none, as one of an earlier build does, gets the RAM root.
// The server logs that with the peer and the hub, since such a caller cannot say it.
// So does one that wants disk while the machine allows none.
// A request that wants the RAM root never gets the disk root.
// Both are laid out alike, each with directories of its own per peer.
// A run's directory, its peer's caches and its hub's tree store, kept builds and data files all lie in its grant's root.
// The temporary files of a run on disk are the one exception, see Temporary files of a run on disk below.
// Toolchains, which hold no hub's code, are the machine's and lie outside both.
// A runner sees its files at the RAM root's path whichever root holds them, so the socket paths in a run stay short.
// The slots and the queue are one for both, and a grant is held or refused by the root it goes to alone.
// A run on disk also has the RAM root weighed for its temporary files.
// The head of the queue holds back every request behind it, also one that goes to the other root.
//
// # RAM root
//
// The farm machine's setup mounts it for the farm user at every start of the distribution.
// Once the server holds its lock, it keeps a tmpfs it finds mounted there as it is.
// Where none is mounted it mounts one of its own, which only a server that may mount does, as a test's server does.
// An own-user server mounts its root at the size the peer record and the machine's memory call for.
// Before each weighing of a grant it reads that size anew and mounts the root again at it when it changed.
// A size the root cannot take, such as one below what its files hold, is logged, and the root keeps its size.
// The holds and refusals that name the root's free space name its size beside it,
// and every queue report carries both, which `lym gate status` shows.
// It holds a directory per peer, with that peer's runs and its hubs' tree stores, kept builds and data files.
// The peer's caches lie there too: every language's and the prebuilt binaries.
// So no two peers share a cache, and a trim's bound covers the caches of all of them.
// A tmpfs takes memory only for the files in it.
// So on a machine that allows disk the server removes every cache there an hour after the last run in the RAM root.
// Only the temporary files of runs on disk then take memory there, until a hub's run needs the RAM root again.
// A start removes everything in either root but each peer's stores and caches.
// It also removes from both the directory of each peer the policy no longer covers.
// A policy that is missing or cannot be read removes nothing.
// A test server may keep every language's caches in a directory outside the root.
// Each peer's directory then links to each cache there,
// so the test servers that name one such directory share their caches.
// A trim follows no such link, so no server removes a cache file another server's run may read.
// Each lease has a directory of its own in its peer's, emptied when a run under it ends and deleted when the lease ends.
// In own-user mode an emptied directory is made anew, so a handle an earlier run passed on reaches no later run.
// A server that finds no tmpfs there and cannot mount one serves without a root.
// Once the root is ready, the server's log lines and its runners' standard error go to a file in it.
// Lines before that go to the server's standard error.
// The file gets the server's own lines at info and above, whatever level the server started with.
// A runner's lines keep the level its environment names, warnings and above without one.
// A server started from its install directory runs in no lym worktree, so it writes no durable trace.
// The log names connections, process starts, trims, updates and installs, never a command's output.
// It counts against the bound of the RAM root's caches, and a trim that reaches it empties it.
// It also has a bound of its own, 64 MB, since a farm whose hubs all run on disk trims no cache of the RAM root.
// The server looks at its size at its start and once a minute, and empties it past that bound.
//
// # Disk root
//
// The policy says whether the machine allows disk and what bounds the root, read again at every lease and clean-up.
// The bound covers the files of the runs as well as the caches.
// The policy may set it.
// It is otherwise DefaultDiskRootBoundMB, or half of what the disk could give the root where that is less.
// The free space of a WSL distribution's disk is that of its virtual disk, not the host's.
// So the bound is the guard there.
// A grant never walks the root.
// A trim or a clean-up measures it, and in between the change of the disk's free space stands for what it gained.
// So another program that fills the disk counts against the root until the next measure.
// A clean-up runs at the server's start and once an hour.
// It removes each item no run has used for a day, an hour's margin included, so none stays longer than that.
// It also removes the directory of each peer the policy no longer covers, once no run is on disk.
// While the policy covers no peer, that removal waits for no clean-up: it follows within a minute or so.
// A new order in the policy, to allow no disk or to empty the root, is carried out within a minute or so.
// A hub that ran on disk leaves a mark there, and its first grant in the RAM root has all it left removed as soon.
// The caches of a peer do not tell its hubs apart, so that takes the caches the peer's other hubs share on disk too.
// While a run holds slots on disk, a clean-up keeps what was used since an hour before the oldest such grant.
// The rest of an order is carried out once those runs have ended.
// A running server can get an order to empty the root.
// Its first clean-up with no run on disk beside it then also takes what was used after the order.
//
// # Temporary files of a run on disk
//
// The temporary directory of a run on disk lies in the RAM root while that has room for it.
// So what a run writes there and deletes again never waits for the disk.
// The run sees the directory at the path it has in any run.
// TMPDIR is then on another file system than the run's tree and home,
// so a rename or hard link from one to the other fails there, and a program must copy instead.
// What the server itself writes for the run, such as the tree it is sent, stays in the run's directory on disk.
// The lease's grant weighs the RAM root.
// It counts a share of 1536 MB for the run, and what earlier such runs have not yet written of their shares.
// Beside those shares the floor that the root keeps free for its own runs must stay free.
// Without that room, or when no directory can be made there, the temporary files lie on disk and the log says so.
// The grant neither waits nor is refused for it.
// What such runs may still write of their shares raises the floor a grant in the RAM root is weighed against.
// The files are removed with the rest of the run's, a cancelled run's too, and a start removes what a killed server left.
// Bound: a share is no limit, so a run that writes far more can fill the RAM root.
// Its result then says that the free space fell too low, as for any root.
// A run whose files hold more than its share then has the server keep that hub's temporary files on disk until it ends,
// so the caller's repeat of the run has them there.
// A run within its share leaves its hub as it was, and the RAM root is weighed anew for its repeat.
//
// # Farm user
//
// Outside own-user mode the server runs as the farm machine's unprivileged farm user.
// Every run's commands run as that user too.
// The farm machine's setup creates the user, its install directory, its toolchain parent and its RAM root.
// The install directory is the farm user's alone.
// Each runner masks the install directory, which holds the server's binary and release and the disk root.
// It sees of the two roots its own run's files and its peer's caches alone.
// So no run's command reaches the server's own files, another run or another peer's directory.
//
// # Own-user mode
//
// A machine with no farm user serves its peers as the operator's own user, with no root step.
// EnterOwnUser starts the server in a user namespace and a mount namespace of its own.
// The operator's ids and subordinate ranges are mapped there, each to itself, as a rootless container's.
// The server holds capabilities over that namespace alone.
// MountOwnUser covers /srv with a tmpfs there, which needs no right to write /srv, and mounts the RAM root below it.
// It binds the install directory, the toolchain parent and the running lym there too.
// A runner's identity cannot pass the operator's home to reach them.
// The first two lie under the per-user lym state directory and survive the server; the RAM root does not.
// Each peer gets one subordinate id, which its runs run as, with no supplementary group.
// The owner of an empty directory per peer in the install directory is the only record of that id.
// The caches lie in a directory of their own beside the peers' directories in each root, owned by that id.
// A runner masks the operator's home beside what every runner masks,
// and its environment holds nothing of the server's but the PATH.
// The server lays a run's tree out as itself and then hands the run directory to the peer's id.
// A peer's caches are its runs' to write, so the server touches them only as that id, with no capability:
// a link planted there leads it nowhere the run could not go.
// The start probe starts a runner with a subordinate id, the masks and the RAM root.
// A machine that refuses it, or the namespaces, ranges or mapping ahead of it, serves no peer.
// The refusal names the kernel settings, the files and the package to check, and no runner is ever started without them.
// The peer record states the policy, so the farm role and whom it covers hold at every lease here too.
// A release a caller pushes is installed under the lock every install on the machine takes.
// The server then ends, once no run holds slots, and the process that started it restarts as the installed lym.
// Its machine may also install a release by another way, such as a deploy there or a listener of its own hubs.
// The server then holds new grants and restarts so as well.
// It offers that release to each caller that holds an older one.
// Bound: the mode confines the runs, not the server.
// A file outside the operator's home that every user may read stays readable to a run.
//
// # Farm connections
//
// The server takes farm connections on a unix socket in its status directory, and FarmServer connects to it.
// It closes a connection of any user but the one that owns the policy, which the machine's peer service runs as.
// A connection opens with one line, the hub's pairing, and the server answers with one line.
// The pairing names the sender's machine as its peer and the hub's origin repository, and both must be set.
// A hub is told apart by its peer, its short name and its origin.
// So two hubs of different repositories that share a short name are served side by side.
// The names of a hub's own directories in either root hold a digest of its origin beside the short name.
// The connection then carries the hub listener's bytes.
// The server runs the farm end of the handshake with the pairing's token over it, says Hello and serves runs.
// A hub has one connection at a time, and a new one ends the earlier one.
// A pairing is held in memory alone.
// A connection that opens with the hold line in a pairing's place holds every new grant until it closes.
// The server answers it once no run holds slots, and FarmServer.HoldRuns is its client.
// A start removes the pairings an earlier build stored, a `-swapped` start too, and connects to none of their addresses.
//
// # Policy
//
// The server reads a policy file at every lease and at every recheck of a connection.
// A change of the file wakes a recheck, and so does a timer.
// On a farm-user machine it is the file the operator's peer verbs write, in the policy directory.
// A missing or unreadable file covers no peer.
// The policy says whether the machine has a farm role, and holds the farm's pool of run slots.
// It lists the peers that role covers, each with the hubs' origins the peer named.
// A hub of a peer the policy does not cover is still connected, so its listener is told why.
// It is granted no lease.
// A lease is refused at once with the cause and way forward when the machine has no farm role.
// So is one of a peer the role does not cover, and one whose pairing's origin is not among the peer's hubs.
// It is refused too when the machine keeps off the language row the request names, the row of the run's tier.
// A request that names none, as one of an earlier build does, is judged by the pairing's first row.
// The pairing names that row beside its origin.
// The kept-off rows are those of the policy file on a farm-user machine and of the peer record in own-user mode.
// While any row is kept off, a pairing that names no row is refused, as one of an earlier build does.
// The pairing also names the hub's further language rows.
// When every row of the hub is refused, its Provision is answered down with that refusal.
// No toolchain is taken for it.
// Otherwise the hub is served, and its queue report names the refusal of each refused row.
// The queue report of a hub whose every row is kept off names each row's refusal too.
// A lease that waited for the Provision is refused for its own row's cause.
// A grant is admitted again before it is answered.
// A lease queued before a block, a forget or a join that drops the role is therefore released and refused.
// A peer the policy blocks is refused before anything else, and the refusal says so.
// A lease already granted keeps its grant.
// The farm's pool is the policy's slot count while it covers a peer, a count below 1 counting as 1.
// While the policy says gaming mode is on, the pool is at most the slot count it names for that.
// Every peer's runs share it, and no peer has a share of its own.
// Every admission and every Hello reads it again and resizes the pool,
// so a change that raises it grows it at once.
// A pool that shrinks leaves granted runs their slots and grants nothing new until enough of them end.
// A pool above the machine's hardware threads is the operator's choice, and the server serves it.
// The pairing's peer is the one whose key the sender's peer service proved, whatever name the sender gave.
//
// # Entry
//
// The operator's user logs in to the farm user over the machine's own loopback sshd, with a key made for that alone.
// The key's authorized-key line runs the farm user's login as its forced command and admits loopback addresses only.
// That login installs a release itself and hands every other command to `lym farm entry`, which RunEntry serves.
// RunEntry serves the one command the session asked for, which sshd leaves in SSH_ORIGINAL_COMMAND.
// `start` starts the server detached and ends once a server serves, at once when one ran already.
// A server that ends before it serves fails the start with what the server wrote.
// Each start appends the server's output to a log in the install directory.
// `stop` ends the server and returns once its lock is free.
// Any other command is refused with the words that are served.
//
// # Leases
//
// One queue holds the slot requests of every caller, so the farm's slot count holds across them.
// A request waits behind those of a higher priority and those of its own that arrived before it.
// It is granted once it is first and its slots are free, and a grant comes with a new run directory.
// A request that names no slot count asks for the whole pool, and so to have the farm to itself.
// While it waits, no later request passes it but one of farmwire.LockHolderPriority.
// While it runs, no other run starts, also when the pool grows, and the grant tells its caller so.
// A grant names the CPUs and the memory the farm's runs may take then, by which the caller sizes its run.
// A farm with no RAM root refuses instead of granting.
// The caches of the RAM root share one bound, which is DefaultCacheBoundMB by default.
// They are every language's caches, the prebuilt binaries and the log.
// They are also the hubs' tree stores, kept builds and data files.
// The disk root is weighed and trimmed by the same rules, with the differences named here and its own bound.
// A grant that finds them past 80 % of it starts a live trim beside the runs.
// At most one starts per change of the runs that hold slots.
// A live trim removes the least recently used of the items a running run survives losing.
// They are the log, and the Go build cache files and prebuilt binaries no run used since an hour before the oldest grant.
// A build that misses a build cache file builds it again, and Go marks a use of such a file only once it is an hour old.
// On disk it removes any item unused for that long, since each grant marks what it told its run the farm holds.
// The live trim stops at three quarters of the bound, or once no such item is left.
// A grant that finds them over the bound holds every new grant.
// The hold lasts until a live trim brings them under the bound, or until no run holds slots in that root.
// So does a grant that finds the root's free space under its floor.
// The floor is higher for each run that holds slots, since the files of those runs may still grow.
// The RAM root's floor is also higher by what runs on disk may still write of their shares.
// Such a hold also ends when a run's end frees enough space, and either trim then frees what the floor lacks as well.
// The queue report names the hold meanwhile.
// Once no run holds slots in the root, a trim removes their least recently used items.
// It goes on until they hold three quarters of the bound.
// It never removes a binary a live process runs, nor a prebuilt binary a run holds.
// No other item takes a held binary's place, so the caches may then stay over that target.
// A file's last use is its modification time, which Go's build cache and the prebuilt binaries set on a use.
// A module the module cache holds extracted is one item, removed whole, and the log is emptied in place.
// So is a package version of the NuGet global packages folder, and a crate of the cargo directory source.
// Such a directory loses its name before any of its files, so a server that ends meanwhile leaves no part of it held.
// A held dependency is one item too: its marker, removed first, with the parts it lists.
// A clean-up or live trim keeps a listed part that was used too lately for it to take.
// A Python package version for one CPython is one.
// The last use of any dependency is the latest grant that named it, which touches what the cache holds of it.
// A Go module's download files and its extracted directory are both touched.
// A hub's tree store is one item too, removed whole, and its last use is the hub's latest grant in that root.
// So is a kept build, whose last use is when it was kept or last laid out.
// A kept build removed while a run lays it out makes that run build again.
// A hub's data file is an item of its own, whose last use is when it was kept or the latest grant that listed it.
// No item goes while a grant looks up and marks what it holds, so what a grant reports held is there.
// After the trim a root whose free space is still under its floor answers busy; any other is granted.
// A grant names the dependencies of the request that the dependency cache of each one's language lacks:
// the request's language, or the language a dependency names of its own.
// It also names the trees the hub's tree store holds whole, the newest of them first.
// For a request that lists data directories it names the digests of the files the hub's data files lack.
// A request whose data directory or file lies outside its parent, or has no valid digest, is refused.
// It also names how many CPUs the server's processes may use then, and how many the machine runs on.
// The server's runs share its cgroup, so a limit set on that holds them alike.
// A limit that the Windows host of a WSL distribution sets shows in neither count.
// So the grant also says whether the farm runs in such a distribution.
// A Go module needed whole is lacking without its go.mod or its zip in the module cache's download directory;
// any other is lacking without its go.mod.
// A NuGet package lacks its `.nupkg.metadata` file in the global packages folder.
// A Python package lacks its marker in the wheel root, which names its version and the CPython its wheels fit.
// A crate lacks its checksum file in the cargo directory source.
// A request of a language the farm does not run lacks every dependency it names.
// Each caller is sent the queue's state when it connects, before any lease answer, and whenever it changes.
// The state holds the caller's own holders and requests alone, and the slots it can take:
// the farm's less those other peers' runs hold.
// It names the run that has the farm to itself, or waits to, with its peer and hub, whoever's it is.
// It also holds the farm's pool, and the refusal the policy gives the peer, empty while it is admitted.
// A recheck of the policy sends a state only when that refusal, those slots or the pool changed.
//
// # CPUs of a landing
//
// The runs share the farm's CPUs equally until a run of farmwire.LockHolderPriority holds slots.
// Every other run, one that started earlier too, then keeps to a quarter of the CPUs the server may use, at least one.
// Those are the highest-numbered ones, and the landing's runs use them as well as all the others.
// The other runs get all the CPUs back once no such run holds slots.
// The server moves the threads of a run by their CPU affinity, which needs no privilege to widen again.
// A lowered scheduling priority could never be raised without one.
// The affinity holds between runs in any session or cgroup too.
// A thread the run itself pinned to no more CPUs than that quarter stays where it is.
// One pinned to more CPUs than the quarter is narrowed to it during the yield, and gets its pin back after it.
// A give-back that fails is tried again at the next change of the slots.
// Bound: a thread that starts on the whole quarter during the yield gets all the CPUs back.
// That holds also when the thread that started it was pinned.
// A run that asks for the load has the CPUs it was kept off counted as busy with other work.
// Its result names their share when that is more than the share read around the run.
// Its caller so judges its times as those of a run on a loaded farm.
// Bound: CPUs of the other three quarters that the landing leaves idle stay idle.
// Bound: the landing's run is sure of the CPUs the others yield alone, and on a farm of a single CPU none yields.
// Bound: a run given its CPUs back keeps to those the server had then, also when the farm's CPU limit is raised later.
//
// # Status record
//
// The server writes a record of its connected peers and the runs that hold its slots at every change of either.
// Each run carries the sending machine, its hub, the tier and the slot numbers.
// It also carries the start, the sender's expected duration and whether the run has the farm to itself.
// The record names the serial of the release the server runs, the releases it refused and whether it takes an update.
// It also says whether the disk root holds files of a peer.
// The server weighs that anew after each look at its roots, and writes the record when the answer changed.
// The record lies in a directory of its own, outside the install directory and the RAM root, and every runner masks it.
// The peer setup script that `lym peer start` writes makes that directory on a farm-user machine.
// The operator's user reads the record there.
// An own-user server makes it itself under the per-user lym state directory, closed to every other user.
// The record names the server's process, so a reader drops the runs a killed server left in it.
// The `lym farm watch` mode shows the record in a terminal.
//
// # Languages
//
// The farm runs each language whose facts its process was handed through UseLanguages, ahead of any mode.
// The facts name the form of the toolchain's versions, its program's path in a distribution and the run settings.
// It also names the added Go flags, whether a run prebuilds, the system packages, a toolchain kind and a dependency kind.
// The toolchain kind owns its caches among a peer's and the settings it derives at run time.
// .NET's DOTNET_ROOT is one, resolved from the program the run uses.
// The toolchain kind also names the crash reports its runtime writes in a run's temp directory, if any.
// Once a run's commands end, the runner copies such reports into the run's output and names them in the result.
// It bounds how many it takes, so the result still fits in its one frame.
// The toolchain kind also names the directories its program needs in a run's home, which every run's home holds:
// .NET's is the runtime's shared-memory directory, which runtimes that start at once in a fresh home race to create.
// The dependency kind owns the dependency cache, its settings and preparation of a run, and the walk of its items.
// Go's toolchain is a Go distribution with its go binary at `bin/go`.
// Its version is a release as `go env GOVERSION` prints it.
// Its caches are the build cache and the module cache, and its dependency cache is the module cache's download directory.
// .NET's toolchain is a .NET distribution with its `dotnet` host at its root and one SDK, and its version is the SDK's.
// Its cache and dependency cache is one NuGet global packages folder.
// Python's toolchain is a uv-managed CPython install with its interpreter at `bin/python3` and the caller's uv beside it.
// Its version is the interpreter's, `+uv` and uv's, such as 3.12.7+uv0.13.9.
// Its dependency cache is a wheel root: a flat wheel directory, and a marker per package version and CPython.
// A marker lists the wheels of its package version that fit its CPython.
// The node-dist toolchain is an official Node.js distribution with node at the row's program path, and npm beside it.
// Its version is what `node --version` prints, such as v20.11.1, and it keeps no cache of its own.
// The npm-lock dependency cache is an npm cache that holds a content directory alone.
// There each package tarball lies under its SHA-512, where npm's cache reads it by the integrity a lock names.
// The tarball is its own marker, and its modification time its last use.
// The rustup toolchain is a rustup toolchain directory with rustc at the row's program path.
// Its cargo and the caller's cargo-nextest lie beside rustc.
// Its version is rustc's release, a pre-release's commit date after it, `+nextest` and cargo-nextest's version.
// It keeps no cache of its own.
// The cargo-lock dependency cache is a cargo directory source: a directory per crate, `<name>-<version>`.
// A crate's checksum file marks it whole, and its directory's modification time is its last use.
// A dependency kind that keeps its files in the dependency root keeps them in a directory named after the kind.
// uv-lock's wheel root, npm-lock's npm cache and cargo-lock's directory source are such directories.
// The server's start sweeps away a cache directory no kind names any more, such as the wheel root's old place.
// Each language's toolchains sit in a toolchain directory of its own, a distribution per directory,
// and the toolchain parent holds those directories.
//
// # Provisioning
//
// The Hello names the toolchains each language's toolchain directory holds a distribution of,
// those unused for too long left out.
// It also names the Go versions alone.
// It also names the machine's git and tmux version lines.
// It names the packages the dpkg status holds as installed too, of those the caller's last connection asked for.
// Those include its language's own.
// It names the machine's hardware thread count too.
// A connection grants no lease until the caller's Provision is met.
// A Provision may name toolchains of other languages too, and the caller sends the distributions the Hello lacks in turn.
// A toolchain distribution the caller sends is unpacked in a staging directory under its language's toolchain directory,
// and then takes the name of its version and the digest of its content there.
// One whose digest is not the one the caller named is refused.
// So two distributions of one version stand side by side,
// and a run uses the one its own caller's Provision named.
// A run of a version the Provision did not name uses the first distribution held of it.
// One that holds no toolchain program where its language has it is refused.
// A distribution's directory that holds no toolchain program is replaced when the distribution is sent again.
// Its stream may carry regular files and directories alone.
// Whatever the server's umask, its directories and the files their owner may execute become mode 0755,
// and its other files 0644.
// A send of a distribution already kept opens one kept with closed modes the same way.
// A language the farm does not run is refused, as is a version that is no release of the language.
// Servers on one machine may share a toolchain parent, and each live one holds a lock in it shared.
// A start removes the staging directories an earlier server left only when no other live server shares the parent,
// so no server removes a distribution another is still unpacking.
// Two servers never replace a distribution the other just kept.
//
// A distribution no run has used for a week leaves the farm, one under the name an earlier build gave it too.
// Its last use is its directory's modification time.
// A Provision that names it and the start of a run that uses it set that time.
// So does each hourly look of a server, for what the callers connected then were provisioned with.
// A Hello leaves out a distribution past the week,
// so a caller that needs one it provisions sends it again, and the farm keeps it.
// A look closes each connection whose Hello named such a distribution.
// The caller then connects again and reads what is held.
// It leaves one open that has a lease or whose Provision is under way.
// A connection with a lease keeps what its Hello named, since a run of a version its Provision did not name may use it.
// Two looks in a row leave the distribution in place, and the next one removes it.
// Any other server on the parent looks meanwhile, and keeps what its own callers need by setting the last use.
// A start with no other live server on the parent removes such distributions at once, since no caller is connected.
// A link in a toolchain directory is left alone.
// Bound: a server of a build that sets no last use may lose a distribution its runs use to one that shares its parent.
//
// The server installs no package, since an install needs root.
// The farm machine's peer setup script installs git, tmux and the packages of the hubs its peers named.
// `lym peer start` writes and prints that script.
// A package a hub adds later reaches the farm machine over the link from the hub's machine.
// The caller names each package of a library that a toolchain of its languages loads at run time.
// ICU is one, for .NET.
// A Provision that finds a package of those the machine lacks logs it and serves without it.
// A git or tmux below the floor the options name fails the Provision.
// A Provision that fails refuses every lease of its connection, and the farm's answer names the cause.
// When a distribution the caller sent was refused, the farm closes the connection after a wait,
// so the caller connects again and sends the distribution anew.
// The wait grows with each refusal in a row up to a ceiling, so a lasting fault has the distribution sent seldom.
// It starts over once a Provision keeps all that was sent.
// No provision starts while an update is put in place, and the update waits for those in progress.
// A provision that arrives meanwhile waits for the update to end, and fails once the server ends first.
//
// # Runs
//
// A started run's data frames carry its tree, ended by an empty run end frame.
// An unpack that lags never holds back the other runs' frames.
// When the request names a dependency stream, that stream comes first, of the length it names.
// Its files are kept in the dependency cache of the run's language, and a file the cache holds already stays.
// The request's dependency streams of other languages follow in order, each kept in its own language's cache.
// A file that marks a NuGet package, Python package version or crate whole is kept after the stream's other files,
// so a run that reads the cache meanwhile never takes a part of a package for the whole.
// A file its owner may execute is kept executable by every user.
// A dependency stream that holds anything but the language's dependency files, or ends short, refuses the tree.
// The contents of the data files the request names as sent come next, each kept in the hub's store under its digest.
// A content that does not match its digest, or that belongs to no file the lease lists, refuses the tree.
// Each data directory of the lease is then laid out below the run's home, for a follow-up run and a kept build alike.
// Its files are copies, and no run sees the store, so a run that writes one changes nothing the next run reads.
// A file the store lost meanwhile refuses the tree, so no command runs without its files.
// A request that names no base tree sends the tar stream of the whole tree next.
// One that names a base tree sends a pack of tree objects next, which the hub's tree store keeps.
// The base tree is then checked out of the store, which lists it as held from then on.
// The checkout converts no line ending or other content, whatever the tree's `.gitattributes` ask for.
// The caller sends each file whose bytes differ from its blob, so the run's files have the bytes of the caller's.
// The paths the request names as removed are removed,
// and a tar stream of the files that differ is unpacked over the tree.
// Each hub's tree store is a repository in its peer's directory, and it holds no commit.
// A checkout that fails in the store removes it, so the next run makes it anew.
// While another granted lease was told which trees it holds, only its list is emptied;
// the last of those leases to end removes it.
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
// A request may ask about one file of the tree, and the result says when the tree lacks it after the commands.
// The runner looks for it below the tree alone, and a file it cannot look for is not said to be missing.
// A run whose request names the JUnit results format sends back its JUnit file of at most 32 MiB.
// The file travels in results chunks ahead of the run's end frame.
// The file is junit.xml in the run's temporary directory, outside its tree,
// and a file that is missing, linked, of another kind than a regular file or larger sends nothing.
// A result that names files the commands wrote in the tree sends them back in written chunks.
// The farm reads them as the run's identity and sends at most farmwire.MaxWrittenBytes of them.
// A file that is missing, linked, of another kind than a regular file or past that bound sends nothing.
// A run during which a root it writes in ran short of free space has that in its result.
// Its build may have been cut short.
// Every Go build cache entry written since its start is then dropped, and its build is not kept.
// A failed run whose output has a build step's parse error inside a file only the go command writes has it in its result.
// Such a file is one cgo generates or an object of the Go build cache.
// The entries that lead to the damaged object are then dropped, or every entry when the message does not name the object,
// so the next run builds it anew.
// A result names the CPUs the run had, read before and after it, the fewer of the two.
// When the request asks for the load, the result also holds the busy share of the time of the CPUs the runs may use.
// The farm reads it for a second before the runner starts and a second after it ended, and names the larger share.
// CPUs of a landing above says what it names for a run that yielded.
// A run that has no result gets an empty one: its tree was refused, its runner did not start or gave none,
// or the run was cancelled.
// A cancel, a lost connection or an overdue runner kills the runner, which is the init of its PID namespace.
// That ends every process in the namespace, whatever group or environment it has.
// A runner is overdue once it has outlived its commands' timeout, twice the request's grace and a time to start in.
// The run directory is emptied only once the runner has ended and its namespace is empty.
// The lease then keeps its slots and directory, and a further run request of it runs there as a follow-up run.
// The caller's cancel of the lease, or the end of its connection, removes the directory and releases the slots.
//
// # Runner
//
// A runner is a process of the server's own binary, so it carries the same guard code as the caller's build.
// The server starts it in new network, PID and mount namespaces inside a user namespace of their own.
// That user namespace maps the server's uid and gid, and lets a server without root make the others.
// Every mount of its mount namespace is private, so no mount it makes reaches the server.
// As its PID namespace's init it takes the mount steps, which PrepareRunNamespace holds.
// They mount a fresh /proc and an empty tmpfs over each masked path, the server's own files among them.
// They lay an empty tmpfs over the RAM root too and bind there the run's directory and each of its peer's caches.
// A run so finds its directory directly below the RAM root, which keeps the unix socket paths in it short.
// Every run finds it under the same name, so a kept build that stores the path of its tree names the later run's own.
// A temporary directory that lies in the other root is bound at its place in the run's directory.
// They cover the directory of the files ssh's system config includes with a tmpfs of copies that the run's user owns.
// In the runner's user namespace a root-owned file reads as owned by the overflow uid.
// ssh refuses an included file of an owner other than root or its own user.
// They remount /, every disk mount and each copy read-only with bind remounts, and bring loopback up.
// A request that names the JUnit results format gets the JUnit file's path in every command's environment.
// The variable that holds it is farmwire.JUnitFileEnv.
// When the request also carries a results config file, the runner writes it beside the JUnit file.
// Each farmwire.JUnitFilePlaceholder of its text becomes the JUnit file's path.
// The variable farmwire.ResultsConfigEnv names the written file.
// A config file whose name is no plain base name, or is the JUnit file's, refuses the run.
// The run's own settings win over a sent entry of those names.
// It then sets its core file size to 1, soft and hard, as the server sets its own.
// The kernel ignores a limit of 0 for a core dump piped to a helper but aborts any dump at 1.
// A runner that may not raise its hard limit ends before any command.
// Only the test-only mode keeps a hard limit below 1 as both limits instead.
// It then sets no_new_privs and installs a seccomp filter, which every process of the run inherits.
// The filter refuses a vsock socket, the transport to the Windows host.
// It also refuses io_uring_setup, whose rings can create sockets past the filter.
// It refuses every system call of a foreign ABI as well.
// The filter is built for amd64 and arm64; on another architecture the runner ends before any command.
// Bound: no test issues a call of another audit architecture, such as i386's int 0x80.
// A Go program cannot make such a call without assembly.
// On amd64 a probe row issues an x32 call.
// It keeps the core file size at 1: a command that sets it, such as `ulimit -c 0`, succeeds and leaves it at 1.
// It then clears its ambient capabilities, so the run's processes start with no capability and cannot unmount a mask.
// It leaves the session keyring its server was started with for an empty one.
// A runner started as the start probe ends there.
// Any other then starts the commands' process.
// That process starts without any run marker the runner inherited.
// A pid repeats across PID namespaces, so an inherited marker could name its own pid,
// and the process cap of its run would then count and kill it.
// It reaps every orphan of the namespace.
// A step that fails ends the runner before any command.
// When the kernel refuses the runner a user namespace of its own, its namespaces sit in the server's.
// Only a server that holds the capabilities can make them there, as a test's server does.
// A start that fails there too reports both starts' errors.
// In the test-only mode each read-only path the test names is first bound onto itself, standing in for a disk mount.
// A directory the test names writable is bound so too and stays writable, also below such a path or on a disk.
// A test's commands leave files there for the test; no runner outside that mode has such a directory.
// The commands' process reads one run request from its input.
// It hands the request's commands and the run's tree to the Jobs of its options as one job.
// The job interface also removes a prebuilt binary and tells its hold file, for the trim.
// The process's temp directory is the one its options name, never the system's.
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
// Those hold every variable the gate set, and the caller's LANG, LC_* and TZ variables.
// A run so has the caller's locale and time zone.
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
// They name it as RestorePackagesPath too, which wins over a project's own property of that name.
// They keep NuGet's other caches in the run's temp directory.
// They also turn off telemetry, first-run notices, the developer certificate, workload notices and build node reuse.
// They turn off NuGet's vulnerability audit too.
// A .NET runtime that crashes writes a crash report of its threads' stacks in the run's temp directory, and no dump.
// A .NET restore so takes its packages from the global packages folder alone, since the run reaches no feed.
// A Python run's settings make uv offline, with the run's interpreter and its cache in the run's temp directory.
// The uv-lock kind's settings name the wheel root's wheel directory as uv's find-links directory.
// An install so takes its wheels from there alone.
// A dependency kind may ready a run before its first command, in the run's own directories, and set entries of its own.
// The npm-lock kind makes the run's own npm cache in the run's temp directory and names it as npm_config_cache.
// That cache's content directory is a link to the farm's.
// An offline npm install so reads the farm's tarballs and writes its index and temporary files in the run alone.
// The cargo-lock kind makes a directory source in the run's temp directory.
// It holds a link to each crate the run's lease names that the farm holds whole.
// It makes the run's cargo home there too, whose config replaces crates.io with that source, and names it as CARGO_HOME.
// A Rust run's settings set cargo offline, so its builds read the farm's crates alone.
// The override set removes the session bus variables, which a sent entry could still carry.
// A command that sees one starts in a scope of that bus, which the farm has none of.
// The override set removes GOTMPDIR too, so a sent one cannot point a run's temp files outside the run.
// A sent entry or a tier env entry for any of these is overridden.
// The spawn lines of the build and the commands name the tier alone, with no directory, path or command.
// Every run of a peer shares that peer's caches.
// A prebuild builds lym with go, so a run of another language that asks for one is refused.
// The commands' process holds an exclusive lock on the run's one slot file, in the run's directory.
// The run's tree is a bare repository in no hub, so a nested gate call there takes no slot,
// and the run's own slot on the server bounds it.
// The input's end ends the commands' process tree, and a run ended so has no result.
// A run whose toolchain, or extra toolchain, its language's toolchain directory lacks is refused before anything runs.
// So is a run of a language the farm does not run,
// and a run that names no version on a machine with no program of its language on its PATH.
package farmserve
