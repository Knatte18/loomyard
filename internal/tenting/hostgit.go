// hostgit.go builds the Confinement of a host git child.
// Such a git runs outside every session and reads or writes a worktree a confined session writes, or its index.

package tenting

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/tenter/tenter"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// PlaceholderStageDir is the private directory of one host git operation.
const PlaceholderStageDir = "stage_dir"

// RefusedExitStatus is tenter's exit status for a start it refuses.
// It tells a refusal from the started program's failure.
const RefusedExitStatus = refusedStatus

// hostGitPolicyFile is the shipped host git policy, relative to the root of lym's repository.
const hostGitPolicyFile = "internal/tenting/hostgitpolicy/" + grantsFileName

// The variables an agent session started inside tenter or with the git shim carries about the checkout it starts from.
const (
	// CodeStoreEnv names the git common dir of the session's worktree; a worktree with no git data sets none.
	CodeStoreEnv = "LYM_CODE_STORE"
	// WorktreeEnv names the root of the session's worktree.
	WorktreeEnv = "LYM_WORKTREE"
)

// InCodeStore reports whether this process runs inside a tent, in a checkout of the store CodeStoreEnv names.
// The checkout is the one at dir, and its store is its git common dir.
// dir must be absolute.
// It answers false for an unset CodeStoreEnv and for a dir whose git data cannot be read.
func InCodeStore(dir string) bool {
	store := os.Getenv(CodeStoreEnv)
	if !Inside() || store == "" {
		return false
	}
	geometry, err := dotgit.Read(dir)
	return err == nil && filepath.Clean(geometry.CommonDir) == filepath.Clean(store)
}

// HostGitConfigRoot returns the root of every hub's host git config directory, in the per-user lym state directory.
// It creates nothing.
func HostGitConfigRoot() (string, error) {
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return "", fmt.Errorf("tenting: resolve the host git config root: %w", err)
	}
	return filepath.Join(stateDir, lymdirs.TenterGitDirName), nil
}

// HostGitConfigDir returns the config directory the host git policy of the hub at hubPath is read from.
// It sits under the per-user lym state directory, one per hub, so no confined session can replace it.
func HostGitConfigDir(hubPath string) (string, error) {
	root, err := HostGitConfigRoot()
	if err != nil {
		return "", err
	}
	hash, err := standalonestate.Hash8(hubPath)
	if err != nil {
		return "", fmt.Errorf("tenting: name the host git config directory of the hub at %s: %w", hubPath, err)
	}
	return filepath.Join(root, hash), nil
}

// ForHostGit returns the Confinement a host git child of the worktree at worktreeRoot runs in.
// The child runs under the tenter at tenterPath and the policy in configDir.
// stageDir is the operation's private directory.
// The Confinement starts no session, so its child carries no tent mark.
// It fails when configDir holds no grants file, with the refusal of a missing policy.
// It also fails when the worktree's git data cannot be found.
func ForHostGit(tenterPath, configDir, worktreeRoot, stageDir string) (Confinement, error) {
	// An empty path would answer a Confinement that starts git outside tenter.
	if tenterPath == "" {
		return Confinement{}, errors.New("tenting: a host git confinement needs the path of the binary that runs tenter")
	}
	_, err := os.Stat(filepath.Join(configDir, grantsFileName))
	if errors.Is(err, fs.ErrNotExist) {
		return Confinement{}, HostGitRefusal(configDir)
	}
	if err != nil {
		return Confinement{}, fmt.Errorf("tenting: look for the host git policy: %w; way forward: make %s readable", err, configDir)
	}
	sections, err := readGrantsSections(configDir)
	if err != nil {
		return Confinement{}, err
	}
	geometry, err := dotgit.Read(worktreeRoot)
	if err != nil {
		return Confinement{}, fmt.Errorf("tenting: find the git data of %s: %w; way forward: repair the .git entry of %s", worktreeRoot, err, worktreeRoot)
	}
	return Confinement{
		Tenter:    tenterPath,
		ConfigDir: configDir,
		Values: map[string]string{
			PlaceholderWorktree:     worktreeRoot,
			PlaceholderGitDir:       geometry.GitDir,
			PlaceholderGitCommonDir: geometry.CommonDir,
			PlaceholderStageDir:     stageDir,
		},
		envKeep: sections.envKeep,
	}, nil
}

// KeptEnv returns the NAME=value entries of env that the policy's env.keep passes on to a program started under c.
// A process already inside the start, which sets them for a program of its own, so gets no variable a start would drop.
// It reads the policy a Confinement of ForHostGit read; any other Confinement keeps no entry.
func (c Confinement) KeptEnv(env []string) []string {
	return tenter.KeptEnvironment(env, c.envKeep)
}

// RefusesPolicy reports whether output, a refused start's standard error, refuses its config directory for its approval.
// It serves a caller whose exit status does not tell tenter's refusal from another program's.
func RefusesPolicy(output string) bool {
	return strings.Contains(output, "run tenter approve")
}

// ErrHostGitNotApproved marks the refusal of a host git policy that is missing or not approved.
// Only the operator's approval clears such a refusal.
var ErrHostGitNotApproved = errors.New("the host git policy is missing or not approved")

// hostGitNotApproved is a refusal that matches ErrHostGitNotApproved under a message of its own.
type hostGitNotApproved struct {
	message string
}

// Error returns the refusal's message.
func (e hostGitNotApproved) Error() string { return e.message }

// Is reports whether target is ErrHostGitNotApproved.
func (e hostGitNotApproved) Is(target error) bool { return target == ErrHostGitNotApproved }

// HostGitRefusal returns the refusal of a host git operation while the policy in configDir is missing or not approved.
// It matches ErrHostGitNotApproved, and its way forward installs and approves the shipped policy.
func HostGitRefusal(configDir string) error {
	return hostGitNotApproved{message: fmt.Sprintf("tenting: the host git policy in %s is missing or not approved, so nothing was changed; "+
		"way forward: from a host shell, copy %s of the loomyard repository, at the commit the running lym was built from, "+
		"into %s, then approve it with %s",
		configDir, hostGitPolicyFile, configDir, Confinement{ConfigDir: configDir}.ApproveLine())}
}

// HostGitStartRefusal returns the refusal of a host git operation whose start tenter refused.
// The start ran under the policy in configDir.
// cause is the start's error, which holds tenter's output.
// A layer missing since the approval is named as such, with the repair of the machine as its way forward.
// Any other cause gets the refusal of a policy missing or not approved.
func HostGitStartRefusal(configDir string, cause error) error {
	layer := MissingLayer(cause.Error())
	if layer == "" {
		return fmt.Errorf("%w: %w", HostGitRefusal(configDir), cause)
	}
	return fmt.Errorf("tenting: the host git policy in %s is installed and approved, but this machine does not enforce the %s layer now, "+
		"which it did at the approval, so nothing was changed; "+
		"way forward: run the same command again, and if it is refused again, make the machine enforce the layer as before; "+
		"%s from a host shell shows why the layer is missing: answer no there, since yes approves starts without it: %w",
		configDir, layer, Confinement{ConfigDir: configDir}.ApproveLine(), cause)
}

// Wrap returns the program and arguments that run program with args inside c,
// and the NAME=value entries of tenter's own environment, which name c's ConfigDir.
// The zero Confinement returns program and args unchanged and no entry.
func (c Confinement) Wrap(program string, args []string) (string, []string, []string) {
	program, args = c.Argv(program, args, nil)
	if c.ConfigDir == "" {
		return program, args, nil
	}
	return program, args, []string{ConfigDirEnv + "=" + c.ConfigDir}
}
