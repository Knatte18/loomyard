// hubregistry.go keeps the machine record of hubs and the area registry in the hub directory.
// Record and RecordArea write them, and Lookup, Live and Find read both.

package hubregistry

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

// RecordFileName is the name of the machine record of hubs, in the hub directory.
// An older binary keeps it directly in the per-user state directory under the same name.
const RecordFileName = "hubs.json"

// lockFileName is the name of the machine record's lock file, beside the record, since the record belongs to no hub.
const lockFileName = "hubs.lock"

// AreaRecordFileName is the name of the area registry, in the hub directory.
const AreaRecordFileName = "area-hubs.json"

// areaLockFileName is the name of the area registry's lock file, beside the registry.
const areaLockFileName = "area-hubs.lock"

// ErrUnresolved is wrapped by the refusal of a shortname that names no hub or more than one hub on this machine.
// A record that cannot be read does not match it.
var ErrUnresolved = errors.New("creel: shortname does not name exactly one hub")

// unresolvedError carries a refusal's own text and matches ErrUnresolved.
type unresolvedError string

func (e unresolvedError) Error() string { return string(e) }

func (e unresolvedError) Is(target error) bool { return target == ErrUnresolved }

// Entry is one hub of the machine record or of the area registry.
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
	// Area is true for an entry of the area registry, whose hub is an area hub; it is not stored.
	Area bool `json:"-"`
}

// recordFile is the JSON object the machine record and the area registry hold.
type recordFile struct {
	Hubs []Entry `json:"hubs"`
}

// HubDir answers the hub directory under stateDir, the per-user lym state directory.
// It holds the machine record and the area registry with their locks, and nothing else.
func HubDir(stateDir string) string {
	return filepath.Join(stateDir, lymdirs.HubsDirName)
}

// AreaCheck reports whether the area of the hub at hubPath is off and no scope of it holds a process.
// A true answer ends the hub's place in the area registry.
type AreaCheck func(hubPath string) (bool, error)

// Records reads and writes the machine record and the area registry of one machine.
// The zero Records is not valid: StateDir and AreaOff must be set.
type Records struct {
	// StateDir is the per-user lym state directory the hub directory sits in.
	StateDir string
	// Inside is true when the caller runs inside an area.
	// Inside, a hub's entry is taken as recorded, since no other hub's files are read there,
	// and an older binary's record is not read.
	Inside bool
	// AreaOff answers the check one read or write of the records judges every hub's area by.
	// Each read or write asks for a check of its own, so a check may hold what it read for the life of that one pass.
	AreaOff func() AreaCheck
}

// Open returns the Records of the hub directory under stateDir.
// It learns from this process's own `/proc` entries whether it runs inside an area.
// It judges an area off from the hub's area file, its area.enabled and the processes of its scopes.
// It reads the processes at most once per read or write of the records.
func Open(stateDir string) (Records, error) {
	proc := areaengine.HostProc()
	_, inside, err := proc.Self()
	if err != nil {
		return Records{}, fmt.Errorf("creel: tell whether this process runs inside an area: %w", err)
	}
	return Records{StateDir: stateDir, Inside: inside, AreaOff: func() AreaCheck {
		// No area runs off Linux, where there are no processes to scan.
		if runtime.GOOS != "linux" {
			return func(string) (bool, error) { return true, nil }
		}
		return areaCheck(proc)
	}}, nil
}

// IsAreaHub reports whether the hub at hubPath is an area hub:
// its area file exists and its area.enabled is on, or a scope of its area holds a process.
// A switch that cannot be read counts as on.
// The area registry lists a hub only while that holds.
func (r Records) IsAreaHub(hubPath string) (bool, error) {
	off, err := r.AreaOff()(hubPath)
	if err != nil {
		return false, err
	}
	return !off, nil
}

// areaCheck returns the check of one pass, which reads the processes of proc at most once for every hub it judges.
func areaCheck(proc areaengine.Proc) AreaCheck {
	judge := proc.NewAreaJudge()
	return func(hubPath string) (bool, error) {
		configDir, err := areaengine.UserConfigDir()
		if err != nil {
			return false, err
		}
		isAreaHub, err := judge.IsAreaHub(configDir, hubPath)
		return !isAreaHub, err
	}
}

// Record upserts entry into the machine record.
// It drops every other entry whose hub is certainly gone.
// An entry whose Bolt record is absent, and one whose path cannot be told gone, is kept.
// An area hub's entry is kept without a read under the hub.
// The read and the write happen under one lock, so concurrent daemons lose no entry.
func (r Records) Record(entry Entry) error {
	path, lockPath := r.recordPaths()
	entry.Area = false
	areaOff := r.AreaOff()
	var areaErr error
	err := state.UpdateJSON(path, lockPath, func(cur recordFile, _ bool) (recordFile, error) {
		next := recordFile{Hubs: []Entry{entry}}
		for _, kept := range cur.Hubs {
			if kept.HubPath == entry.HubPath {
				continue
			}
			off, err := areaOff(kept.HubPath)
			if err != nil {
				areaErr = err
			}
			if err == nil && off && entryGone(kept) {
				continue
			}
			next.Hubs = append(next.Hubs, kept)
		}
		return next, nil
	})
	if err != nil {
		return refuseUnreadable(path, err)
	}
	return areaErr
}

// RecordArea upserts entry into the area registry, which only the start of a hub's area writes.
// It drops every other entry whose area is off with no scope of it holding a process.
// The read and the write happen under one lock.
func (r Records) RecordArea(entry Entry) error {
	path, lockPath := r.areaPaths()
	entry.Area = false
	areaOff := r.AreaOff()
	var offErr error
	err := state.UpdateJSON(path, lockPath, func(cur recordFile, _ bool) (recordFile, error) {
		next := recordFile{Hubs: []Entry{entry}}
		for _, kept := range cur.Hubs {
			if kept.HubPath == entry.HubPath {
				continue
			}
			off, err := areaOff(kept.HubPath)
			if err != nil {
				offErr = err
			}
			if off && err == nil {
				continue
			}
			next.Hubs = append(next.Hubs, kept)
		}
		return next, nil
	})
	if err != nil {
		return refuseUnreadable(path, err)
	}
	return offErr
}

// AreaHubs answers the entries of the area registry whose hub is still an area hub, in shortname order.
// An entry whose area is off with no scope of it holding a process is left out.
func (r Records) AreaHubs() ([]Entry, error) {
	return r.areaHubs(r.AreaOff())
}

// areaHubs answers what AreaHubs does, judging each entry's area by areaOff.
func (r Records) areaHubs(areaOff AreaCheck) ([]Entry, error) {
	path, lockPath := r.areaPaths()
	file, _, err := state.ReadJSON[recordFile](path, lockPath)
	if err != nil {
		return nil, refuseUnreadable(path, err)
	}
	var hubs []Entry
	for _, entry := range file.Hubs {
		off, err := areaOff(entry.HubPath)
		if err != nil {
			return nil, err
		}
		if !off {
			entry.Area = true
			hubs = append(hubs, entry)
		}
	}
	sortEntries(hubs)
	return hubs, nil
}

// Find answers the entry of the hub at hubPath: its area-registry entry for an area hub, else its machine-record entry.
// Outside an area a machine-record entry counts only while the hub's Bolt record reads the entry's shortname.
// It answers false when neither lists the hub.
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
// An area hub counts by its area-registry entry alone.
// Outside an area another hub counts only while its Bolt record reads shortname; inside one it counts as recorded.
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
		return "", unresolvedError(fmt.Sprintf("creel: mail across hubs needs distinct shortnames, but %d hubs on this machine read the shortname %q; way forward: remove the extra clone, since a recorded shortname never changes; the hubs are %s", len(paths), shortname, strings.Join(paths, ", ")))
	}
}

// Live answers every hub mail across hubs can address, in shortname order:
// each area hub's area-registry entry, then each other hub's machine-record entry.
// Outside an area a machine-record entry counts only while the hub's Bolt record reads the entry's shortname,
// and the entries of an older binary's record count for the hubs the machine record lacks.
// Outside an area the machine-record entry of an area hub the registry does not list is left out unread.
func (r Records) Live() ([]Entry, error) {
	areaOff := r.AreaOff()
	live, err := r.areaHubs(areaOff)
	if err != nil {
		return nil, err
	}
	recorded, err := r.machineEntries()
	if err != nil {
		return nil, err
	}
	for _, entry := range recorded {
		if slices.ContainsFunc(live, func(listed Entry) bool { return listed.HubPath == entry.HubPath }) {
			continue
		}
		if !r.Inside {
			off, err := areaOff(entry.HubPath)
			if err != nil {
				return nil, err
			}
			if !off {
				continue
			}
			if got, found := fabricengine.ReadShortname(fabriclayout.BoltDir(entry.HubPath)); !found || got != entry.Shortname {
				continue
			}
		}
		live = append(live, entry)
	}
	sortEntries(live)
	return live, nil
}

// machineEntries reads the machine record.
// Outside an area it adds the entries of an older binary's record for the hubs the machine record lacks.
// An absent file reads as no entries.
func (r Records) machineEntries() ([]Entry, error) {
	path, lockPath := r.recordPaths()
	file, _, err := state.ReadJSON[recordFile](path, lockPath)
	if err != nil {
		return nil, refuseUnreadable(path, err)
	}
	entries := file.Hubs
	if r.Inside {
		return entries, nil
	}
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

// areaPaths returns the area registry and its lock file in the hub directory.
func (r Records) areaPaths() (path, lockPath string) {
	dir := HubDir(r.StateDir)
	return filepath.Join(dir, AreaRecordFileName), filepath.Join(dir, areaLockFileName)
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
