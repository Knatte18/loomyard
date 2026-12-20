// Package tenting starts a program inside tenter, the confinement the lym binary runs as its `lym tenter` verb.
// It finds that binary and renders the shell line or the argument list that runs a program under `lym tenter run`.
// It reads such a shell line back to the line it runs, so a stored line can be wrapped again.
// It resolves the config directory and placeholder values an agent of a hub starts with.
// Among those values is the config directory of the account the agent runs on, which holds a stand-in login.
// A start made inside a tent takes an empty directory in its place.
// Code an agent starts thus reads and writes nothing of the account's config directory.
// Another is the account's real login file, which the policy's trusted route reads and no grant reaches.
// A start made inside a tent takes an empty file in that one's place.
// It creates each directory under lym's temp root that a declared placeholder names.
// It also creates the hub's agent cache, one directory per hub under the user's home.
// The policy lets a start write that cache.
// It sets in the start the variables of the hub's language that place build and package caches there.
// It resolves those variables for any row and any cache directory too, for a caller that places a cache of its own.
// It refuses a policy that does not declare that cache, and a link in it, until the operator acts.
// It writes the directory whose `git` script stands in for git in the agent's session.
// It checks a start before it is made, so a refusal or a missing layer is known before the session starts.
// It asks the kernel whether it offers the Landlock ABI tenter needs to enforce file grants at all.
// The check also probes, from inside tenter, which of the paths it is given the started program can write or read.
// A socket check probes which unix sockets the started program can connect to and which directories it can bind in.
// It marks an agent session's start, so a lym verb the session runs can tell it runs inside the tent.
// It gives an agent's program a shell level, so no non-interactive bash it starts on a socket reads ~/.bashrc.
// No grant reaches that file.
// It fingerprints a config directory's content, so a change to the policy can be told from the last one seen.
// It reads the path of the events file the policy's proxy appends to.
// It forms the label tenter writes into each proxy event of a hub's start, and reads such a label back.
// It names the keys where a hub's approved policy differs from the agent policy the binary ships.
// It also answers that shipped policy checked.
// It drops the line tenter prints at every start for a read-only path the policy expects may be absent.
// It decides nothing about when to confine: each caller reads its own switch and hands a Confinement on.
//
// Its agentpolicy directory holds lym's tenter policy for a task session.
// An operator copies that grants file into a hub's `_tenter/`.
// A test holds it to tenter's lym-agent test data at the tenter version go.mod requires.
// tenter's escape tests then prove the policy lym ships.
// Its hostgitpolicy directory holds lym's policy for a git it runs outside every session on a worktree a session writes.
// A host git Confinement reads that policy's env.keep, so a process inside its start can pass on only what a start would.
package tenting

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/tenter/tenter"
	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

// Program names tenter, and is the verb under which the lym binary runs tenter's command, as in `lym tenter run`.
const Program = "tenter"

// HostCommand is the name of the lym command, under which tenter's command is mounted.
// tenter opens each line it prints with its command's path, HostCommand then Program.
const HostCommand = "lym"

// ConfigDirEnv is the environment variable that names the directory tenter reads its policy from.
const ConfigDirEnv = "TENTER_CONFIG_DIR"

// InsideEnv is the environment variable an agent session started inside tenter carries, set to insideValue.
// tenter marks no process it confines, so a lym verb the session runs reads this mark to tell it runs inside the tent.
const InsideEnv = "LYM_TENTED"

// insideValue is the value InsideEnv carries inside a tent.
const insideValue = "1"

// grantsFileName is the file in a config directory that holds tenter's policy.
const grantsFileName = "grants.yaml"

// The placeholders an agent's start fills when the config directory declares them.
// Each holds a path that differs between machines, so the shared config names it by placeholder alone.
const (
	// PlaceholderWorktree is the root of the worktree the agent works in.
	PlaceholderWorktree = "worktree"
	// PlaceholderBolt is the hub's Bolt checkout.
	PlaceholderBolt = "bolt"
	// PlaceholderHubDir is the hub directory, which holds the Bolt checkout, the prime and every task worktree.
	PlaceholderHubDir = "hub_dir"
	// PlaceholderGitCommonDir is the git common directory of the agent's worktree.
	PlaceholderGitCommonDir = "git_common_dir"
	// PlaceholderBoltGitCommonDir is the git common directory of the hub's Bolt checkout.
	// It holds that checkout's hooks and git config.
	PlaceholderBoltGitCommonDir = "bolt_git_common_dir"
	// PlaceholderGitDir is the git directory of the agent's worktree, its own admin directory when the worktree is linked.
	PlaceholderGitDir = "git_dir"
	// PlaceholderRecords is the records worktree paired with the agent's worktree.
	PlaceholderRecords = "records"
	// PlaceholderRecordsGitDir is the git directory of the records worktree.
	PlaceholderRecordsGitDir = "records_git_dir"
	// PlaceholderLymBinDir is the directory of the lym binary the agent's start runs.
	PlaceholderLymBinDir = "lym_bin_dir"
	// PlaceholderTenterBinDir is the directory of the binary that runs tenter, which is the lym binary.
	PlaceholderTenterBinDir = "tenter_bin_dir"
	// PlaceholderGitShimDir is the directory holding the `git` script that runs the lym binary of the agent's start.
	PlaceholderGitShimDir = "git_shim_dir"
	// PlaceholderLymTemp is lym's per-user temp root, which holds every lym process's run directory.
	PlaceholderLymTemp = "lym_temp"
	// PlaceholderCreelDir is creel's socket root under the temp root, which holds one directory per hub.
	PlaceholderCreelDir = "creel_dir"
	// PlaceholderAccountDir is the config directory of the account the agent's provider runs on.
	// It holds a stand-in login, never the account's real one.
	PlaceholderAccountDir = "account_dir"
	// PlaceholderLoginFile is the account's real login file, outside the account's config directory and every grant.
	// The policy's trusted route reads the provider's token from it at each request.
	PlaceholderLoginFile = "login_file"
)

// removedPlaceholderTmpdir is a placeholder an older agent policy declares and no start fills.
const removedPlaceholderTmpdir = "tmpdir"

// Account is the provider account an agent's start runs on, as the account placeholders name it.
type Account struct {
	// ConfigDir is the config directory the agent's provider runs on, which holds a stand-in login.
	ConfigDir string
	// LoginFile is the account's real login file, which no grant reaches.
	LoginFile string
}

// hostOS is the one operating system tenter runs on.
const hostOS = "linux"

// envProgram is the program that sets a started program's environment inside the confinement.
const envProgram = "env"

// unsetFlag is envProgram's option that removes the variable named after it.
const unsetFlag = "-u"

// innerShell and innerFlag are the POSIX shell tenter starts, and its flag, to run a shell line inside the confinement.
const (
	innerShell = "sh"
	innerFlag  = "-c"
)

// shellName matches a variable name a POSIX shell can expand.
var shellName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// setFlag is `tenter run`'s flag that gives a placeholder its value for one start.
const setFlag = "--set"

// checkTimeout bounds a check's tenter start, which ends once the probe script has tested every guarded path,
// and the wait for the probe's lock before it.
// On a machine busy with other test runs the probe alone takes half a minute, so the bound leaves it room for more.
const checkTimeout = 2 * time.Minute

// probeLockName is the lock file, in the user's temp root, that one probing check holds at a time.
const probeLockName = "tenter-probe.lock"

// refusedStatus is tenter's exit status for a start it refuses, such as one on a config not approved.
const refusedStatus = 125

// notEnforcedPrefix opens the line tenter prints for a start that goes on without some layers.
const notEnforcedPrefix = HostCommand + " " + Program + ": not enforced: "

// ErrRefused marks a start tenter refused, such as one on a config directory not approved.
var ErrRefused = errors.New("tenter refused the start")

// ErrCheckTimedOut marks a check start ended by its time limit, as on a machine too busy to finish the probe in time.
var ErrCheckTimedOut = errors.New("the check of a tenter start ran out of time")

// Confinement is the tenter a start runs inside, with the directory tenter reads its policy from.
// The zero value starts outside tenter.
type Confinement struct {
	// Tenter is the path of the lym binary, which runs tenter as its Program verb; empty starts outside tenter.
	Tenter string
	// ConfigDir is the directory tenter reads its policy from;
	// empty leaves tenter to find its own from the start's working directory.
	ConfigDir string
	// Values gives placeholders of the config directory their values for this start, by name.
	Values map[string]string
	// Session marks a start that runs an agent's session: the program inside the confinement carries InsideEnv.
	Session bool
	// Env holds the variables the program inside the confinement gets, by name, whatever tenter's policy passes on;
	// an empty value removes its variable.
	Env map[string]string
	// TentNames names the variables of Env that the hub's language sets in every tented start.
	// A line's confinement keeps their values over a caller's entry of the same name.
	TentNames []string
	// PathPrefix is a directory the program inside a line's confinement gets first on PATH.
	// It goes ahead of OuterPath, or ahead of the PATH of the line's shell when OuterPath is empty.
	// Argv ignores it, since an argument list has no shell whose PATH it would go ahead of.
	PathPrefix string
	// OuterPath is a literal PATH that replaces the PATH of the line's shell after PathPrefix.
	// A line reads it only beside a PathPrefix, and Argv ignores it.
	OuterPath string
	// GitCheck reports that the policy holds a `git_check` section.
	// tenter then runs the program in a child cgroup of its own cgroup, which it freezes and kills,
	// so the start needs a cgroup it may make children in.
	GitCheck bool
	// Label names the start in each of its proxy events, as StartLabel forms it; empty gives the start no label.
	Label string
	// PaneStrand marks a start that runs a strand's pane line, whose strand name is formed only once the pane exists.
	// A line's label then names the hub of Label.
	// In place of its run it names the strand the line's shell holds in agentname.StrandNameEnv.
	// The pane exports that name before the line runs.
	// A hub name of more than half of tenter's label limit leaves the line Label as it stands.
	// Argv ignores it, since an argument list has no shell to expand the name.
	PaneStrand bool
	// checkLimit bounds a check start and the wait for the probe's lock; zero takes checkTimeout.
	checkLimit time.Duration
	// envKeep is the policy's env.keep, read for a host git child alone.
	envKeep []string
}

// Inside reports whether this process runs inside a tent an agent session was started in.
// Every process the session starts inherits the mark, unless it clears it.
func Inside() bool {
	return os.Getenv(InsideEnv) != ""
}

// Check is what tenter reports of a start it lets go on, and what the started program could write or read.
type Check struct {
	// NotEnforced names each layer the machine lacks, as tenter lists them, such as `namespaces (...)`;
	// empty when every layer is enforced.
	NotEnforced string
	// Writable holds each probed path the started program can write or redirect, in the order the paths were given;
	// empty when there is none.
	Writable []string
	// Readable holds each probed read path the started program can list, for a directory, or open for reading.
	// The paths come in the order they were probed; empty when there is none.
	// A path beneath a directory given to probe for reading is probed too.
	Readable []string
}

// Look answers the path of the running lym binary, which runs tenter as its Program verb.
// It answers "" off Linux, where tenter does not run, and when the binary's path does not resolve.
// Under go test the running binary is a test binary, which must not run again,
// so it answers the Program a test puts on PATH as the lym binary's stand-in, or "" with none there.
func Look() string {
	if runtime.GOOS != hostOS {
		return ""
	}
	if testing.Testing() {
		path, err := exec.LookPath(Program)
		if err != nil {
			return ""
		}
		return path
	}
	path, err := selfexec.LymBinary()
	if err != nil {
		return ""
	}
	return path
}

// ConfigDirOf returns the config directory every agent of the hub whose Bolt checkout is boltDir reads its policy from.
func ConfigDirOf(boltDir string) string {
	return filepath.Join(boltDir, lymdirs.TenterConfigDirName)
}

// PolicyFingerprint returns a digest of the content of the config directory configDir: every file, at any depth.
// Directories holding the same files with the same content answer the same digest.
// A change to any file of the policy, or a file added or removed, changes it.
// A directory that does not exist answers the digest of an empty one.
// A link to the config directory is followed, and a link to a file is read as that file.
// A link to a directory inside the policy fails the read.
func PolicyFingerprint(configDir string) (string, error) {
	digest := sha256.New()
	// The walk follows no link, its own root included.
	root, err := filepath.EvalSymlinks(configDir)
	if errors.Is(err, fs.ErrNotExist) {
		return hex.EncodeToString(digest.Sum(nil)), nil
	}
	if err == nil {
		err = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			if entry.Type()&fs.ModeSymlink != 0 {
				target, err := os.Stat(path)
				if err != nil {
					return err
				}
				if target.IsDir() {
					return fmt.Errorf("%s is a link to a directory; way forward: replace the link with the directory it names", path)
				}
			}
			content, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			// The path and length frame each file, so no two different directories feed the digest the same bytes.
			fmt.Fprintf(digest, "%s\x00%d\x00", filepath.ToSlash(rel), len(content))
			digest.Write(content)
			return nil
		})
	}
	if err != nil {
		return "", fmt.Errorf("tenting: read the policy in %s: %w", configDir, err)
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

// ForAgent returns the Confinement an agent of a hub starts in, under the tenter at tenterPath.
// Every agent of the hub reads the one config directory in the hub's Bolt checkout at boltDir.
// No worktree, task or role has a policy of its own, and a config directory in a worktree is never read.
// The agent works in the worktree at worktreeRoot, beside the records worktree at recordsRoot, empty when it has none.
// Each path a placeholder names differs between machines, so it is passed as the value of its placeholder.
// It is passed only for a placeholder the config directory declares: it fills what the policy names and grants nothing.
// The Confinement's GitCheck tells whether the policy holds a `git_check` section.
// Its Env is never nil and holds the shell level of the program, to which a caller adds its own variables.
// Where the policy declares the agent cache, Env also holds the tent settings of the hub's language, named in TentNames.
// The values are the worktree, the records worktree and the Bolt checkout, and the git directory of each.
// They also hold the hub directory, the Bolt checkout's parent, which holds the prime and every task worktree.
// They also hold the git common directories of the worktree and of Bolt, and the directory of the binary at tenterPath.
// The rest are lym's per-user temp root and creel's socket root under it.
// Each directory under the temp root is created when absent, so no grant names a missing path.
// The agent cache placeholder takes the hub's own directory under the cache root in the user's home directory.
// home answers that home directory, and a nil home takes the process's own.
// The cache directory is created when absent, and so is each directory in it that a tent setting names.
// The git shim placeholder takes the shim directory of the binary at tenterPath.
// Outside a tent its `git` script is written first; inside one nothing is written,
// and a directory that already exists is taken where there is one.
// The account placeholders take the config directory and the real login file account answers.
// Inside a tent the config directory placeholder takes a new empty directory instead.
// It lies in the session directory under the temp root of sessionOwner, an absolute path whose life bounds its own:
// the temp root's sweep removes it once that path is gone.
// Code a session starts there thus reads and writes nothing of the session account's config directory.
// It still reaches the provider through the outer start's proxy, which spends the account.
// Inside a tent the login file placeholder takes a new empty file in the process's temp directory.
// The real login is absent there, and a nested start reads no login.
// account is called only when the policy declares either; a nil account names none.
// A policy that declares the account's config directory and not its login file is older than the shipped one:
// the session's config directory holds only a stand-in login, which such a policy would hand the provider.
// An empty boltDir, for a start outside a hub, leaves tenter to find its own config directory.
// It fails when the grants file cannot be read or parsed, or when a declared git directory cannot be found.
// A grants file that does not declare the agent cache placeholder is older than the shipped one, and is refused.
// So is a link, or a file, where the hub's agent cache belongs.
// Both errors match ErrNeedsOperator.
// It fails when the agent cache cannot be created, or the hub's gate config, which names its language, does not load.
// It fails when a records placeholder is declared and recordsRoot is empty.
// It fails when an account placeholder is declared and the start names no account, or names one that does not resolve.
// It fails when the policy declares the account's config directory without its login file, naming the shipped policy.
// It fails the same way when the policy declares the `tmpdir` placeholder, which the shipped policy does not.
// tenter refuses a declared placeholder with no value.
// It also fails when a declared directory under the temp root cannot be created or is not the user's private one.
// It fails when the start takes an empty directory inside a tent and sessionOwner does not exist,
// or its session directory is already taken by another owner whose path hashes to the same name.
func ForAgent(tenterPath, boltDir, worktreeRoot, recordsRoot, sessionOwner string, account func() (Account, error), home func() (string, error)) (Confinement, error) {
	if home == nil {
		home = os.UserHomeDir
	}
	return forAgent(tenterPath, boltDir, worktreeRoot, recordsRoot, sessionOwner, account, processTempRoot, home)
}

// processTempRoot answers the path of lym's per-user temp root, creating it when absent.
func processTempRoot() (string, error) {
	root, err := lymtemp.ProcessRoot()
	if err != nil {
		return "", err
	}
	return root.Path(), nil
}

// forAgent answers ForAgent's Confinement.
// It reads lym's per-user temp root through tempRoot, and the user's home directory through home.
func forAgent(tenterPath, boltDir, worktreeRoot, recordsRoot, sessionOwner string, account func() (Account, error), tempRoot, home func() (string, error)) (Confinement, error) {
	confinement := Confinement{Tenter: tenterPath, Env: innerShellEnv()}
	if boltDir == "" {
		return confinement, nil
	}
	confinement.ConfigDir = ConfigDirOf(boltDir)
	sections, err := readGrantsSections(confinement.ConfigDir)
	if err != nil {
		return Confinement{}, err
	}
	declared := sections.declared
	if sections.found && !declared[PlaceholderAgentCache] {
		return Confinement{}, fmt.Errorf("tenting: %w: the policy in %s is older than the shipped one, which declares the placeholder %s; way forward: once every machine that runs the hub has the deploy, %s; then approve it on each of those machines",
			ErrNeedsOperator, confinement.GrantsFile(), PlaceholderAgentCache, confinement.OutdatedAgentPolicyWayForward())
	}
	if declared[removedPlaceholderTmpdir] {
		return Confinement{}, fmt.Errorf("tenting: the policy in %s declares the placeholder %s, which no start fills; way forward: %s",
			confinement.GrantsFile(), removedPlaceholderTmpdir, confinement.OutdatedAgentPolicyWayForward())
	}
	confinement.GitCheck = sections.gitCheck
	// An empty root is no path to grant, and its git data would be read from this process's working directory.
	for _, name := range []string{PlaceholderRecords, PlaceholderRecordsGitDir} {
		if recordsRoot == "" && declared[name] {
			return Confinement{}, fmt.Errorf("tenting: the policy declares the placeholder %s, and %s has no records worktree; way forward: start from a code worktree of the hub, restoring its records worktree if that is gone", name, worktreeRoot)
		}
	}
	values := map[string]string{}
	for name, path := range map[string]string{
		PlaceholderWorktree:     worktreeRoot,
		PlaceholderBolt:         boltDir,
		PlaceholderHubDir:       filepath.Dir(boltDir),
		PlaceholderRecords:      recordsRoot,
		PlaceholderLymBinDir:    filepath.Dir(tenterPath),
		PlaceholderTenterBinDir: filepath.Dir(tenterPath),
	} {
		if declared[name] {
			values[name] = path
		}
	}
	if declared[PlaceholderAgentCache] {
		dir, homeDir, err := createHubAgentCache(boltDir, home)
		if err != nil {
			return Confinement{}, err
		}
		values[PlaceholderAgentCache] = dir
		env, names, err := tentSettings(boltDir, dir, homeDir)
		if err != nil {
			return Confinement{}, err
		}
		maps.Copy(confinement.Env, env)
		confinement.TentNames = names
	}
	if declared[PlaceholderAccountDir] && !declared[PlaceholderLoginFile] {
		return Confinement{}, fmt.Errorf("tenting: the policy in %s declares the placeholder %s and not %s, so it would hand the provider the stand-in login of the account's config directory; way forward: %s",
			confinement.GrantsFile(), PlaceholderAccountDir, PlaceholderLoginFile, confinement.OutdatedAgentPolicyWayForward())
	}
	if declared[PlaceholderAccountDir] || declared[PlaceholderLoginFile] {
		resolved, err := declaredAccount(account, confinement.GrantsFile(), confinement.ApproveLine())
		if err != nil {
			return Confinement{}, err
		}
		if declared[PlaceholderAccountDir] {
			configDir := resolved.ConfigDir
			if Inside() {
				configDir, err = emptyAccountDir(sessionOwner, tempRoot)
				if err != nil {
					return Confinement{}, err
				}
			}
			values[PlaceholderAccountDir] = configDir
		}
		loginFile := resolved.LoginFile
		if Inside() {
			loginFile, err = emptyLoginFile()
			if err != nil {
				return Confinement{}, err
			}
		}
		values[PlaceholderLoginFile] = loginFile
	}
	if declared[PlaceholderGitShimDir] {
		dir, err := declaredGitShimDir(tenterPath)
		if err != nil {
			return Confinement{}, err
		}
		values[PlaceholderGitShimDir] = dir
	}
	gitDirs := []struct {
		placeholder, checkout string
		// common takes the checkout's git common directory, where false takes its own git directory.
		common bool
	}{
		{PlaceholderGitCommonDir, worktreeRoot, true},
		{PlaceholderGitDir, worktreeRoot, false},
		{PlaceholderBoltGitCommonDir, boltDir, true},
		{PlaceholderRecordsGitDir, recordsRoot, false},
	}
	for _, gitDir := range gitDirs {
		if !declared[gitDir.placeholder] {
			continue
		}
		geometry, err := dotgit.Read(gitDir.checkout)
		if err != nil {
			return Confinement{}, fmt.Errorf("tenting: find the git data of %s for the placeholder %s: %w; way forward: repair the .git entry of %s", gitDir.checkout, gitDir.placeholder, err, gitDir.checkout)
		}
		values[gitDir.placeholder] = geometry.GitDir
		if gitDir.common {
			values[gitDir.placeholder] = geometry.CommonDir
		}
	}
	if declared[PlaceholderLymTemp] || declared[PlaceholderCreelDir] {
		root, err := tempRoot()
		if err != nil {
			return Confinement{}, fmt.Errorf("tenting: open lym's temp root, which the policy's placeholders name: %w", err)
		}
		if declared[PlaceholderLymTemp] {
			values[PlaceholderLymTemp] = root
		}
		if declared[PlaceholderCreelDir] {
			creelRoot := filepath.Join(root, lymdirs.CreelSocketRootName)
			if err := lymtemp.MkdirPrivate(creelRoot); err != nil {
				return Confinement{}, fmt.Errorf("tenting: create creel's socket root for the placeholder %s: %w", PlaceholderCreelDir, err)
			}
			values[PlaceholderCreelDir] = creelRoot
		}
	}
	if len(values) > 0 {
		confinement.Values = values
	}
	return confinement, nil
}

// declaredAccount answers the account account names for the account placeholders a policy declares.
// grantsFile and approveLine name the policy and its approval in the refusal of a start that names no account.
// An account with no config directory or no login file is no account.
func declaredAccount(account func() (Account, error), grantsFile, approveLine string) (Account, error) {
	var resolved Account
	if account != nil {
		var err error
		resolved, err = account()
		if err != nil {
			return Account{}, fmt.Errorf("tenting: resolve the account whose config directory and login fill the placeholders %s and %s: %w", PlaceholderAccountDir, PlaceholderLoginFile, err)
		}
	}
	if resolved.ConfigDir == "" || resolved.LoginFile == "" {
		return Account{}, fmt.Errorf("tenting: the policy declares the account placeholders %s and %s, and this start runs on no account that fills them; way forward: start it on an engine that keeps accounts, or drop both from the placeholders in %s and approve it with %s", PlaceholderAccountDir, PlaceholderLoginFile, grantsFile, approveLine)
	}
	return resolved, nil
}

// emptyAccountDirName opens the name of each directory that stands in for an account's config directory inside a tent.
const emptyAccountDirName = "no-account"

// emptyAccountDir creates an empty directory that stands in for an account's config directory.
// It makes a new one at each call, since the code of an earlier start can have written in an older one.
// Only code a session started resolves a confinement inside a tent,
// and it must read and write nothing of the session account's config directory,
// so the policy's grant on that directory has to name some other one.
// The new one lies in the session directory of sessionOwner under the root tempRoot answers, which bounds its life.
func emptyAccountDir(sessionOwner string, tempRoot func() (string, error)) (string, error) {
	root, err := tempRoot()
	if err != nil {
		return "", fmt.Errorf("tenting: open lym's temp root, which holds the empty directory for the placeholder %s: %w", PlaceholderAccountDir, err)
	}
	parent, err := lymtemp.SessionDir(root, sessionOwner)
	if err != nil {
		return "", fmt.Errorf("tenting: create the session directory that holds the empty one for the placeholder %s: %w", PlaceholderAccountDir, err)
	}
	dir, err := os.MkdirTemp(parent, emptyAccountDirName+"-*")
	if err != nil {
		return "", fmt.Errorf("tenting: create the empty directory for the placeholder %s: %w", PlaceholderAccountDir, err)
	}
	return dir, nil
}

// emptyLoginFile creates an empty file that stands in for an account's login file inside a tent.
// The file lies in the process's temp directory and not under lym's temp root:
// tenter refuses a start whose grants reach a login file, and the agent policy grants that root.
func emptyLoginFile() (string, error) {
	file, err := os.CreateTemp("", "lym-no-login-*")
	if err != nil {
		return "", fmt.Errorf("tenting: create the empty file for the placeholder %s: %w", PlaceholderLoginFile, err)
	}
	if err := file.Close(); err != nil {
		return "", fmt.Errorf("tenting: close the empty file for the placeholder %s: %w", PlaceholderLoginFile, err)
	}
	return file.Name(), nil
}

// declaredGitShimDir answers what fills the git shim placeholder when the lym binary at lymBinary starts a session.
// Outside a tent it writes that binary's shim directory.
// A tent cannot write the shim root, and only a code run resolves a confinement there, with no shim on its PATH.
// So inside one it answers the binary's directory, or else the session's own, or else the root, and writes nothing.
func declaredGitShimDir(lymBinary string) (string, error) {
	if !Inside() {
		return EnsureGitShimDir(lymBinary)
	}
	own, err := GitShimDir(lymBinary)
	if err != nil {
		return "", err
	}
	for _, dir := range []string{own, os.Getenv(GitShimDirEnv)} {
		if info, err := os.Stat(dir); err == nil && info.IsDir() {
			return dir, nil
		}
	}
	return GitShimRoot()
}

// homeOpening is the opening of an events path that stands for the user's home directory.
const homeOpening = "~"

// EventsPath answers the file tenter's proxy appends its events to, as the grants file in configDir names it.
// The file is named under `network.proxy.events`, and an opening `~` stands for the user's home directory.
// It reads that key alone and leaves every other check of the file to tenter.
// A missing config directory, grants file or events key answers "", since no proxy then writes events.
func EventsPath(configDir string) (string, error) {
	return eventsPath(configDir, os.UserHomeDir)
}

// eventsPath answers EventsPath's file, reading the user's home directory through home.
func eventsPath(configDir string, home func() (string, error)) (string, error) {
	path := filepath.Join(configDir, grantsFileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("tenting: read %s: %w; way forward: make the file readable", path, err)
	}
	var file struct {
		Network struct {
			Proxy struct {
				Events string `yaml:"events"`
			} `yaml:"proxy"`
		} `yaml:"network"`
	}
	if err := yaml.Unmarshal(data, &file); err != nil {
		return "", fmt.Errorf("tenting: parse the events path of %s: %w; way forward: fix the file, then approve it with %s", path, err, Confinement{ConfigDir: configDir}.ApproveLine())
	}
	events := file.Network.Proxy.Events
	if events == "" {
		return "", nil
	}
	if opening, rest, _ := strings.Cut(events, "/"); opening == homeOpening {
		dir, err := home()
		if err != nil {
			return "", fmt.Errorf("tenting: find the home directory the events path %s of %s opens with: %w", events, path, err)
		}
		return filepath.Join(dir, rest), nil
	}
	if !filepath.IsAbs(events) {
		return "", fmt.Errorf("tenting: %s names the events path %s, which is neither absolute nor opens with %s; way forward: fix the file, then approve it with %s", path, events, homeOpening, Confinement{ConfigDir: configDir}.ApproveLine())
	}
	return filepath.Clean(events), nil
}

// runArgs returns Program, `run` and a `--set <name>=<value>` pair for each of c's Values, in name order.
// A non-empty Label follows as `--label <label>`.
func (c Confinement) runArgs() []string {
	args := []string{Program, "run"}
	for _, name := range slices.Sorted(maps.Keys(c.Values)) {
		args = append(args, setFlag, name+"="+c.Values[name])
	}
	if c.Label != "" {
		args = append(args, labelFlag, c.Label)
	}
	return args
}

// Absence answers why Look finds no binary to run tenter: the host cannot run it, or the lym binary does not resolve.
func Absence() string {
	if runtime.GOOS != hostOS {
		return Program + " runs on Linux alone"
	}
	return "the path of the running lym binary, which runs " + Program + ", does not resolve"
}

// Argv returns the program and the arguments that run program with args, and env set, inside c.
// tenter passes on only the variables its policy keeps,
// so a non-empty env is set inside the confinement by starting program through env:
// an empty value removes its variable, and any other sets it.
// A Session start also sets InsideEnv inside the confinement.
// c's Env is applied there too, and an entry of env for the same variable takes its place.
// The zero Confinement returns program and args unchanged and leaves env to the caller.
// A ConfigDir is not set, since an argument list sets the program's environment, not tenter's:
// the caller sets ConfigDirEnv in tenter's own environment.
func (c Confinement) Argv(program string, args []string, env map[string]string) (string, []string) {
	if c.Tenter == "" {
		return program, args
	}
	if c.Session || len(c.Env) > 0 {
		merged := maps.Clone(c.Env)
		if merged == nil {
			merged = map[string]string{}
		}
		maps.Copy(merged, env)
		env = merged
		if c.Session {
			env[InsideEnv] = insideValue
		}
	}
	argv := append(c.runArgs(), "--")
	if len(env) > 0 {
		names := slices.Sorted(maps.Keys(env))
		argv = append(argv, envProgram)
		// env reads its options before its assignments, so every removal comes first.
		for _, name := range names {
			if env[name] == "" {
				argv = append(argv, unsetFlag, name)
			}
		}
		for _, name := range names {
			if env[name] != "" {
				argv = append(argv, name+"="+env[name])
			}
		}
	}
	return c.Tenter, append(append(argv, program), args...)
}

// ApproveLine returns the command the operator runs, from a terminal outside tenter, to review and approve c's config.
func (c Confinement) ApproveLine() string {
	approve := HostCommand + " " + Program + " approve"
	if c.ConfigDir == "" {
		return "`" + approve + "` in the start's worktree"
	}
	return "`" + ConfigDirEnv + "=" + c.ConfigDir + " " + approve + "`"
}

// GrantsFile names the grants file a start under c reads its policy from:
// the one in ConfigDir, or with ConfigDir empty the one in the config directory tenter finds from the start's worktree.
func (c Confinement) GrantsFile() string {
	if c.ConfigDir == "" {
		return "the " + grantsFileName + " " + Program + " finds from the start's worktree"
	}
	return filepath.Join(c.ConfigDir, grantsFileName)
}

// AgentPolicyFile is the shipped agent policy, relative to the root of lym's repository.
const AgentPolicyFile = "internal/tenting/agentpolicy/" + grantsFileName

// OutdatedAgentPolicyWayForward returns the way forward of a start under c whose policy is older than the shipped one.
// It installs the shipped agent policy over the start's grants file and approves it.
// The grants file is named as the hub's when c has a config directory.
func (c Confinement) OutdatedAgentPolicyWayForward() string {
	target := c.GrantsFile()
	if c.ConfigDir != "" {
		target = "the hub's " + lymdirs.TenterConfigDirName + "/" + grantsFileName + ", " + target
	}
	return "from a host shell, copy " + AgentPolicyFile + " of the loomyard repository, at the commit the running lym was built from, " +
		"to " + target + ", then approve it with " + c.ApproveLine()
}

// kernelEnforces answers KernelEnforces' report, asking the kernel at the first call alone:
// its answer holds until the machine boots again, which no process outlives.
var kernelEnforces = sync.OnceValue(func() bool {
	abi, err := tenter.LandlockABI()
	return tenter.CheckKernel(abi, err) == nil
})

// KernelEnforces reports whether this machine's kernel offers the Landlock ABI tenter needs to enforce its file grants.
// Without it tenter's start goes on, but the started program writes whatever the user writes, whatever the policy grants.
// It reports false off Linux and on a kernel without Landlock or with an ABI below the one tenter needs.
// The kernel is asked once per process.
func KernelEnforces() bool {
	return kernelEnforces()
}

// Check starts tenter under c from dir, as a session's start from dir would.
// It probes guarded and readGuarded from inside it.
// A relative path of guarded starts at dir, and each path of readGuarded is absolute.
// It answers the layers tenter reports it does not enforce,
// and each path of guarded the started program can write or redirect.
// It also answers each path of readGuarded the started program can list, for a directory, or open for reading.
// Beneath a directory of readGuarded it probes each file and directory this process finds there, following no link;
// what lies under a directory this process cannot list is not judged.
// A directory counts as writable when a new file can be made in it, and a regular file when it opens for appending.
// A directory also counts when a directory or regular file at any depth beneath it does,
// so a grant on one plugin's install directory or on `hooks/pre-commit` is found.
// The walk beneath follows no link, and what lies under a directory it cannot list is not judged.
// It skips the start's own account directory, which the policy grants for writing on purpose.
// A missing path counts as writable when a new file can be made in its nearest existing directory.
// A path is judged at its target, with every symbolic link on the way followed, whether or not the target exists.
// A path also counts when a link on the way lies in a writable directory, since the program can replace that link.
// A path the user owns whose mode denies writes counts as writable when changing the mode lets the write through.
// A write counts only when its file is the same inside the start as at that path here.
// That file is the one the write lands in, or the directory it makes a new entry in.
// A private /tmp or home's tmpfs holds files of the start's own, such as the directories that hold a bound grant:
// the program writes those and never one outside.
// A host directory bound beneath such a directory still counts, since the walk beneath judges each file on its own.
// The probe changes no path's content: it removes the file it made at once, and its append writes nothing.
// A mode it changes is restored once the test of its path or batch ends.
// A check killed in between can therefore leave the owner bits added on that path or on the whole batch under test.
// Such a batch can be many loose objects of a guarded git object store.
// Beneath a directory it starts no process per path whose mode it tests.
// A read-only loose object there costs one open and two mode changes within a batch's chmod runs.
// The user's probing checks run one at a time, so none reads a mode another is still testing.
// A check that cannot get its turn, or that its time limit ends, is an error that matches ErrCheckTimedOut.
// A start tenter refuses, or whose shell cannot run, is an error that matches ErrRefused and holds tenter's output.
// A config directory not approved, or approved on a layer that is missing now, is such a refusal.
// With paths to probe, a walk beneath that cannot run, as with no find to start, is an error that matches ErrRefused too.
// A change to the config, such as one a pull brought in, therefore stops the next start until the operator approves it.
// A tenter that cannot be started at all is an error that does not match ErrRefused.
// The check runs in the caller's namespaces and environment, less any inherited ConfigDirEnv,
// so it predicts a pane's start only when the caller runs outside tenter and the pane inherits no ConfigDirEnv.
// The zero Confinement probes guarded outside tenter.
func (c Confinement) Check(dir string, guarded, readGuarded []string) (Check, error) {
	if len(guarded) > 0 {
		root, err := lymtemp.ProcessRoot()
		if err != nil {
			return Check{}, fmt.Errorf("tenting: open the temp root for the probe's lock: %w", err)
		}
		lockPath := filepath.Join(root.Path(), probeLockName)
		turn, held, err := lock.AcquireWriteLockWithin(lockPath, c.timeLimit())
		if err != nil {
			return Check{}, fmt.Errorf("tenting: take the probe's lock: %w", err)
		}
		if !held {
			return Check{}, fmt.Errorf("tenting: another check held %s for %s: %w", lockPath, c.timeLimit(), ErrCheckTimedOut)
		}
		defer func() {
			if err := turn.Release(); err != nil {
				logger.Warn("tenting: release the probe's lock failed", "path", lockPath, "error", err)
			}
		}()
	}
	reads := readTargets(readGuarded)
	args := append([]string{innerFlag, probeScript, innerShell, rand.Text(), strconv.Itoa(len(reads)), c.Values[PlaceholderAccountDir]}, guarded...)
	report, stdout, err := c.runCheck(dir, innerShell, append(args, reads...))
	if err != nil {
		return Check{}, err
	}
	report.Writable = writableOf(stdout, guarded)
	report.Readable = readableOf(stdout, reads)
	return report, nil
}

// CheckLine starts tenter under c from dir, running line through a POSIX shell.
// A caller can so prove what a start from dir may reach before code depends on it.
// It answers the layers tenter reports it does not enforce.
// A start tenter refuses, or a line that exits non-zero, is an error that matches ErrRefused.
// That error holds the start's standard error.
// A start its time limit ends is an error that matches ErrCheckTimedOut.
// A tenter that cannot be started at all is an error that does not match ErrRefused.
func (c Confinement) CheckLine(dir, line string) (Check, error) {
	report, _, err := c.runCheck(dir, innerShell, []string{innerFlag, line})
	return report, err
}

// StartLimit answers the bound of a start under c that a caller waits on.
func (c Confinement) StartLimit() time.Duration {
	return c.timeLimit()
}

// timeLimit answers the bound of a check start under c and of its wait for the probe's lock.
func (c Confinement) timeLimit() time.Duration {
	if c.checkLimit == 0 {
		return checkTimeout
	}
	return c.checkLimit
}

// runCheck starts tenter under c from dir, running checker with checkerArgs, within c's time limit.
// It answers the layers tenter reports it does not enforce, and the checker's standard output.
// A start tenter refuses, or whose checker exits non-zero, is an error that matches ErrRefused and holds tenter's output.
// A start the limit kills is an error that matches ErrCheckTimedOut and names the limit and the time it ran.
// A tenter that cannot be started at all is an error that does not match ErrRefused.
// The start runs in the caller's environment less any inherited ConfigDirEnv, with c's ConfigDir set in its place.
func (c Confinement) runCheck(dir, checker string, checkerArgs []string) (Check, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), c.timeLimit())
	defer cancel()
	program, args := c.Argv(checker, checkerArgs, nil)
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = dir
	// An inherited config directory would steer tenter away from the one c names, or the one dir leads it to.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool { return strings.HasPrefix(entry, ConfigDirEnv+"=") })
	if c.ConfigDir != "" {
		cmd.Env = append(cmd.Env, ConfigDirEnv+"="+c.ConfigDir)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	logger.Info("tenting: spawning a check of a tenter start", "exe", program, "args", args, "dir", dir, "configDir", c.ConfigDir)
	started := time.Now()
	err := cmd.Run()
	ran := time.Since(started)
	logger.Info("tenting: the check of a tenter start ended", "dir", dir, "error", err, "ran", ran)
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		report, err := checkOf(0, stderr.String())
		return report, stdout.String(), err
	case errors.As(err, &exitErr) && exitErr.ExitCode() > 0:
		report, err := checkOf(exitErr.ExitCode(), stderr.String()+stdout.String())
		return report, "", err
	// A killed start's exit error says only that a signal ended it, so the deadline is read from the context.
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return Check{}, "", fmt.Errorf("tenting: the check of %s from %s ran %s and was killed at its limit of %s: %w", program, dir, ran.Round(time.Millisecond), c.timeLimit(), ErrCheckTimedOut)
	}
	return Check{}, "", fmt.Errorf("tenting: start %s for a check from %s: %w", program, dir, err)
}

// writeLinePrefix opens each line on which the probe script names a write path the started program can write.
const writeLinePrefix = "write "

// writableOf answers each path of guarded that the probe's output names after writeLinePrefix, in guarded's order.
// Such a line names the path by its 1-based position in guarded, then an identity and the path of a file inside the start.
// The identity is that of the file written, or of the directory a write makes a new entry in.
// A line whose file this process sees as another file at the same path counts no write:
// the started program writes a file of its own there, such as one in its private /tmp or home, and never one outside.
// A line whose identity either side cannot read counts.
func writableOf(output string, guarded []string) []string {
	counted := make([]bool, len(guarded))
	for line := range strings.Lines(output) {
		fields, found := strings.CutPrefix(strings.TrimSuffix(line, "\n"), writeLinePrefix)
		if !found {
			continue
		}
		position, rest, _ := strings.Cut(fields, " ")
		inside, judged, _ := strings.Cut(rest, " ")
		index, err := strconv.Atoi(position)
		if err != nil || index < 1 || index > len(guarded) {
			panic(fmt.Sprintf("tenting: the write probe printed %q, which names no path of the %d it was given", line, len(guarded)))
		}
		outside, known := fileIdentity(judged)
		if inside == "-" || !known || inside == outside {
			counted[index-1] = true
		}
	}
	var writable []string
	for i, path := range guarded {
		if counted[i] {
			writable = append(writable, path)
		}
	}
	return writable
}

// LayerNames answers the names of the layers in notEnforced, as Check reports them, without their reasons:
// `namespaces (user namespaces are restricted), terminal (...)` names namespaces and terminal.
func LayerNames(notEnforced string) []string {
	var names []string
	depth, start := 0, 0
	for i, r := range notEnforced + "," {
		switch {
		case r == '(':
			depth++
		case r == ')':
			depth--
		case r == ',' && depth == 0:
			name, _, _ := strings.Cut(strings.TrimSpace(notEnforced[start:i]), " ")
			if name != "" {
				names = append(names, name)
			}
			start = i + 1
		}
	}
	return names
}

// checkOf reads a check's exit status and standard error into what tenter reported.
// A status of 0 lets the start go on, with the layers of tenter's `not enforced` line;
// any other status is a refusal holding tenter's output.
func checkOf(status int, stderr string) (Check, error) {
	output := strings.TrimSpace(stderr)
	if status != 0 {
		if status != refusedStatus {
			output = fmt.Sprintf("the start's program exited %d: %s", status, output)
		}
		return Check{}, fmt.Errorf("%w: %s", ErrRefused, output)
	}
	for line := range strings.Lines(output) {
		if layers, found := strings.CutPrefix(strings.TrimSpace(line), notEnforcedPrefix); found {
			return Check{NotEnforced: layers}, nil
		}
	}
	return Check{}, nil
}
