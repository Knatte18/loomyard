// hubregistry.go keeps the machine record of hubs in the hub directory.
// Record writes it, and Lookup, Live and Find read it.

package hubregistry

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

// RecordFileName is the name of the machine record of hubs, in the hub directory.
// An older binary keeps it directly in the per-user state directory under the same name.
const RecordFileName = "hubs.json"

// HubPathKey is the JSON key of an entry's hub path in the machine record.
// A reader that scans the record's text for a hub names this key.
const HubPathKey = "hub_path"

// lockFileName is the name of the machine record's lock file, beside the record, since the record belongs to no hub.
const lockFileName = "hubs.lock"

// ErrUnresolved is wrapped by the refusal of a shortname that names no hub or more than one hub on this machine.
// A record that cannot be read does not match it.
var ErrUnresolved = errors.New("creel: shortname does not name exactly one hub")

// ErrSharedShortname is wrapped by the refusal of a shortname that several hubs on this machine read.
// Such a refusal matches ErrUnresolved too.
var ErrSharedShortname = errors.New("creel: several hubs read one shortname")

// unresolvedError carries a refusal's own text and matches ErrUnresolved.
type unresolvedError string

func (e unresolvedError) Error() string { return string(e) }

func (e unresolvedError) Is(target error) bool { return target == ErrUnresolved }

// sharedShortnameError carries a refusal's own text and matches ErrSharedShortname and ErrUnresolved.
type sharedShortnameError string

func (e sharedShortnameError) Error() string { return string(e) }

func (e sharedShortnameError) Is(target error) bool {
	return target == ErrSharedShortname || target == ErrUnresolved
}

// SharedShortnameWayForward is the way forward of a refusal of a shortname that several hubs on this machine read.
// No lym verb removes a hub or changes a recorded shortname, so the operator removes every hub but one by hand.
const SharedShortnameWayForward = "way forward: the operator keeps the hub in use and deletes or moves the directory of each other hub, " +
	"from a shell outside any lym session; no lym verb removes a hub or changes a recorded shortname, " +
	"and a hub whose directory is gone no longer counts"

// SharedShortnameRefusal answers the refusal of a shortname that every hub at paths reads.
// It names the paths and the way forward.
func SharedShortnameRefusal(shortname string, paths []string) string {
	return fmt.Sprintf("hubs need distinct shortnames, but %d hubs on this machine read the shortname %q: %s; %s",
		len(paths), shortname, strings.Join(paths, ", "), SharedShortnameWayForward)
}

// Entry is one hub of the machine record.
type Entry struct {
	// HubPath is the absolute path of the hub.
	HubPath string `json:"hub_path"`
	// Shortname is the shortname the hub recorded itself under.
	Shortname string `json:"shortname"`
	// SocketPath is the path of the hub's creel socket; an older binary's machine-record entry has none.
	SocketPath string `json:"socket_path,omitempty"`
	// Repository is the GitHub repository, owner/repo, the hub works on; empty when it names none.
	Repository string `json:"repository,omitempty"`
	// RecordedAt is the time the hub was last recorded.
	RecordedAt time.Time `json:"recorded_at"`
}

// recordFile is the JSON object the machine record holds.
type recordFile struct {
	Hubs []Entry `json:"hubs"`
}

// HubDir answers the hub directory under stateDir, the per-user lym state directory.
// It holds the machine record and its lock, and nothing else.
func HubDir(stateDir string) string {
	return filepath.Join(stateDir, lymdirs.HubsDirName)
}

// Records reads and writes the machine record of one machine.
// The zero Records is not valid: StateDir must be set.
type Records struct {
	// StateDir is the per-user lym state directory the hub directory sits in.
	StateDir string
}

// Open returns the Records of the hub directory under stateDir.
func Open(stateDir string) (Records, error) {
	return Records{StateDir: stateDir}, nil
}

// Record upserts entry into the machine record.
// It drops every other entry whose hub is certainly gone.
// An entry whose Bolt record is absent, and one whose path cannot be told gone, is kept.
// The read and the write happen under one lock, so concurrent daemons lose no entry.
func (r Records) Record(entry Entry) error {
	path, lockPath := r.recordPaths()
	err := state.UpdateJSON(path, lockPath, func(cur recordFile, _ bool) (recordFile, error) {
		next := recordFile{Hubs: []Entry{entry}}
		for _, kept := range cur.Hubs {
			if kept.HubPath == entry.HubPath || entryGone(kept) {
				continue
			}
			next.Hubs = append(next.Hubs, kept)
		}
		return next, nil
	})
	if err != nil {
		return refuseUnreadable(path, err)
	}
	return nil
}

// Find answers the machine-record entry of the hub at hubPath.
// An entry counts only while the hub's Bolt record reads the entry's shortname.
// It answers false when the record does not list the hub.
func (r Records) Find(hubPath string) (Entry, bool, error) {
	live, err := r.Live()
	if err != nil {
		return Entry{}, false, err
	}
	at := slices.IndexFunc(live, func(entry Entry) bool { return entry.HubPath == hubPath })
	if at < 0 {
		return Entry{}, false, nil
	}
	return live[at], true, nil
}

// Lookup answers the path of the one hub that recorded shortname.
// A hub counts only while its Bolt record reads shortname.
// It refuses, wrapping ErrUnresolved, when no hub or several hubs read it, and the refusal names the way forward.
func (r Records) Lookup(shortname string) (string, error) {
	live, err := r.Live()
	if err != nil {
		return "", err
	}
	var paths []string
	for _, entry := range live {
		if entry.Shortname == shortname {
			paths = append(paths, entry.HubPath)
		}
	}
	sort.Strings(paths)
	switch len(paths) {
	case 1:
		return paths[0], nil
	case 0:
		return "", unresolvedError(fmt.Sprintf("creel: no hub with the shortname %q is recorded on this machine; way forward: run lym creel inbox in that hub once", shortname))
	default:
		return "", sharedShortnameError("creel: " + SharedShortnameRefusal(shortname, paths))
	}
}

// Live answers every hub mail across hubs can address, in shortname order.
// A machine-record entry counts only while the hub's Bolt record reads the entry's shortname,
// and the entries of an older binary's record count for the hubs the machine record lacks.
func (r Records) Live() ([]Entry, error) {
	recorded, err := r.machineEntries()
	if err != nil {
		return nil, err
	}
	var live []Entry
	for _, entry := range recorded {
		if got, found := fabricengine.ReadShortname(fabriclayout.BoltDir(entry.HubPath)); !found || got != entry.Shortname {
			continue
		}
		live = append(live, entry)
	}
	sortEntries(live)
	return live, nil
}

// machineEntries reads the machine record.
// It adds the entries of an older binary's record for the hubs the machine record lacks.
// An absent file reads as no entries.
func (r Records) machineEntries() ([]Entry, error) {
	path, lockPath := r.recordPaths()
	file, _, err := state.ReadJSON[recordFile](path, lockPath)
	if err != nil {
		return nil, refuseUnreadable(path, err)
	}
	entries := file.Hubs
	legacyPath := filepath.Join(r.StateDir, RecordFileName)
	legacy, _, err := state.ReadJSON[recordFile](legacyPath, filepath.Join(r.StateDir, lockFileName))
	if err != nil {
		return nil, refuseUnreadable(legacyPath, err)
	}
	for _, entry := range legacy.Hubs {
		if !slices.ContainsFunc(entries, func(kept Entry) bool { return kept.HubPath == entry.HubPath }) {
			entries = append(entries, entry)
		}
	}
	return entries, nil
}

// recordPaths returns the machine record and its lock file in the hub directory.
func (r Records) recordPaths() (path, lockPath string) {
	dir := HubDir(r.StateDir)
	return filepath.Join(dir, RecordFileName), filepath.Join(dir, lockFileName)
}

// sortEntries orders entries by shortname, then by hub path.
func sortEntries(entries []Entry) {
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Shortname != entries[j].Shortname {
			return entries[i].Shortname < entries[j].Shortname
		}
		return entries[i].HubPath < entries[j].HubPath
	})
}

// entryGone reports whether the entry's hub is certainly gone.
// The hub is gone when its path does not exist, or when its Bolt record reads another shortname.
// A path a stat cannot settle and an absent Bolt record keep the entry.
func entryGone(entry Entry) bool {
	if _, err := os.Stat(entry.HubPath); errors.Is(err, fs.ErrNotExist) {
		return true
	}
	got, found := fabricengine.ReadShortname(fabriclayout.BoltDir(entry.HubPath))
	return found && got != entry.Shortname
}

// refuseUnreadable turns a record that cannot be decoded into a refusal naming the file and the way forward.
// Any other error passes through unchanged.
func refuseUnreadable(path string, err error) error {
	if errors.Is(err, state.ErrDecode) {
		return fmt.Errorf("creel: the record of hubs %s cannot be decoded: %w; way forward: remove %s, after which lym creel inbox in each hub, a minute on, records it again", path, err, path)
	}
	return err
}
