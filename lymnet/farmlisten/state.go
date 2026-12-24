// state.go declares the listener's files, its state record with the token digest it holds and the record's down reason.
// It also holds the probe of whether a listener runs.

package farmlisten

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/internal/records"
	"github.com/Knatte18/lymnet/netdirs"
)

// Paths are the listener's files under a hub's never-tracked directory.
type Paths struct {
	State string
	Lock  string
	Log   string
	// Socket is the unix socket gate calls reach the listener on.
	Socket string
	// Farms is the unix socket farms connect to the listener on.
	Farms FarmSocket
}

// NewPaths returns the listener's files in the farm directory under hubScratchDir.
func NewPaths(hubScratchDir string) Paths {
	dir := filepath.Join(hubScratchDir, netdirs.FarmDirName)
	return Paths{
		State:  filepath.Join(dir, netdirs.FarmListenerStateName),
		Lock:   filepath.Join(dir, netdirs.FarmListenerLockName),
		Log:    filepath.Join(dir, netdirs.FarmListenerLogName),
		Socket: filepath.Join(dir, netdirs.FarmListenerSocketName),
		Farms:  FarmSocket(filepath.Join(dir, netdirs.FarmConnectionSocketName)),
	}
}

// State is what the listener last recorded about itself.
// Its fields of one farm are those of the listener's first peer, and Others holds them for each further peer.
type State struct {
	PID int `json:"pid"`
	// TokenSHA256 is the digest of the token the listener serves, as TokenDigest returns it.
	TokenSHA256 string `json:"token_sha256"`
	// Started is when the listener started serving, zero in a record of a listener that recorded none.
	Started time.Time `json:"started,omitzero"`
	// BindCause says why the listener could not take farms, with the way forward; empty once its farm socket is bound.
	BindCause string `json:"bind_cause,omitempty"`
	// Farms holds the connected farm, and is empty while none is connected.
	Farms []Farm `json:"farms"`
	// Queue is the connected farm's last report of its slots, nil before the first and once the farm is gone.
	Queue *farmwire.QueueReport `json:"queue,omitempty"`
	// RefusedSince is when the farm first reported its current refusal, zero while Queue names none.
	RefusedSince time.Time `json:"refused_since,omitzero"`
	// Refused is the last farm that was closed because another was connected.
	// Stopping the farm server on that machine, or ending the connected one, is the way past it.
	Refused *RefusedFarm `json:"refused,omitempty"`
	// Peer is the name of the listener's first peer, empty when it holds any farm.
	Peer string `json:"peer,omitempty"`
	// Unchosen is the last farm that was closed because it is no peer's of the listener, nil once a farm is held.
	Unchosen *RefusedFarm `json:"unchosen,omitempty"`
	// Lost is the last farm whose connection the listener lost, nil once a farm is held again.
	Lost *LostFarm `json:"lost,omitempty"`
	// SocketCause says why gate calls cannot reach the listener, with the way forward; empty when they can.
	SocketCause string `json:"socket_cause,omitempty"`
	// ActiveRuns is how many runs the listener relays.
	ActiveRuns int `json:"active_runs"`
	// Draining is set once the listener turns new leases down and ends when its active runs do.
	Draining bool `json:"draining,omitempty"`
	// DrainCause says why the listener drains.
	DrainCause string `json:"drain_cause,omitempty"`
	// Provisioned are the toolchains the listener provisions every farm with: the hub language's and each extra's.
	// A toolchain with no version is one the listener could not read in the hub's anchor worktree.
	Provisioned []farmwire.Toolchain `json:"provisioned,omitempty"`
	// Held are the toolchains the connected farm's Hello reports holding, rewritten on each Hello.
	// It names none while no farm is held.
	Held []farmwire.Toolchain `json:"held,omitempty"`
	// Calls is how many gate calls wait for, hold or run under a lease on the peer's farm.
	Calls int `json:"calls,omitempty"`
	// BinarySHA256 is the SHA-256 in hex of the lym binary the listener runs.
	// A record without one names another binary than any installed.
	BinarySHA256 string `json:"binary_sha256,omitempty"`
	// Others are the further peers of a listener that holds more than one peer's farm, in its order.
	Others []Link `json:"others,omitempty"`
}

// Link is what the listener last recorded about one further peer.
// Each field says of that peer what the field of the same name in State says of the first one.
type Link struct {
	Peer         string                `json:"peer"`
	Farms        []Farm                `json:"farms"`
	Queue        *farmwire.QueueReport `json:"queue,omitempty"`
	RefusedSince time.Time             `json:"refused_since,omitzero"`
	Refused      *RefusedFarm          `json:"refused,omitempty"`
	Lost         *LostFarm             `json:"lost,omitempty"`
	Held         []farmwire.Toolchain  `json:"held,omitempty"`
	Calls        int                   `json:"calls,omitempty"`
}

// For returns the record with the first peer's fields replaced by those of the peer named peer,
// so that each of its methods answers for that peer.
// It returns the record as it is for an empty name, for the first peer and for a listener that holds any farm.
// For a peer the record does not hold, the replaced fields are empty.
func (s State) For(peer string) State {
	if peer == "" || peer == s.Peer || s.Peer == "" {
		return s
	}
	named := Link{Peer: peer}
	if i := slices.IndexFunc(s.Others, func(link Link) bool { return link.Peer == peer }); i >= 0 {
		named = s.Others[i]
	}
	s.Peer, s.Farms, s.Queue, s.RefusedSince = named.Peer, named.Farms, named.Queue, named.RefusedSince
	s.Refused, s.Lost, s.Held, s.Calls = named.Refused, named.Lost, named.Held, named.Calls
	return s
}

// Calls returns how many gate calls use the farm of the peer named peer through the listener of paths, 0 while none runs.
func Calls(paths Paths, peer string) (int, error) {
	running, err := Held(paths)
	if err != nil || !running {
		return 0, err
	}
	state, _, err := ReadState(paths)
	return state.For(peer).Calls, err
}

// HeldFarms returns every connected farm, the first peer's ahead of the others.
func (s State) HeldFarms() []Farm {
	farms := slices.Clone(s.Farms)
	for _, link := range s.Others {
		farms = append(farms, link.Farms...)
	}
	return farms
}

// DownReason returns why the farm of the listener that wrote the record takes no run, with the way forward.
// It returns "" for a farm that is up.
// live says whether that listener is running and bound.
func (s State) DownReason(live bool) string {
	switch {
	case s.BindCause != "":
		return s.BindCause
	case !live:
		return "no farm listener is live; way forward: the next `lym gate test` call in the hub starts one while the farm is on"
	case s.SocketCause != "":
		return s.SocketCause
	case s.Draining:
		return "the farm listener is draining: " + s.DrainCause + "; way forward: once it has ended, a later `lym gate test` call starts a new listener"
	case len(s.Farms) == 0:
		return "no farm is connected; way forward: it connects through the peer services of the two machines, " +
			"and the farm machine's peer service starts its farm server, " +
			"so `lym peer list` on this machine must show an open link to the farm machine, " +
			"and `lym peer list` on the farm machine names a release that failed or was refused and a lacking setup script, " +
			"and the installed `lym farm --probe` there lists every failed start probe, " +
			"with `-own-user` on a machine that serves as its own user, " +
			"and `-ahead-of-unit` beside it where the server starts through its systemd unit"
	case s.Farms[0].ReleaseDown != "":
		return fmt.Sprintf("the farm on %s takes no run of this hub: %s", s.Farms[0].Machine, s.Farms[0].ReleaseDown)
	case s.Farms[0].BuildDown != "":
		return fmt.Sprintf("the farm on %s takes no run of this hub: %s", s.Farms[0].Machine, s.Farms[0].BuildDown)
	// A farm that takes no run, as one that updates, names its own cause, whatever protocol it speaks.
	case s.Farms[0].Down != "":
		return fmt.Sprintf("the farm on %s takes no run of this hub: %s", s.Farms[0].Machine, s.Farms[0].Down)
	case s.Farms[0].Protocol != farmwire.ProtocolVersion:
		return fmt.Sprintf("the farm on %s speaks protocol %d and this lym protocol %d, so it is given no run; way forward: so that it runs this build's `lym`, %s",
			s.Farms[0].Machine, s.Farms[0].Protocol, farmwire.ProtocolVersion, LymWaysForward)
	case s.Queue != nil && s.Queue.Refusal != "":
		return fmt.Sprintf("the farm on %s takes no run of this hub since %s: %s",
			s.Farms[0].Machine, s.RefusedSince.Format(time.RFC3339), s.Queue.Refusal)
	}
	return ""
}

// HubDownReason returns why none of the listener's peers' farms takes a run, with the way forward.
// It returns "" while the first peer's farm, or that of any further peer, is up.
// Otherwise it returns the first peer's reason.
// live says whether the listener is running and bound.
func (s State) HubDownReason(live bool) string {
	reason := s.DownReason(live)
	if reason == "" {
		return ""
	}
	for _, link := range s.Others {
		if s.For(link.Peer).DownReason(live) == "" {
			return ""
		}
	}
	return reason
}

// RedialGrace is how long after its connection was lost a farm is expected to be connected to the listener again.
// A farm that load stalled comes back once it runs, so it is worth waiting that long for it before a run goes elsewhere.
const RedialGrace = 30 * time.Second

// Redialing reports whether no farm is connected and the last one was lost less than RedialGrace before now.
func (s State) Redialing(now time.Time) bool {
	return len(s.Farms) == 0 && s.Lost != nil && now.Sub(s.Lost.At) < RedialGrace
}

// FirstDialGrace is how long after it started a listener that has held no farm yet expects one to connect.
// It covers the longest wait before a farm connection whose listener did not run is tried again,
// and the time one takes to open.
// After the grace a run is no longer worth holding for a farm, and goes ahead here.
const FirstDialGrace = farmwire.RedialBackoffCeiling + 15*time.Second

// AwaitsFirstDial reports whether the listener has held no farm since it started, less than FirstDialGrace before now.
func (s State) AwaitsFirstDial(now time.Time) bool {
	return len(s.Farms) == 0 && s.Lost == nil && !s.Started.IsZero() && now.Sub(s.Started) < FirstDialGrace
}

// RefusedFarm is a farm the listener closed without holding it, and when.
type RefusedFarm struct {
	Machine string    `json:"machine"`
	At      time.Time `json:"at"`
}

// LostFarm is a farm whose connection the listener lost, and when it lost it.
type LostFarm struct {
	Machine string    `json:"machine"`
	At      time.Time `json:"at"`
}

// Farm is one connected farm.
type Farm struct {
	Machine string `json:"machine"`
	// Peer is this machine's name for the farm machine, as the pairing the farm serves under names it.
	Peer     string `json:"peer,omitempty"`
	BuildID  string `json:"build_id"`
	Protocol int    `json:"protocol_version"`
	Slots    int    `json:"slots"`
	// Threads is the farm machine's hardware thread count, 0 when its Hello names none.
	Threads int `json:"threads,omitempty"`
	// Since is when the held connection was made.
	Since time.Time `json:"since"`
	// Provisioned is set once the farm holds the Go version and packages the hub's runs need.
	Provisioned bool `json:"provisioned"`
	// Down says why the farm takes no run of the hub, with the way forward:
	// a git or tmux below lym's floor, a toolchain it could not keep, an update it takes or one it refused.
	Down string `json:"down,omitempty"`
	// ReleaseSerials are the serials of the releases the farm's Hello names as running, pending and refused.
	ReleaseSerials []uint64 `json:"release_serials,omitempty"`
	// ReleaseDown says why this machine's release state keeps the farm from taking runs, with the way forward.
	// It is apart from Down, which every provision state of the farm rewrites.
	ReleaseDown string `json:"release_down,omitempty"`
	// BuildDown says why a farm of another build than the hub's lym takes no run, with the way forward.
	// It is apart from Down, which every provision state of the farm rewrites.
	BuildDown string `json:"build_down,omitempty"`
	// AwaitsOwnRelease says BuildDown's one lack is a release of this hub's own lym:
	// that lym is a production build this machine signs releases of and holds no release of yet.
	// The release its deploy signs next is then the one the farm takes.
	AwaitsOwnRelease bool `json:"awaits_own_release,omitempty"`
	// DownSince is when Down or BuildDown was set while both were empty, and zero while both are empty.
	DownSince time.Time `json:"down_since,omitzero"`
	// Updating says Down is for an update under way, which ends with the farm's next connection.
	Updating bool `json:"updating,omitempty"`
}

// stampDownSince sets DownSince to now when the first down cause appears, and clears it once none is left.
func (f *Farm) stampDownSince() {
	switch {
	case f.Down == "" && f.BuildDown == "":
		f.DownSince = time.Time{}
	case f.DownSince.IsZero():
		f.DownSince = time.Now().UTC()
	}
}

// TokenDigest returns the SHA-256 of a farm token in hex.
// It tells whether a listener serves a given token without recording the token.
func TokenDigest(token []byte) string {
	digest := sha256.Sum256(token)
	return hex.EncodeToString(digest[:])
}

// Held reports whether a running listener holds the lock of paths.
// A state record outlives its listener and names a pid the system may reuse, so only the lock tells.
func Held(paths Paths) (bool, error) {
	if _, err := os.Stat(paths.Lock); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	} else if err != nil {
		return false, fmt.Errorf("farmlisten: stat the listener lock: %w", err)
	}
	probe, free, err := filelock.TryAcquireShared(paths.Lock)
	if err != nil {
		return false, fmt.Errorf("farmlisten: probe the listener lock: %w", err)
	}
	if !free {
		return true, nil
	}
	return false, probe.Release()
}

// ReadState returns the listener's state record.
// It reports false with no error when none exists.
func ReadState(paths Paths) (State, bool, error) {
	return records.ReadJSON[State](paths.State, stateLockPath(paths))
}

// writeState replaces the state record with record, readable by its owner alone.
func writeState(paths Paths, record State) error {
	return records.WriteJSON(paths.State, stateLockPath(paths), record)
}

// stateLockPath returns the lock that guards the state record, which is never tracked and so sits beside it.
func stateLockPath(paths Paths) string {
	return paths.State + ".lock"
}
