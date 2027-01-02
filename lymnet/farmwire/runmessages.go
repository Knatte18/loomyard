// runmessages.go declares a tier run's lease, request, result and queue messages, and the unix socket's envelope.

package farmwire

import "time"

// ResultsJUnit is the results format of a run that wants one JUnit XML file back.
const ResultsJUnit = "junit"

// The variables of a run's environment that a gate call reads too.
const (
	// GateSlotEnv carries the lock path of the slot a gate run holds.
	GateSlotEnv = "LYM_GATE_SLOT"
	// GateProcessEnv carries the pid of the process that started a run's tests.
	GateProcessEnv = "LYM_GATE_TEST_PID"
)

// RunEnv is set to 1 in the environment of every command a farm run starts,
// so a test can tell that it runs inside a farm run's sandbox.
const RunEnv = "LYM_FARM_RUN"

// JUnitFileEnv names the variable that holds the path of a run's JUnit results file on the farm.
// The command line of a run that asks for the file refers to the variable.
const JUnitFileEnv = "LYM_JUNIT_FILE"

// ResultsConfigEnv names the variable that holds the path on the farm of the results config file a run's request carries.
// The command line of a run whose test runner reads the JUnit file's path from such a file refers to the variable.
const ResultsConfigEnv = "LYM_RESULTS_CONFIG_FILE"

// JUnitFilePlaceholder stands, in the text of a results config file, for the path of the run's JUnit file on the farm.
const JUnitFilePlaceholder = "{junit_file}"

// The bounds on the files a RunResult names in Written, which keep the result inside the one frame it travels in.
const (
	// MaxWrittenNamed is the most files the result names.
	MaxWrittenNamed = 200
	// MaxWrittenNamedBytes is the most bytes the names take together.
	// Each name counts as its JSON string and the comma after it.
	MaxWrittenNamedBytes = 16 << 10
)

// WrittenChunk carries one piece of a file a run's commands wrote in its tree, of at most MaxChunkBytes.
// A file of no bytes travels as one chunk with no data and Last set.
type WrittenChunk struct {
	// Path is the file's slash path below the run's tree, as the run's RunResult names it in Written.
	Path string `json:"path"`
	// Mode holds the file's permission bits.
	Mode uint32 `json:"mode"`
	// Offset is where Data starts in the file.
	Offset int64  `json:"offset"`
	Data   []byte `json:"data"`
	// Last marks the file's final piece.
	Last bool `json:"last"`
}

// ResultsConfig is a config file the farm writes beside a run's JUnit file before the run's first command.
// A test runner that takes its JUnit file's path from a config file alone reads it.
type ResultsConfig struct {
	// Name is the file's base name.
	Name string `json:"name"`
	// Text is the file's content, with each JUnitFilePlaceholder standing for the JUnit file's path.
	Text string `json:"text"`
}

// Storage says where a farm keeps the files of a hub's runs and the caches they use.
// The empty Storage comes from an end of an earlier build, whose runs lie in RAM.
type Storage string

// The places a farm keeps a hub's files in.
const (
	StorageDisk Storage = "disk"
	StorageRAM  Storage = "ram"
)

// LockHolderPriority is the LeaseRequest.Priority of a run whose landing holds a parent lock.
// Such a request alone passes one that already waits for every slot.
// While it holds slots, every run of a lower priority yields the farm's CPUs to its runs.
const LockHolderPriority = 2

// LeaseRequest asks the farm for slots for one run.
type LeaseRequest struct {
	// RunID is picked by the caller, and every run frame of this run carries it.
	RunID uint32 `json:"run_id"`
	// Slots is how many slots the run asks for; 0 asks for every slot, and to have the farm alone.
	Slots int `json:"slots"`
	// Priority is the caller's slot priority as a number; the farm serves a higher one first.
	Priority int `json:"priority"`
	// ExpectedSeconds is how long the run is expected to take; 0 when the caller knows no figure.
	ExpectedSeconds int `json:"expected_seconds"`
	// Worktree is the root of the caller's worktree, which the farm's queue report shows.
	Worktree string `json:"worktree"`
	// Tier is the label of the run's test tier, which the farm's queue report shows.
	Tier string `json:"tier"`
	// Language is the language of the caller's runs, whose dependency cache Dependencies are looked up in.
	Language Language `json:"language"`
	// Dependencies are the dependencies the caller's worktree names, which the run's builds may need.
	// They include the module versions of the go.sum of each module of the worktree.
	// They include the NuGet packages of the projects the run reaches and the crates of its Cargo.lock.
	// A Rust run's cargo reads the crates named here alone.
	// A dependency that names its own Language is one of a language whose toolchain the run gets beside its own.
	Dependencies []Dependency `json:"dependencies"`
	// Peer is the caller's name for the peer whose farm the run is for, which a listener reads on its unix socket.
	// Empty names the listener's first peer, and the request a farm gets names none.
	Peer string `json:"peer,omitempty"`
	// Storage is where the caller's hub wants its files kept; empty from a caller of an earlier build, which gets RAM.
	Storage Storage `json:"storage,omitempty"`
	// Row is the language row of the run's tier, which a farm that keeps rows off holds against its own list.
	// Empty, as from a caller of an earlier build, stands for the row of the hub's pairing.
	Row string `json:"row,omitempty"`
	// Data lists the directories below the caller's home that the run needs, which the farm lays out below the run's home.
	// The caller judges by LeaseAnswer.KeepsData whether the farm knows such directories.
	Data []DataDir `json:"data,omitempty"`
}

// DataDir is one directory below the caller's home, with every entry of it that travels.
type DataDir struct {
	// Path is the directory's slash path below the home.
	Path  string     `json:"path"`
	Files []DataFile `json:"files"`
}

// DataFile is one file or symbolic link of a DataDir.
type DataFile struct {
	// Path is the entry's slash path below its directory.
	Path string `json:"path"`
	// Size is the file's length in bytes, and Digest the SHA-256 of its content in lowercase hex; a link has neither.
	Size   int64  `json:"size,omitempty"`
	Digest string `json:"digest,omitempty"`
	// Executable says the file's owner may execute it.
	Executable bool `json:"executable,omitempty"`
	// Link is the text of a symbolic link, empty for a file.
	Link string `json:"link,omitempty"`
}

// LeaseAnswer is the farm's grant or refusal of a lease request.
type LeaseAnswer struct {
	RunID   uint32 `json:"run_id"`
	Granted bool   `json:"granted"`
	// Slots is how many slots were granted.
	Slots int `json:"slots"`
	// Machine is the farm's machine name.
	Machine string `json:"machine"`
	// Tree is the absolute path on the farm of the directory the run's files are unpacked into.
	Tree string `json:"tree"`
	// Refusal is why the lease was not granted; a farm short of free space says it is busy.
	Refusal string `json:"refusal"`
	// MissingDependencies are the dependencies of the request that the farm's dependency cache of its language lacks.
	// The caller sends them at the start of the run's data.
	MissingDependencies []Dependency `json:"missing_dependencies"`
	// Trees are the trees the farm's store of the caller's hub holds whole, newest first.
	// A run sends a pack of the objects of its base tree that these trees do not reach.
	Trees []string `json:"trees"`
	// CPUs are the CPUs the farm's runs may use as the lease is granted, by which the caller sizes a run's parallelism.
	CPUs CPUs `json:"cpus,omitzero"`
	// Storage is where the run's files lie: in RAM for a request for disk on a machine that allows none.
	// The temporary files of a run on disk may lie in RAM all the same.
	// It is empty in a refusal, and from a farm of an earlier build, which knows RAM alone.
	Storage Storage `json:"storage,omitempty"`
	// KeepsData says the farm lays the request's data directories out below the home of each run of the lease.
	// It is false for a request that lists none, and from a farm of an earlier build, which drops the list unread.
	KeepsData bool `json:"keeps_data,omitempty"`
	// MissingData holds the digest of each file of the data directories that the farm's store of the hub lacks, each once.
	MissingData []string `json:"missing_data,omitempty"`
	// MemoryRoomMB is how much memory, in MB, the farm's runs may still take as the lease is granted.
	// It is 0 from a farm that no memory limit holds, and from one of an earlier build, which does not tell.
	MemoryRoomMB int64 `json:"memory_room_mb,omitempty"`
	// Alone says no other run holds a slot of the farm from the grant until the lease ends.
	// It is false for a request that names a slot count, and from a farm of an earlier build, which does not tell.
	Alone bool `json:"alone,omitempty"`
}

// CPUs says how many of a farm machine's CPUs its runs may use.
// The zero CPUs says nothing, as a farm that names none does.
type CPUs struct {
	// Allowed is how many CPUs the runs' processes may use, and Online how many the machine's kernel runs on.
	Allowed int `json:"allowed"`
	Online  int `json:"online"`
	// InWSL says the machine is a WSL distribution, whose Windows host may hold it to fewer CPUs unseen by its kernel.
	InWSL bool `json:"in_wsl,omitempty"`
}

// Held reports whether the machine's kernel holds the farm's runs to fewer CPUs than it runs on.
func (c CPUs) Held() bool { return c.Allowed < c.Online }

// TierCommand is one rendered shell command of a run.
type TierCommand struct {
	// Line is the shell line.
	Line string `json:"line"`
	// Dir is the directory the shell runs in.
	Dir string `json:"dir"`
	// Env holds entries of this command alone, which replace the run's entries of the same names.
	Env []string `json:"env,omitempty"`
}

// RunRequest tells the farm what to run in a leased run, with the bounds the commands run under.
type RunRequest struct {
	// Tier is the label of the run's test tier.
	Tier string `json:"tier"`
	// Commands run in this order.
	Commands []TierCommand `json:"commands"`
	// Env holds the environment entries every command's shell gets.
	Env []string `json:"env"`
	// BusyQuitSeconds is the CPU watchdog's busy window.
	BusyQuitSeconds int `json:"busy_quit_seconds"`
	// MemoryQuitBytes is what a test binary's process tree may hold before the memory guard kills it.
	MemoryQuitBytes int64 `json:"memory_quit_bytes"`
	// SamplePeriod is how often the guards sample the commands' processes.
	SamplePeriod time.Duration `json:"sample_period_ns"`
	// Watching turns the CPU watchdog on.
	Watching bool `json:"watching"`
	// MemoryGuarding turns the memory guard on.
	MemoryGuarding bool `json:"memory_guarding"`
	// PipeWaitDelay is how long a command's output is still read after its shell exits.
	PipeWaitDelay time.Duration `json:"pipe_wait_delay_ns"`
	// TimeoutSeconds is the run's timeout.
	TimeoutSeconds int `json:"timeout_seconds"`
	// GraceSeconds is how much longer than the timeout the farm waits before it ends the run.
	GraceSeconds int `json:"grace_seconds"`
	// Prebuild asks for the program under test to be built once, before the commands.
	Prebuild bool `json:"prebuild"`
	// PrebuildParallel is the `-p` value of that build.
	PrebuildParallel int `json:"prebuild_parallel"`
	// Revision is the caller's commit, which the build records since the farm's repository has none.
	Revision string `json:"revision"`
	// Modified reports uncommitted changes in the caller's worktree, which the build records too.
	Modified bool `json:"modified"`
	// InfoExclude holds the patterns of the caller's `info/exclude` file.
	InfoExclude []string `json:"info_exclude"`
	// ExcludesFile holds the patterns of the caller's `core.excludesFile`; empty when it is unset.
	ExcludesFile []string `json:"excludes_file"`
	// Toolchain is the toolchain the run's builds and commands use, from the farm's toolchain directory of its language.
	// An empty version uses the language's toolchain on the farm server's PATH.
	Toolchain Toolchain `json:"toolchain"`
	// ExtraToolchains are toolchains of other languages, from the farm's toolchain directories of theirs.
	// The run's PATH holds their programs' directories after Toolchain's, and the run gets their languages' settings too.
	ExtraToolchains []Toolchain `json:"extra_toolchains"`
	// DependencyBytes is the length of the tar stream of dependency files that opens the run's data, before its tree;
	// 0 when no dependency travels.
	// Its paths lie below the dependency file root of the toolchain's language.
	DependencyBytes int64 `json:"dependency_bytes"`
	// ExtraDependencies are the dependency streams of other languages, which follow that stream in this order.
	ExtraDependencies []DependencyStream `json:"extra_dependencies"`
	// SentData holds the digests of the data files whose contents follow the dependency streams, one after another.
	// Each is one of the lease request's Data, which gives its length.
	SentData []string `json:"sent_data,omitempty"`
	// BaseTree is the tree of the caller's commit, which the farm checks out of its store of the hub's trees;
	// empty when the run's data carries every file of the tree as a tar stream.
	BaseTree string `json:"base_tree"`
	// PackBytes is the length of the pack of objects of BaseTree that the store lacks, which follows the data files;
	// 0 when no pack travels.
	PackBytes int64 `json:"pack_bytes"`
	// Removed holds the slash paths of BaseTree's files that the caller's worktree lacks, which the farm removes.
	Removed []string `json:"removed"`
	// BuildKey names the caller's build, the first of Commands, by a key the caller draws once per gate call;
	// empty when the run has no build.
	// Once that command passed, the farm keeps the run's tree as it stood then, under the key, for the caller's hub.
	// A later run of a key the farm keeps starts from that tree in place of the one it sends, and skips its first command.
	BuildKey string `json:"build_key,omitempty"`
	// ResultsFormat names the tier's results format, empty for none.
	// The JUnit format asks the farm to set JUnitFileEnv to a file outside the tree.
	// The farm sends that file back in ResultsChunk frames ahead of the run's end frame.
	ResultsFormat string `json:"results_format,omitempty"`
	// ResultsConfig is the config file the farm writes beside the JUnit file and names in ResultsConfigEnv;
	// nil for a run whose words name the JUnit file itself.
	// The farm reads it only for a request that names the JUnit format.
	ResultsConfig *ResultsConfig `json:"results_config,omitempty"`
	// MeasuresLoad asks the farm to read the load of its CPUs just before the commands and just after them.
	MeasuresLoad bool `json:"measures_load,omitempty"`
	// KeepGoing asks the farm to run the later commands after one that failed, bar a failed build of BuildKey.
	// A farm of an earlier build stops at the first that failed.
	KeepGoing bool `json:"keep_going,omitempty"`
	// AskedFile is the slash path below the tree of a file the caller asks about, empty for none.
	// The result says whether the tree lacks it once the commands ended.
	AskedFile string `json:"asked_file,omitempty"`
}

// AsksForJUnitFile reports whether the request names the JUnit results format.
func (r RunRequest) AsksForJUnitFile() bool {
	return r.ResultsFormat == ResultsJUnit
}

// DependencyStream is one tar stream of dependency files of a run's data.
// Its paths lie below the dependency file root of its language.
type DependencyStream struct {
	Language Language `json:"language"`
	// Bytes is the stream's length.
	Bytes int64 `json:"bytes"`
}

// GuardKill is one kill by the farm's memory guard.
type GuardKill struct {
	// Line is the line the guard printed for the kill.
	Line string `json:"line"`
	// SlicePressure is set when other load drove the kill, so it judged no code.
	SlicePressure bool `json:"slice_pressure"`
	// Binary is the killed test binary's file name; a farm of an older build sends none.
	Binary string `json:"binary"`
	// PID is the killed binary's pid on the farm.
	PID int `json:"pid"`
	// Dir is the binary's working directory on the farm, empty when it could not be read.
	Dir string `json:"dir"`
	// Filter is the binary's -test.run value, empty when it was given none.
	Filter string `json:"filter"`
	// HeldMB is the resident memory, in MB, that the binary and the processes it started held together when killed.
	HeldMB int64 `json:"held_mb"`
}

// MaxPeakDirBytes is the most bytes the directories of a RunResult's MemoryPeaks take together.
// Each counts as its JSON string, the value and the characters between them.
// The bound keeps the result inside the one frame it travels in.
const MaxPeakDirBytes = 16 << 10

// MemoryPeaks is the most resident memory the processes of one command held at one reading, in MB, rounded up.
type MemoryPeaks struct {
	// DirsMB holds what the test binaries started in a directory held at once, by the directory's slash path below the tree.
	DirsMB map[string]int64 `json:"dirs_mb,omitempty"`
	// Unnamed counts the directories left out for the bound on their bytes, which are those that held the least.
	Unnamed int `json:"unnamed,omitempty"`
	// TreeMB is what the command and every process it started held together.
	TreeMB int64 `json:"tree_mb,omitempty"`
	// Missing says why the command has no reading, empty for one that has.
	Missing string `json:"missing,omitempty"`
}

// RunResult is how a run ended on the farm: the exit code and the facts only the farm can observe.
type RunResult struct {
	// Started reports whether the commands started.
	Started bool `json:"started"`
	// ExitCode is the first failed command's, 0 when every command passed.
	ExitCode int `json:"exit_code"`
	// GuardKills holds the memory guard's kills.
	GuardKills []GuardKill `json:"guard_kills"`
	// ProcessCap is the process cap's line once it killed the run's processes, empty otherwise.
	ProcessCap string `json:"process_cap"`
	// MemoryCap is the line of a kernel kill at the memory cap the farm's runner itself sits under, empty otherwise.
	MemoryCap string `json:"memory_cap"`
	// TimedOut reports that the farm's timeout fired.
	TimedOut bool `json:"timed_out"`
	// StrayFiles is the line naming files the commands left in the tree, empty when they left none.
	StrayFiles string `json:"stray_files"`
	// LowFreeSpace reports that the free space for run files fell too low during the run.
	LowFreeSpace bool `json:"low_free_space"`
	// CacheFault is the failed build step's message naming a damaged file of the farm's own build cache, empty for none.
	// The farm tries to drop the damaged entries before it sends the result; a drop that fails is only logged there.
	CacheFault string `json:"cache_fault,omitempty"`
	// Refusal is why the run could not start, empty for a run that did.
	Refusal string `json:"refusal"`
	// The timings are the seconds spent unpacking the tree, on the prebuild and in the commands.
	UnpackSeconds   float64 `json:"unpack_seconds"`
	PrebuildSeconds float64 `json:"prebuild_seconds"`
	CommandSeconds  float64 `json:"command_seconds"`
	// BuildReused reports that the run started from the tree a kept build left, and skipped its build.
	BuildReused bool `json:"build_reused,omitempty"`
	// CrashReports names the crash reports of the run's crashed runtimes that the run's output holds.
	// The farm bounds how many it takes, so there may be more than it names.
	CrashReports []string `json:"crash_reports,omitempty"`
	// ExtraToolchains are the toolchains of other languages whose programs the run's PATH held beside its own toolchain's.
	// The caller judges by them which programs a skipped test found missing though the run had them.
	ExtraToolchains []Toolchain `json:"extra_toolchains,omitempty"`
	// Written are the slash paths below the tree of the files the commands wrote there, sorted:
	// the files that are new or changed and that the run's exclude patterns do not ignore.
	// It names at most MaxWrittenNamed files, and their names take at most MaxWrittenNamedBytes together.
	// WrittenUnnamed counts the rest.
	// The farm sends the files it names in WrittenChunk frames ahead of the run's end frame.
	Written        []string `json:"written,omitempty"`
	WrittenUnnamed int      `json:"written_unnamed,omitempty"`
	// WrittenUncarried counts the changes in the tree that Written cannot hold:
	// the files the commands deleted, and the new or changed entries that are no regular file.
	WrittenUncarried int `json:"written_uncarried,omitempty"`
	// WrittenUnknown reports that the tree's files could not be listed, so what the commands wrote there is not known.
	WrittenUnknown bool `json:"written_unknown,omitempty"`
	// CPUs are the fewest CPUs the farm read the run to have.
	// The caller judges the run's CPU time by them.
	// They count those the run yielded to a landing.
	CPUs CPUs `json:"cpus,omitzero"`
	// BusyShare is the share, from 0 to 1, of the time of the CPUs the run may use that other work kept busy.
	// It is the larger of those read just before and just after a run whose request asks for it.
	// For a run that yielded CPUs to a landing it is at least the share of them it yielded.
	// It is 0 when none was read, as from a farm of an earlier build.
	BusyShare float64 `json:"busy_share,omitempty"`
	// AllRan reports that every command ran to its own end, passing or failing.
	// It is false from a farm of an earlier build, which does not tell.
	AllRan bool `json:"all_ran,omitempty"`
	// AskedFileMissing reports that the tree lacked the request's AskedFile once the commands ended.
	// It is false when the farm could not tell, and from a farm of an earlier build, which does not look.
	AskedFileMissing bool `json:"asked_file_missing,omitempty"`
	// MemoryPeaks holds the most memory each command that started held, in the order of the commands.
	// It is empty for a run without the memory guard, and from a farm of an earlier build.
	MemoryPeaks []MemoryPeaks `json:"memory_peaks,omitempty"`
}

// QueueHolder is one run that holds or waits for slots on the farm.
type QueueHolder struct {
	RunID    uint32 `json:"run_id"`
	Worktree string `json:"worktree"`
	Tier     string `json:"tier"`
	Priority int    `json:"priority"`
	// Since is when a holding run started, or when a waiting request arrived.
	Since time.Time `json:"since"`
	Slots int       `json:"slots"`
	// ExpectedSeconds is how long the run is expected to take; 0 when unknown.
	ExpectedSeconds int `json:"expected_seconds"`
	// Alone says the run asked for every slot, and so to have the farm to itself.
	// It is false from a farm of an earlier build, which does not tell.
	Alone bool `json:"alone,omitempty"`
}

// AloneRun is a run that has the farm to itself, or waits to.
type AloneRun struct {
	// Peer is the machine that sent the run, and Hub that machine's hub.
	Peer string `json:"peer"`
	Hub  string `json:"hub"`
	Tier string `json:"tier"`
	// Waiting says the run has not started, and holds back every later request but those of LockHolderPriority.
	Waiting bool `json:"waiting,omitempty"`
	// Since is when the run started, or when its request arrived for one that waits.
	Since time.Time `json:"since"`
	// ExpectedSeconds is how long the run is expected to take; 0 when unknown.
	ExpectedSeconds int `json:"expected_seconds,omitempty"`
}

// QueueReport is the state of the farm's slots, from which a caller judges how long a new request would wait.
type QueueReport struct {
	// Slots is the slots this connection's peer can take now.
	Slots   int           `json:"slots"`
	Holders []QueueHolder `json:"holders"`
	Queued  []QueueHolder `json:"queued"`
	// Hold names the trim or update the farm holds new runs back for, empty while it holds none.
	// An update hold lasts until the farm restarts for the update or gives it up.
	// A trim hold ends once the caches and the free space are within their limits.
	// It also ends with the trim that runs once no run holds slots.
	Hold string `json:"hold,omitempty"`
	// Refusal says why the server takes no new lease of this connection's peer and hub, apart from Slots and Hold.
	// It is empty while the server takes leases.
	Refusal string `json:"refusal,omitempty"`
	// RowRefusals says, by language row of the hub, why the server takes no lease of that row.
	// It names the rows refused while others are taken, and every row of a hub that keep-offs leave none of.
	RowRefusals map[string]string `json:"row_refusals,omitempty"`
	// Pool is the farm's whole slot count, 0 from a farm of an earlier build.
	Pool int `json:"pool,omitempty"`
	// RAMRootMB and RAMRootFreeMB are the size and the free space in MB of the farm's RAM root, as read for this report.
	// Both are 0 from a farm whose RAM root cannot be read, and from a farm of an earlier build.
	RAMRootMB     int64 `json:"ram_root_mb,omitempty"`
	RAMRootFreeMB int64 `json:"ram_root_free_mb,omitempty"`
	// RAMRootBoundMB is the most MB the caches in the RAM root may hold, 0 from a farm of an earlier build.
	RAMRootBoundMB int64 `json:"ram_root_bound_mb,omitempty"`
	// DiskRoot is the farm's disk root, nil from a farm whose machine allows no disk and from one of an earlier build.
	DiskRoot *DiskRoot `json:"disk_root,omitempty"`
	// Alone is the run of any peer that has the farm to itself, else the first that waits to.
	// It is nil when there is none, and from a farm of an earlier build.
	Alone *AloneRun `json:"alone,omitempty"`
}

// DiskRoot is the space of a farm's disk root in MB, as read for a queue report.
type DiskRoot struct {
	// SizeMB and FreeMB are those of the file system the root lies on.
	SizeMB int64 `json:"size_mb"`
	FreeMB int64 `json:"free_mb"`
	// BoundMB is the most the root may hold, the files of its runs included.
	BoundMB int64 `json:"bound_mb"`
	// HeldMB is about what the root holds, the files of its runs included.
	HeldMB int64 `json:"held_mb"`
}

// SocketMessage is the envelope of every message on the listener's unix socket.
// It carries at most one payload.
type SocketMessage struct {
	// Kind says what the message is, in the numbering of the frame types.
	Kind FrameType `json:"kind"`
	// Protocol is the sender's protocol version, so two ends of different builds find out.
	Protocol     int           `json:"protocol_version"`
	LeaseRequest *LeaseRequest `json:"lease_request,omitempty"`
	LeaseAnswer  *LeaseAnswer  `json:"lease_answer,omitempty"`
	RunRequest   *RunRequest   `json:"run_request,omitempty"`
	RunResult    *RunResult    `json:"run_result,omitempty"`
	QueueReport  *QueueReport  `json:"queue_report,omitempty"`
	// ResultsChunk is a piece of a run's results file.
	ResultsChunk *ResultsChunk `json:"results_chunk,omitempty"`
	// WrittenChunk is a piece of a file the run's commands wrote in its tree.
	WrittenChunk *WrittenChunk `json:"written_chunk,omitempty"`
	// Data is a piece of a run's raw output or of its tree.
	Data []byte `json:"data,omitempty"`
}
