// linkline.go keeps the operator's authorized keys file matching the record for a peer's key line.

package peerengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/internal/records"
)

const (
	// linkLineLockSuffix follows the record's path in the name of the lock that guards the authorized keys file's lines.
	linkLineLockSuffix = ".authorized-keys.lock"
	// linkLineDirMode is the mode of an authorized keys directory the package makes.
	linkLineDirMode = 0o700
	// linkVerb is the word of the lym command line that serves an own-user runner's session, as in `lym peer link <peer>`.
	linkVerb = "peer link"
)

// HasLinkLine reports whether the operator's authorized keys file holds a relay key line for peer.
// A missing file or a machine with no authorized keys file named holds none.
func HasLinkLine(dirs Dirs, peer string) (bool, error) {
	if dirs.AuthorizedKeys == "" {
		return false, nil
	}
	pieces, _, err := readKeyLines(resolvedKeysPath(dirs.AuthorizedKeys))
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(pieces, func(piece string) bool { return isLinkLineOf(piece, peer) }), nil
}

// SyncLinkLine makes the operator's authorized keys file match the record for peer.
// A linked peer of a joined machine has one key line in two cases.
// One is that this machine admitted it over SSH.
// The other is that it serves as its own user and farms for this machine while this machine joined to send.
// Any other peer has none.
// It leaves every line that is not the peer's own byte for byte.
// It touches no file when the content already matches.
// It writes nothing on a machine whose Dirs name no authorized keys file or no lym.
func SyncLinkLine(dirs Dirs, peer string) error {
	if dirs.AuthorizedKeys == "" || dirs.Lym == "" {
		return nil
	}
	if err := validateMachineName(peer); err != nil {
		return err
	}
	held, err := filelock.Acquire(dirs.linkLineLockPath())
	if err != nil {
		return fmt.Errorf("lock the authorized keys of peer %s: %w", peer, err)
	}
	defer held.Release()

	record, err := ReadRecord(dirs)
	if err != nil {
		return err
	}
	line := ""
	if index := slices.IndexFunc(record.Peers, func(candidate Peer) bool { return candidate.Name == peer }); index >= 0 && record.Joined {
		held := record.Peers[index]
		if held.SSHLink.Admitted || record.Send && held.Mode == ModeOwnUser && held.Farms {
			if line, err = linkLine(dirs.Lym, dirs.Path, held); err != nil {
				return err
			}
		}
	}

	target := resolvedKeysPath(dirs.AuthorizedKeys)
	pieces, exists, err := readKeyLines(target)
	if err != nil {
		return err
	}
	next := withLinkLine(pieces, peer, line)
	if slices.Equal(pieces, next) {
		return nil
	}
	if !exists {
		if err := os.MkdirAll(filepath.Dir(target), linkLineDirMode); err != nil {
			return fmt.Errorf("make the directory of %s: %w", target, err)
		}
	}
	if err := records.WriteFile(target, []byte(strings.Join(next, "")), secretFileMode); err != nil {
		return fmt.Errorf("write %s: %w", target, err)
	}
	return nil
}

// linkLine returns the relay key line of peer: its key, restricted to the forced command that serves its session.
// lym is the program the command runs, and path the PATH it runs with, left out when empty.
// Each is quoted for the shell sshd runs the command with, and then for the double quotes of the option.
func linkLine(lym, path string, peer Peer) (string, error) {
	key, err := authorizedKey(peer.PublicKey)
	if err != nil {
		return "", fmt.Errorf("peer %s: %w", peer.Name, err)
	}
	command := shellQuote(lym) + " " + linkVerb + " " + peer.Name
	if path != "" {
		command = "PATH=" + shellQuote(path) + " " + command
	}
	// Only a quote is escaped in an option's double quotes; a backslash or a line break there cannot be written faithfully.
	if strings.ContainsAny(lym+path, "\\\r\n") {
		return "", errors.New("the path of lym and the PATH of the writing process hold no backslash or line break")
	}
	command = strings.ReplaceAll(command, `"`, `\"`)
	return `restrict,command="` + command + `" ` + key + " " + peerKeyCommentPrefix + peer.Name, nil
}

// resolvedKeysPath returns the file path names, following a symbolic link to the real file when there is one.
func resolvedKeysPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

// readKeyLines returns the lines of the file at path, each with its line break, and whether the file exists.
func readKeyLines(path string) ([]string, bool, error) {
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read %s: %w", path, err)
	}
	lines := strings.SplitAfter(string(content), "\n")
	return slices.DeleteFunc(lines, func(piece string) bool { return piece == "" }), true, nil
}

// isLinkLineOf reports whether piece is a relay key line of peer, by the comment that closes it.
func isLinkLineOf(piece, peer string) bool {
	return strings.HasSuffix(strings.TrimRight(piece, "\r\n"), " "+peerKeyCommentPrefix+peer)
}

// withLinkLine returns pieces with the relay key lines of peer replaced by line, or dropped when line is empty.
// The line takes the place of the first line it replaces, and goes last when there was none.
func withLinkLine(pieces []string, peer, line string) []string {
	var next []string
	placed := line == ""
	for _, piece := range pieces {
		switch {
		case !isLinkLineOf(piece, peer):
			next = append(next, piece)
		case !placed:
			next = append(next, line+"\n")
			placed = true
		}
	}
	if !placed {
		if len(next) > 0 && !strings.HasSuffix(next[len(next)-1], "\n") {
			next[len(next)-1] += "\n"
		}
		next = append(next, line+"\n")
	}
	return next
}
