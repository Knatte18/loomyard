// hubdirectory.go implements the creelengine HubDirectory seam.
// It serves the machine record and the area registry of hubs, the hub geometry, the daemon spawn and the trusted hubs.
// It also resolves the creel geometry of this process's own hub, inside an area or outside one.

package creelcli

import (
	"errors"
	"fmt"
	"runtime"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelconfig"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lymtemp"
)

var _ creelengine.HubDirectory = (*hubDirectory)(nil)

// hubDirectory serves one hub's daemon with the records of hubs, the hub geometry, daemon spawns and the trusted hubs.
type hubDirectory struct {
	// own is the geometry of the hub the daemon serves.
	own      creelengine.Geometry
	tempRoot string
	// records reads and writes the records of hubs; registryErr is why they could not be opened, or nil.
	records     hubregistry.Records
	registryErr error
}

// newHubDirectory returns the directory of the hub of own.
// It records that hub in records and builds other hubs' sockets under tempRoot.
// A non-nil registryErr makes the record operations refuse, naming that cause,
// so a hub without a readable state directory still serves its own strands.
func newHubDirectory(own creelengine.Geometry, tempRoot string, records hubregistry.Records, registryErr error) *hubDirectory {
	return &hubDirectory{own: own, tempRoot: tempRoot, records: records, registryErr: registryErr}
}

// daemonHubs returns the directory for the daemon of the hub of own.
// It opens the records of hubs under the per-user state directory the client seam answers.
func daemonHubs(own creelengine.Geometry, tempRoot string) *hubDirectory {
	records, err := openRecords()
	return newHubDirectory(own, tempRoot, records, err)
}

// openRecords opens the records of hubs under the per-user state directory the client seam answers.
func openRecords() (hubregistry.Records, error) {
	stateDir, err := seam.registryDir()
	if err != nil {
		return hubregistry.Records{}, err
	}
	return hubregistry.Open(stateDir)
}

// HubPathOf answers the path of the one hub on this machine that recorded shortname.
// An unknown or shared shortname, and records that cannot be read, fail naming the way forward.
func HubPathOf(shortname string) (string, error) {
	records, err := openRecords()
	if err != nil {
		return "", fmt.Errorf("creel: the per-user state directory cannot be read (%w); way forward: set XDG_STATE_HOME or HOME in this environment", err)
	}
	return records.Lookup(shortname)
}

// HubTrusts reports whether creel.trusted_hubs of the hub of shortname target lists the repository of the hub of sender.
// It also returns that repository name.
// No hub is trusted off Linux, where a caller's strand rests on its environment alone.
func HubTrusts(target, sender string) (trusted bool, repository string, err error) {
	targetPath, err := HubPathOf(target)
	if err != nil {
		return false, "", err
	}
	senderPath, err := HubPathOf(sender)
	if err != nil {
		return false, "", err
	}
	records, err := openRecords()
	directory := newHubDirectory(creelengine.Geometry{HubPath: targetPath, Shortname: target}, "", records, err)
	trusted, repository, err = directory.trusts(senderPath)
	return trusted && runtime.GOOS == "linux", repository, err
}

// trusts reports whether this hub's creel.trusted_hubs lists the repository of the hub at hubPath, which it returns.
func (d *hubDirectory) trusts(hubPath string) (bool, string, error) {
	repository, err := d.RepositoryName(hubPath)
	if err != nil {
		return false, "", err
	}
	listed, err := d.TrustedHubs()
	if err != nil {
		return false, repository, err
	}
	return creelengine.ListsRepository(listed, repository), repository, nil
}

// unreadableRegistry is the refusal that names why the records of hubs cannot be reached.
func (d *hubDirectory) unreadableRegistry() error {
	return fmt.Errorf("creel: the per-user state directory cannot be read (%w); way forward: set XDG_STATE_HOME or HOME in the environment the hub's daemon starts from", d.registryErr)
}

// Record writes this hub's shortname, creel socket path and repository name into the machine record.
// Inside an area it writes nothing, since the hub directory is read-only there and the host records the area hub.
// It refuses, naming the cause, when the state directory could not be read.
func (d *hubDirectory) Record() error {
	if d.registryErr != nil {
		return d.unreadableRegistry()
	}
	if d.records.Inside {
		return nil
	}
	repository, err := hubregistry.RepositoryName(d.own.HubPath)
	if err != nil {
		repository = ""
	}
	return d.records.Record(hubregistry.Entry{
		HubPath: d.own.HubPath, Shortname: d.own.Shortname, SocketPath: d.own.SocketPath, Repository: repository, RecordedAt: seam.clock.Now(),
	})
}

// Lookup answers the path of the one hub that recorded shortname.
// An unknown or shared shortname fails with an error matching `creelengine.ErrHubUnresolved`;
// a record that cannot be read does not match it.
func (d *hubDirectory) Lookup(shortname string) (string, error) {
	if d.registryErr != nil {
		return "", d.unreadableRegistry()
	}
	path, err := d.records.Lookup(shortname)
	if errors.Is(err, hubregistry.ErrUnresolved) {
		return "", creelengine.NewHubUnresolved(err.Error())
	}
	return path, err
}

// recorded answers the entry of the hub at hubPath when its record alone names the hub:
// an area hub's area-registry entry, and inside an area any hub's entry.
// Inside an area a hub no record lists is refused, since no hub's own files are read there.
func (d *hubDirectory) recorded(hubPath string) (hubregistry.Entry, bool, error) {
	if d.registryErr != nil {
		return hubregistry.Entry{}, false, nil
	}
	entry, found, err := d.records.Find(hubPath)
	switch {
	case err != nil:
		return hubregistry.Entry{}, false, err
	case found && (entry.Area || d.records.Inside):
		return entry, true, nil
	case d.records.Inside:
		return hubregistry.Entry{}, false, fmt.Errorf("creel: the hub %s is in no record of hubs, and inside an area another hub is reached only through the records the host writes; way forward: run lym creel inbox in that hub once", hubPath)
	}
	return hubregistry.Entry{}, false, nil
}

// Geometry returns the geometry of the hub at hubPath.
// An area hub's, and inside an area every hub's, comes from its record;
// any other hub's socket is derived under this directory's temp root.
func (d *hubDirectory) Geometry(hubPath string) (creelengine.Geometry, error) {
	entry, found, err := d.recorded(hubPath)
	if err != nil {
		return creelengine.Geometry{}, err
	}
	if !found {
		return hubgeom.CreelGeometry(hubPath, d.tempRoot)
	}
	if entry.SocketPath == "" {
		return creelengine.Geometry{}, fmt.Errorf("creel: the record of the hub %s names no creel socket, so its daemon runs an older binary that a process inside an area cannot reach; way forward: let that hub's daemon restart on the current binary", hubPath)
	}
	return hubgeom.CreelGeometryAt(entry.HubPath, entry.Shortname, entry.SocketPath), nil
}

// Spawn starts the daemon of the hub at hubPath through the client seam, so each start is logged and reaped.
func (d *hubDirectory) Spawn(hubPath, logPath string) (creelengine.Spawn, error) {
	return seam.spawn(hubPath, logPath)
}

// Startable reports whether this daemon may start the daemon of the hub at hubPath.
// Inside an area it starts no other hub's daemon.
// Outside one it starts no area hub's daemon, and none while the records cannot tell whether the hub is one.
func (d *hubDirectory) Startable(hubPath string) bool {
	if d.records.Inside {
		return hubPath == d.own.HubPath
	}
	if d.registryErr != nil {
		return true
	}
	entry, found, err := d.records.Find(hubPath)
	return err == nil && !(found && entry.Area)
}

// RepositoryName answers the repository name of the hub at hubPath.
// An area hub's, and inside an area every hub's, comes from its record, never from its origin remote;
// any other hub's is read from its origin remote.
func (d *hubDirectory) RepositoryName(hubPath string) (string, error) {
	entry, found, err := d.recorded(hubPath)
	if err != nil {
		return "", err
	}
	if !found {
		return hubregistry.RepositoryName(hubPath)
	}
	if entry.Repository == "" {
		return "", fmt.Errorf("creel: the record of the hub %s names no repository", hubPath)
	}
	return entry.Repository, nil
}

// TrustedHubs reads this hub's creel.yaml at each call, so a changed list applies with no daemon restart.
func (d *hubDirectory) TrustedHubs() ([]string, error) {
	cfg, err := creelconfig.LoadConfig(configengine.Dirs{Board: fabriclayout.BoltDir(d.own.HubPath)})
	if err != nil {
		return nil, err
	}
	return cfg.TrustedHubs, nil
}

// hubGeometry builds the creel geometry of the hub at hubPath for this process.
// It also returns the host lymtemp root it derived the geometry under.
// Outside an area the socket of a hub with no area is derived under the creel root of the lymtemp root.
// Inside an area, and for an area hub outside one, the shortname and socket path come from the hub's area-registry entry.
// Only the host writes that entry, and no file under the hub is read.
func hubGeometry(hubPath string) (creelengine.Geometry, string, error) {
	root, err := lymtemp.ProcessRoot()
	if err != nil {
		return creelengine.Geometry{}, "", fmt.Errorf("open the lymtemp root: %w", err)
	}
	_, inside, err := areaengine.HostProc().Self()
	if err != nil {
		return creelengine.Geometry{}, "", fmt.Errorf("creel: tell whether this process runs inside an area: %w", err)
	}
	records, err := openRecords()
	if err != nil {
		return creelengine.Geometry{}, "", err
	}
	byRegistry := inside
	if !inside {
		if byRegistry, err = records.IsAreaHub(hubPath); err != nil {
			return creelengine.Geometry{}, "", fmt.Errorf("creel: tell whether the hub %s runs in an area: %w", hubPath, err)
		}
	}
	if !byRegistry {
		geometry, err := hubgeom.CreelGeometry(hubPath, root.Path())
		return geometry, root.Path(), err
	}
	entry, found, err := records.Find(hubPath)
	if err != nil {
		return creelengine.Geometry{}, "", err
	}
	if !found || !entry.Area || entry.SocketPath == "" {
		return creelengine.Geometry{}, "", fmt.Errorf("creel: an area hub, and any hub inside an area, is reached only through its area-registry entry, and the registry lists none with a socket for the hub %s; way forward: run lym area start from a host shell", hubPath)
	}
	return hubgeom.CreelGeometryAt(hubPath, entry.Shortname, entry.SocketPath), root.Path(), nil
}
