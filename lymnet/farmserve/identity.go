// identity.go holds the user a peer's runs run as: the server's own, or a subordinate id of the operator's.
// It also holds the reading of the subordinate id ranges and the choice of a peer's id.

package farmserve

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// The files that name each user's subordinate id ranges.
const (
	subordinateUIDFile = "/etc/subuid"
	subordinateGIDFile = "/etc/subgid"
)

// IDRange is a range of user or group ids a user may hand to a user namespace of its own.
type IDRange struct {
	First, Count int
}

// SubordinateIDs are the operator's ranges of subordinate user and group ids, each in its file's order.
type SubordinateIDs struct {
	UIDs, GIDs []IDRange
}

// IDFiles are the files the subordinate id ranges are read from; an empty path means the system's own.
type IDFiles struct {
	UIDs, GIDs string
}

// Read returns the ranges the files give the user named name, whose user id is uid.
// It returns an error naming the file that gives the user none.
func (f IDFiles) Read(name string, uid int) (SubordinateIDs, error) {
	uids, uidErr := readIDRanges(f.UIDs, subordinateUIDFile, name, uid)
	gids, gidErr := readIDRanges(f.GIDs, subordinateGIDFile, name, uid)
	return SubordinateIDs{UIDs: uids, GIDs: gids}, errors.Join(uidErr, gidErr)
}

// readIDRanges returns the ranges the file at path, or at system when path is empty, gives the user.
// A line holds the user's name or id, the first id and the count, separated by colons.
func readIDRanges(path, system, name string, uid int) ([]IDRange, error) {
	if path == "" {
		path = system
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read the subordinate ids: %w", err)
	}
	var ranges []IDRange
	for line := range strings.Lines(string(data)) {
		fields := strings.Split(strings.TrimSpace(line), ":")
		if len(fields) != 3 || (fields[0] != name && fields[0] != strconv.Itoa(uid)) {
			continue
		}
		first, firstErr := strconv.Atoi(fields[1])
		count, countErr := strconv.Atoi(fields[2])
		if firstErr == nil && countErr == nil && first > 0 && count > 0 {
			ranges = append(ranges, IDRange{First: first, Count: count})
		}
	}
	if len(ranges) == 0 {
		return nil, fmt.Errorf("%s gives user %s no subordinate range", path, name)
	}
	return ranges, nil
}

// runIdentity is the user and group a peer's runs run as.
// The zero runIdentity is the server's own user, which then owns everything the runs do.
type runIdentity struct {
	uid, gid int
}

// separate reports whether the identity is another user than the server's.
func (id runIdentity) separate() bool {
	return id != runIdentity{}
}

// own makes path itself belong to the identity, and nothing when the identity is the server's own.
func (id runIdentity) own(path string) error {
	if !id.separate() {
		return nil
	}
	return os.Lchown(path, id.uid, id.gid)
}

// ownTree makes dir and everything below it belong to the identity, following no symlink.
func (id runIdentity) ownTree(dir string) error {
	if !id.separate() {
		return nil
	}
	return filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return id.own(path)
	})
}

// identityAt returns the nth identity of ids, counted from 0, and false when the ranges hold fewer.
// Only the first range of each kind is used.
func (ids SubordinateIDs) identityAt(n int) (runIdentity, bool) {
	if n < 0 || n >= ids.UIDs[0].Count || n >= ids.GIDs[0].Count {
		return runIdentity{}, false
	}
	return runIdentity{uid: ids.UIDs[0].First + n, gid: ids.GIDs[0].First + n}, true
}

// identityOfPeer returns the identity of the peer whose caches lie at dir, beside every other peer's.
// The owner of that directory is the only record of it, so a peer keeps its id for as long as its caches stand.
// A peer with no directory yet gets the first identity no other peer's directory belongs to.
func (ids SubordinateIDs) identityOfPeer(dir string) (runIdentity, error) {
	if uid, err := ownerOf(dir); err == nil {
		if id, ok := ids.identityAt(uid - ids.UIDs[0].First); ok {
			return id, nil
		}
		return runIdentity{}, fmt.Errorf("farmserve: %s belongs to user %d, outside the operator's subordinate range; "+
			"way forward: remove that directory as root, which holds caches alone", dir, uid)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return runIdentity{}, fmt.Errorf("farmserve: read the owner of a peer's caches: %w", err)
	}
	names, err := dirNames(filepath.Dir(dir))
	if err != nil {
		return runIdentity{}, fmt.Errorf("farmserve: list the peers' caches: %w", err)
	}
	taken := map[int]bool{}
	for _, name := range names {
		if uid, err := ownerOf(filepath.Join(filepath.Dir(dir), name)); err == nil {
			taken[uid] = true
		}
	}
	for n := 0; ; n++ {
		id, ok := ids.identityAt(n)
		if !ok {
			return runIdentity{}, errors.New("farmserve: the operator's subordinate ranges hold no id for another peer; " +
				"way forward: run `lym peer block <machine>` here for a peer this machine no longer uses, " +
				"or `lym peer leave` on the machine no longer used, or widen the operator's ranges in " +
				subordinateUIDFile + " and " + subordinateGIDFile + " as root, then run `lym machine start`")
		}
		if !taken[id.uid] {
			return id, nil
		}
	}
}
