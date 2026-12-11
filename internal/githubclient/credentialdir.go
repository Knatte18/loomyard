// credentialdir.go resolves lym's per-user credential directory, which no tent may read.
// It moves into it the token files an older lym kept in the per-user config directory, the old place.
// It also names the token files left at the old place and gh's hosts file, which a tent must not read either.

package githubclient

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// ghConfigDirEnv names the variable gh takes its config directory from ahead of every other.
const ghConfigDirEnv = "GH_CONFIG_DIR"

// ghConfigDirName is gh's config directory under the user's config base.
const ghConfigDirName = "gh"

// ghHostsFileName is the file in gh's config directory that holds the token of each host gh is logged in to.
const ghHostsFileName = "hosts.yml"

// ErrNoCredentialDir is returned when no environment variable resolves lym's per-user credential directory.
var ErrNoCredentialDir = errors.New("githubclient: no per-user directory for lym's credentials; way forward: set HOME, XDG_STATE_HOME or LOCALAPPDATA to an absolute path")

// ErrCredentialMigration marks a failed move of token files from lym's config directory into its credential directory.
// Each file it did not move stays where it was.
var ErrCredentialMigration = errors.New("githubclient: the token files in lym's per-user config directory did not all move to its credential directory")

// CredentialDir returns lym's per-user credential directory, under its per-user state directory.
// The GitHub token cache, the Slack token file and each closed area's token directory live there.
// No tent may read it.
// Outside a tent it first moves each token file it finds at the old place, the config directory, under a lock:
// one the credential directory lacks moves, a newer one replaces the credential directory's, and an older one is removed.
// Inside a tent it reads neither place and creates nothing.
// A directory that does not resolve is an error matching ErrNoCredentialDir, with no directory.
// A move that fails is an error matching ErrCredentialMigration that comes with the directory,
// so a caller that can go on while a token file stays at the old place still has it.
func CredentialDir() (string, error) {
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrNoCredentialDir, err)
	}
	dir := filepath.Join(stateDir, lymdirs.CredentialDirName)
	if tenting.Inside() {
		return dir, nil
	}
	if err := migrateCredentials(dir); err != nil {
		return dir, fmt.Errorf("%w: %w", ErrCredentialMigration, err)
	}
	return dir, nil
}

// OldPlaceTokenFiles returns the path of each token file at the old place that exists now.
// The old place is lym's per-user config directory, where a lym older than the credential directory writes them.
// Inside a tent it reads nothing and returns none.
// A config directory that does not resolve holds none.
// A closed area denies listing that directory.
// There it returns the paths of the GitHub token cache and the Slack token file, whether or not they exist.
// Outside an area an unlistable directory is an error, since it can hide an area token directory that opens by name.
func OldPlaceTokenFiles() ([]string, error) {
	if tenting.Inside() {
		return nil, nil
	}
	oldDir, ok := standalonestate.UserConfigDir()
	if !ok {
		return nil, nil
	}
	names, err := oldPlaceTokenNames(oldDir)
	if errors.Is(err, fs.ErrPermission) && AreaTokenFile() != "" {
		names, err = []string{credentialFileName, lymdirs.SlackTokenFileName}, nil
	}
	if err != nil {
		return nil, err
	}
	paths := make([]string, 0, len(names))
	for _, name := range names {
		paths = append(paths, filepath.Join(oldDir, name))
	}
	return paths, nil
}

// GHHostsFile returns the path of gh's hosts file, which holds the token of each host gh is logged in to.
// It resolves gh's config directory as gh does on Linux:
// GH_CONFIG_DIR, else gh under XDG_CONFIG_HOME, else `~/.config/gh`.
// It returns ("", false) when none of those variables is set.
func GHHostsFile() (string, bool) {
	if dir := os.Getenv(ghConfigDirEnv); dir != "" {
		return filepath.Join(dir, ghHostsFileName), true
	}
	if base := os.Getenv("XDG_CONFIG_HOME"); base != "" {
		return filepath.Join(base, ghConfigDirName, ghHostsFileName), true
	}
	if home := os.Getenv("HOME"); home != "" {
		return filepath.Join(home, ".config", ghConfigDirName, ghHostsFileName), true
	}
	return "", false
}

// migrateCredentials moves each token file at the old place into dir, under the migration lock in dir.
// A file that does not move stays at the old place, and the others still move.
// With no token file at the old place it creates nothing and takes no lock.
// An old place this process may not list, as inside a closed area, is left as it is and is no error.
func migrateCredentials(dir string) error {
	oldDir, ok := standalonestate.UserConfigDir()
	if !ok {
		return nil
	}
	pending, err := oldPlaceTokenNames(oldDir)
	if errors.Is(err, fs.ErrPermission) {
		return nil
	}
	if err != nil || len(pending) == 0 {
		return err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	held, err := lock.AcquireWriteLock(filepath.Join(dir, lymdirs.CredentialMigrationLockName))
	if err != nil {
		return err
	}
	// Listed again under the lock: another process may have moved some meanwhile.
	names, err := oldPlaceTokenNames(oldDir)
	errs := []error{err}
	for _, name := range names {
		if err := migrateTokenFile(filepath.Join(oldDir, name), filepath.Join(dir, name)); err != nil {
			errs = append(errs, err)
			continue
		}
		if sub := filepath.Dir(name); sub != "." {
			// An area's token directory holds its token alone; one that still holds another file stays, holding no token.
			_ = os.Remove(filepath.Join(oldDir, sub))
		}
	}
	return errors.Join(append(errs, held.Release())...)
}

// oldPlaceTokenNames answers, relative to oldDir, each token file oldDir holds:
// the GitHub token cache, the Slack token file and the token file of each area token directory.
// A link named as an area token directory is taken as one, so the token behind it is moved or probed too.
// A token whose presence cannot be read is listed.
// An oldDir that does not exist holds none.
func oldPlaceTokenNames(oldDir string) ([]string, error) {
	entries, err := os.ReadDir(oldDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		switch {
		case name == credentialFileName || name == lymdirs.SlackTokenFileName:
			names = append(names, name)
		case (entry.IsDir() || entry.Type()&fs.ModeSymlink != 0) && strings.HasPrefix(name, lymdirs.AreaTokenDirPrefix):
			token := filepath.Join(name, lymdirs.AreaTokenFileName)
			if _, err := os.Lstat(filepath.Join(oldDir, token)); errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) {
				// A link to a file is no directory and holds no token.
				continue
			}
			// A token that cannot be judged is listed too, so its move reports it and a tent check probes it.
			names = append(names, token)
		}
	}
	return names, nil
}

// migrateTokenFile moves the token file at oldPath to newPath when newPath holds none or an older one;
// otherwise it removes the file at oldPath.
// A file at oldPath that is not a regular file is an error and stays:
// a link would move as a link and leave the token at its target, where no tent check looks.
// Across filesystems the file is copied, then removed.
func migrateTokenFile(oldPath, newPath string) error {
	oldInfo, err := os.Lstat(oldPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !oldInfo.Mode().IsRegular() {
		return fmt.Errorf("%s is not a regular file, so it stays where a tent check probes it; way forward: replace it with the file it stands for", oldPath)
	}
	newInfo, err := os.Lstat(newPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err == nil && !oldInfo.ModTime().After(newInfo.ModTime()) {
		return os.Remove(oldPath)
	}
	if err := os.MkdirAll(filepath.Dir(newPath), 0o700); err != nil {
		return err
	}
	if err := os.Rename(oldPath, newPath); !errors.Is(err, syscall.EXDEV) {
		return err
	}
	return copyTokenFile(oldPath, newPath)
}

// copyTokenFile moves the token file at oldPath to newPath on another filesystem, which a rename cannot reach.
// It writes a temp file readable by its owner alone beside newPath, renames it onto newPath, then removes oldPath.
func copyTokenFile(oldPath, newPath string) error {
	data, err := os.ReadFile(oldPath)
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(newPath), filepath.Base(newPath)+".*.tmp")
	if err != nil {
		return err
	}
	_, writeErr := temp.Write(data)
	if err := errors.Join(writeErr, temp.Close()); err != nil {
		return errors.Join(err, os.Remove(temp.Name()))
	}
	if err := os.Rename(temp.Name(), newPath); err != nil {
		return errors.Join(err, os.Remove(temp.Name()))
	}
	return os.Remove(oldPath)
}
