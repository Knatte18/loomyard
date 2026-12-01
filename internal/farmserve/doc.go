// doc.go carries the package-level doc comment for internal/farmserve.

// Package farmserve is the farm side of the gate farm.
// Its serve mode is the server on the farm machine that dials each paired hub's listener and holds a connection to it.
// Its runner mode runs one attempt of a tier in a run directory.
//
// # Lock and pid file
//
// One server runs per install directory.
// Run takes an exclusive lock there before it reads anything, and then writes its pid to a file beside the lock.
// A start that finds the lock held reads no pairing and returns ErrRunning.
// The error names the holder's pid and the command that stops it.
//
// # RAM root
//
// The files of a run live in a tmpfs the server mounts, once it holds its lock.
// A tmpfs a killed server left mounted there is resized and reused.
// Everything in it but the prebuilt binaries and the Go caches is removed.
// A resize below what it holds is refused by the kernel and leaves the old size.
// Each run has a directory of its own in the root, deleted whole when the run is over.
// A server that cannot mount the root, such as one not run as root, serves without it.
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
// A pass in which no candidate completes the handshake waits out a doubling backoff.
//
// # Leases
//
// One queue holds the slot requests of every caller, so the farm's slot count holds across them.
// A request waits behind those of a higher priority and those of its own that arrived before it.
// It is granted once it is first and its slots are free, and a grant comes with a new run directory.
// A farm whose RAM root is short of free space answers busy, and one with no root refuses, instead of granting.
// The Go caches in the root only grow, so a root they fill stays busy until they are removed.
// Each caller is sent the queue's state when it connects and whenever it changes.
//
// # Runs
//
// A started run's data frames are the tar stream of its tree, ended by an empty run end frame.
// They are spooled to disk, so an unpack that lags never holds back the other runs' frames.
// The unpack writes only below the run's tree, whatever the stream holds, and the tree becomes an empty repository.
// A runner then runs the request, and its result is the body of the run end frame the farm sends.
// A run that has no result gets an empty one: its tree was refused, its runner did not start or gave none,
// or the run was cancelled.
// A cancel, a lost connection or an overdue runner kills the runner, which is the init of its PID namespace.
// That ends every process in the namespace, whatever group or environment it has.
// The runner's end is waited for, and the kernel ends it only once its namespace is empty;
// only then are the run directory removed and the slots released.
//
// # Runner
//
// A runner is a process of the server's own binary, so it carries the same guard code as the caller's build.
// The server starts it in new network, PID and mount namespaces, with no user namespace in production.
// Go makes every mount of its mount namespace private before it runs, so no mount it makes reaches the server.
// As its PID namespace's init it takes the mount steps, which PrepareRunNamespace holds.
// They mount a fresh /proc and an empty tmpfs over each masked path.
// They remount / and every disk mount read-only with bind remounts, and bring loopback up.
// It then starts the commands' process as the run user with no supplementary group.
// It reaps every orphan of the namespace.
// A step that fails ends the runner before any command.
// In the non-root mode the namespaces sit in a further user namespace mapped to the server's uid.
// When the kernel refuses one, they sit in the server's own.
// Each read-only path the test names is first bound onto itself, standing in for a disk mount.
// The commands' process reads one run request from its input and runs the request's commands in the run's tree.
// The commands run under the guards and the timeout the request sends, with its grace added.
// It replaces each command's HOME, TMPDIR, PATH, Go caches and run markers, so none points outside the run.
// The Go build and module caches sit in the RAM root, so every run shares them.
// It holds the one slot of a pool in the run's directory.
// The run's tree is a bare repository in no hub, so a nested gate call there takes no slot,
// and the run's own slot on the server bounds it.
// The input's end ends the commands' process tree, and a run ended so has no result.
// A machine with no go on its PATH refuses every run before anything runs.
package farmserve
