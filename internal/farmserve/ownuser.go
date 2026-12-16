// ownuser.go holds what own-user mode is to every platform: its flags, its options and its refusal.
// In that mode the operator's own user serves the machine's peers, with no farm user and no root step.

package farmserve

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymrelease"
)

// OwnUserFlag is the serve and probe modes' flag that selects own-user mode.
const OwnUserFlag = "-own-user"

// OwnUserEnteredFlag marks the process that own-user mode started in the server's own namespaces.
const OwnUserEnteredFlag = "-own-user-entered"

// OwnUserReadyLine is the line an own-user server prints on its standard output once it serves.
const OwnUserReadyLine = "serving"

// RunningExit is the exit code of a serve mode that found another server running.
const RunningExit = 3

// ErrRestart says an own-user server ended so the lym it installed takes its place.
var ErrRestart = errors.New("farmserve: the server ended to restart as the lym it installed")

// OwnUserServeArgs returns the arguments of the lym that starts the own-user server.
func OwnUserServeArgs() []string {
	return []string{farmwire.FarmCommand, farmwire.ServeMode, OwnUserFlag}
}

// OwnUser is what a server of the operator's own user works with beside its Options.
type OwnUser struct {
	// Release is this machine as a receiver of releases: a release a caller pushes is installed on it.
	Release lymrelease.Machine
	// Homes are the operator's home directories, which every runner masks.
	Homes []string
	// IDs are the operator's subordinate ids, of which each peer's runs get one.
	IDs SubordinateIDs
	// Senders lists the peers of this machine's record, read anew at each call.
	// The server logs in to each of them for its hubs; nil serves stored pairings alone.
	Senders func() ([]Sender, error)
}

// AsOwnUser returns opts as own-user mode serves them.
// Its directories are the mount points MountOwnUser makes, its policy is the peer record at recordFile,
// and every runner masks the operator's homes too.
func (opts Options) AsOwnUser(own OwnUser, recordFile string) Options {
	opts.OwnUser = &own
	opts.InstallDir, opts.ToolchainParent = lymdirs.OwnFarmInstallMount, lymdirs.OwnFarmToolchainMount
	opts.RunnerBinary = lymdirs.OwnFarmBinaryMount
	opts.RAMRoot = lymdirs.FarmRAMRootDir
	opts.PolicyFile = recordFile
	opts.Steps.Masks = append(slices.Clone(opts.Steps.Masks), own.Homes...)
	return opts
}

// OwnUserHomes returns the directories to mask as the operator's home, each once.
// They are account, the home the user database names, and the one HOME names.
// It returns an error for a home that is the root directory or no absolute path, which no runner could mask.
func OwnUserHomes(account string) ([]string, error) {
	homes := []string{account}
	named, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("farmserve: find the home directory to mask: %w", err)
	}
	if filepath.Clean(named) != filepath.Clean(account) {
		homes = append(homes, named)
	}
	for _, home := range homes {
		if !filepath.IsAbs(home) || filepath.Clean(home) == "/" {
			return nil, fmt.Errorf("farmserve: the home directory %q cannot be masked; "+
				"way forward: give the user a home directory of its own, then run `lym machine start`", home)
		}
	}
	return homes, nil
}

// ownUserRefusal returns the refusal of own-user mode for cause, as a machine that failed a start probe.
func ownUserRefusal(cause error) error {
	return fmt.Errorf("%w:\n%w", ErrMachineProbe, ownUserNeeds(cause))
}

// ownUserNeeds returns cause with everything own-user mode needs of the machine as its way forward.
func ownUserNeeds(cause error) error {
	return fmt.Errorf("own-user mode serves no peer here: %w; way forward: check that kernel.unprivileged_userns_clone, "+
		"where the kernel has it, is 1 and kernel.apparmor_restrict_unprivileged_userns, where it has it, is 0; "+
		"that the operator's user has an entry in %s and in %s; "+
		"and that newuidmap and newgidmap from the uidmap package are installed, "+
		"each of which takes a root step to change; then run `lym machine start` outside any agent session",
		cause, subordinateUIDFile, subordinateGIDFile)
}
