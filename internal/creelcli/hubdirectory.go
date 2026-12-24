// hubdirectory.go implements the creelengine HubDirectory seam.
// It serves the machine record of hubs, the hub geometry, the spawn of a hub's background process and the trusted hubs.
// It also resolves the creel geometry of this process's own hub.

package creelcli

import (
	"errors"
	"fmt"
	"runtime"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelconfig"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lymtemp"
)

var _ creelengine.HubDirectory = (*hubDirectory)(nil)

// hubDirectory is the directory of one hub: the records of hubs, the hub geometry, spawns of hub processes and the trusted hubs.
type hubDirectory struct {
	// own is the geometry of the hub the daemon serves.
	own      creelengine.Geometry
	tempRoot string
	// records reads and writes the records of hubs.
	// registryErr is why they could not be opened, or nil.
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

// daemonHubs returns the directory for the hub of own.
// Its records of hubs come from the per-user state directory.
func daemonHubs(own creelengine.Geometry, tempRoot string) *hubDirectory {
	records, err := openRecords()
	return newHubDirectory(own, tempRoot, records, err)
}

// openRecords opens the records of hubs under the per-user state directory.
func openRecords() (hubregistry.Records, error) {
	stateDir, err := seam.registryDir()
	if err != nil {
		return hubregistry.Records{}, err
	}
	return hubregistry.Open(stateDir)
}

// HubPathOf answers the path of the one hub on this machine that recorded shortname.
func HubPathOf(shortname string) (string, error) {
	records, err := openRecords()
	if err != nil {
		return "", fmt.Errorf("creel: the per-user state directory cannot be read (%w); way forward: set XDG_STATE_HOME or HOME in this environment", err)
	}
	return records.Lookup(shortname)
}

// HubTrusts reports whether creel.trusted_hubs of the hub of shortname target lists the repository of the hub of sender.
// It also returns that repository name.
// Off Linux it never reports trust.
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

// unreadableRegistry returns the refusal that names why the records of hubs cannot be reached.
func (d *hubDirectory) unreadableRegistry() error {
	return fmt.Errorf("creel: the per-user state directory cannot be read (%w); way forward: set XDG_STATE_HOME or HOME in the environment the hub's daemon starts from", d.registryErr)
}

// Record writes this hub's shortname, creel socket path and repository name into the machine record.
// It refuses, naming the cause, when the state directory could not be read.
func (d *hubDirectory) Record() error {
	if d.registryErr != nil {
		return d.unreadableRegistry()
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
// Only an unknown or shared shortname matches `creelengine.ErrHubUnresolved`, which callers test with `errors.Is`.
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

// Geometry returns the geometry of the hub at hubPath, whose socket is derived under this directory's temp root.
func (d *hubDirectory) Geometry(hubPath string) (creelengine.Geometry, error) {
	return hubgeom.CreelGeometry(hubPath, d.tempRoot)
}

// Spawn starts the background process of the hub at hubPath, which logs to logPath.
func (d *hubDirectory) Spawn(hubPath, logPath string) (creelengine.Spawn, error) {
	return seam.spawn(hubPath, logPath)
}

// RepositoryName answers the repository name of the hub at hubPath, read from its origin remote.
func (d *hubDirectory) RepositoryName(hubPath string) (string, error) {
	return hubregistry.RepositoryName(hubPath)
}

// TrustedHubs returns the trusted hubs listed in this hub's creel.yaml.
// A change to the list applies to the next call, with no restart.
func (d *hubDirectory) TrustedHubs() ([]string, error) {
	cfg, err := creelconfig.LoadConfig(configengine.Dirs{Board: fabriclayout.BoltDir(d.own.HubPath)})
	if err != nil {
		return nil, err
	}
	return cfg.TrustedHubs, nil
}

// hubGeometry builds the creel geometry of the hub at hubPath for this process.
// It also returns the host lymtemp root it derived the geometry under.
// The socket lies under the creel root of the lymtemp root.
func hubGeometry(hubPath string) (creelengine.Geometry, string, error) {
	root, err := lymtemp.ProcessRoot()
	if err != nil {
		return creelengine.Geometry{}, "", fmt.Errorf("open the lymtemp root: %w", err)
	}
	geometry, err := hubgeom.CreelGeometry(hubPath, root.Path())
	return geometry, root.Path(), err
}
