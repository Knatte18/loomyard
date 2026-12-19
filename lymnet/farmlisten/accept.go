// accept.go holds the accept loop, the handling of each farm connection and the farm held for each peer.

package farmlisten

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"slices"
	"sync"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
)

// hub holds the farms connected to one listener, at most one per peer, and the gate calls that use them.
type hub struct {
	opts Options

	// mu guards record, what each link holds, the runs of the held farms and clients.
	mu sync.Mutex
	// record holds the listener's own fields of the state record; each link holds its peer's.
	record State
	// links are the listener's peers in the order of Options.Peers, or one with no name when that is empty.
	// The slice never changes.
	links []*peerLink

	// clients are the gate calls that lease or run.
	clients map[*socketClient]clientPhase
	// draining ends once the listener drains, with the refusal of a lease as its cause.
	draining      context.Context
	beginDraining context.CancelCauseFunc
	// idle is closed once a draining listener has no gate call left to wait for.
	idle chan struct{}
	// offering is set while an offered release is decided on, fetched or installed; mu guards it.
	offering bool
	// waitingOffers are the offers made meanwhile, at most one per farm, in arrival order; mu guards it.
	waitingOffers []releaseOffer
	// fetch is the release fetch under way, nil while none is; mu guards it.
	fetch *releaseFetch
	// installing is closed once the release install under way ends, and is nil while none is; mu guards it.
	installing chan struct{}
	// offers are the release offers being taken.
	offers sync.WaitGroup
	// deploys are the deploy links of the peers Options.Deploys reaches, by peer; the map never changes.
	deploys map[string]*deployLink
	// deploying are the deploys, checks and keeps of a release under way.
	deploying sync.WaitGroup
	// deployCtx ends with the listener, and ends a deploy's install and check.
	deployCtx context.Context
}

// newHub returns a hub with no farm and no gate call.
// Its state record starts with the listener's own fields of record, and each forward of opts starts its peer's.
func newHub(opts Options, record State) *hub {
	peers := opts.Peers
	if len(peers) == 0 {
		peers = []string{""}
	}
	links := make([]*peerLink, len(peers))
	for i, peer := range peers {
		links[i] = &peerLink{record: Link{Peer: peer, Farms: []Farm{}}}
	}
	draining, beginDraining := context.WithCancelCause(context.Background())
	farms := &hub{
		opts: opts, record: record, links: links,
		clients:  map[*socketClient]clientPhase{},
		draining: draining, beginDraining: beginDraining,
		idle:      make(chan struct{}),
		deploys:   map[string]*deployLink{},
		deployCtx: context.Background(),
	}
	for _, deploy := range opts.Deploys {
		farms.deploys[deploy.Peer] = &deployLink{deploy: deploy}
	}
	for _, forward := range opts.Forwards {
		farms.linkOf(forward.Peer).record.Forward = &ForwardState{Destination: forward.Destination}
	}
	return farms
}

// peerLink is what a listener holds of one peer.
type peerLink struct {
	// held is the peer's connected farm, nil while none is.
	held *heldFarm
	// record is the peer's part of the state record, which names the peer.
	record Link
	// gaveUp is why the listener gave the peer's SSH forward up, empty while it has not; the hub's mu guards it.
	gaveUp string
}

// linkOf returns the link of the peer a farm or a lease names, or nil for a peer the listener holds no farm of.
// An empty name, and any name under an empty Options.Peers, is the first link.
func (h *hub) linkOf(peer string) *peerLink {
	if peer == "" || len(h.opts.Peers) == 0 {
		return h.links[0]
	}
	for _, link := range h.links {
		if link.record.Peer == peer {
			return link
		}
	}
	return nil
}

// heldFarm is one farm, the connection held to it and the runs on it.
type heldFarm struct {
	farm Farm
	// link is the link that holds the farm; a farm with none records nothing.
	link *peerLink
	conn *farmwire.Conn
	mux  *farmwire.Mux
	// handle is what the listener's channels hold of this farm's link.
	handle *HeldLink
	// relays are the runs on the farm by run id; the hub's mu guards it and lastRunID.
	relays    map[uint32]*runRelay
	lastRunID uint32
	// refused holds the machines of the farms refused while this one is held; the hub's mu guards it.
	refused map[string]bool
	// lost is closed once the farm is dropped.
	lost chan struct{}
	// releaseRunning is the serial of the release the farm's Hello names as running, 0 for none.
	releaseRunning uint64
	// takesReleases reports that the farm's Hello sets Releases; the hub's mu guards it.
	takesReleases bool
	// releasePin is the key the farm's Hello names as pinned, empty for none; the hub's mu guards it.
	releasePin string
	// pinDown says why a farm that pins another key takes no run, empty for any other; the hub's mu guards it.
	pinDown string
}

// accept serves every connection listener accepts until ctx ends, and returns once they have all ended.
// It blocks on accept with no timed wake and spawns nothing.
func accept(ctx context.Context, listener net.Listener, farms *hub) error {
	var serving sync.WaitGroup
	defer serving.Wait()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { listener.Close() })
	defer stop()
	for {
		conn, err := listener.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return fmt.Errorf("farmlisten: accept a connection: %w", err)
		}
		serving.Go(func() { farms.serve(ctx, conn) })
	}
}

// serve answers a bootstrap request on raw.
// Any other peer it proves on raw, reads its Hello, sends it the candidates and holds it until the connection ends.
// A farm of a peer whose farm is already held is closed instead, as is one of no peer the listener holds.
func (h *hub) serve(ctx context.Context, raw net.Conn) {
	remote := raw.RemoteAddr().String()
	closeOnEnd := context.AfterFunc(ctx, func() { raw.Close() })
	defer closeOnEnd()
	routed, bootstrap, err := h.route(raw)
	if err != nil {
		netlog.Debug("farmlisten: a connection sent no opening", "remote", remote, "err", err)
		raw.Close()
		return
	}
	if bootstrap {
		h.serveBootstrap(routed)
		return
	}
	conn, err := farmwire.Handshake(ctx, routed, farmwire.RoleCaller, h.opts.Token, rand.Reader, h.opts.Timing)
	if errors.Is(err, farmwire.ErrProof) {
		line := fmt.Sprintf("farmlisten: %s failed the proof of the farm token and was closed", remote)
		netlog.Warn(line)
		fmt.Fprintln(os.Stderr, line)
		return
	}
	if err != nil {
		netlog.Debug("farmlisten: a handshake failed", "remote", remote, "err", err)
		return
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()

	farm, hello, err := h.greet(conn)
	if err != nil {
		netlog.Warn("farmlisten: a farm was closed before it was held", "remote", remote, "err", err)
		return
	}
	if !h.admits(farm) {
		h.turnAway(farm)
		return
	}
	held, ok := h.hold(farm, hello.Toolchains, conn)
	if !ok {
		return
	}
	held.releaseRunning = hello.ReleaseRunning
	if deploy := h.deployOf(held); deploy != nil {
		h.sawRunning(deploy, hello.ReleaseRunning)
	}
	held.handle = NewHeldLink(farm.Machine, conn, func(ready bool, down string) { h.recordProvision(held, ready, down) })
	h.mu.Lock()
	held.takesReleases, held.releasePin = hello.Releases, hello.ReleasePin
	h.mu.Unlock()
	netlog.Info("farmlisten: a farm connected", "machine", farm.Machine, "remote", remote)
	// The frames are read while the channels open, since what one sends may take a while.
	var opening sync.WaitGroup
	opening.Go(func() { h.openChannels(held, hello) })
	err = held.mux.Serve(func(frame farmwire.Frame) { h.control(held, frame) })
	h.drop(held)
	opening.Wait()
	netlog.Info("farmlisten: a farm's connection ended", "machine", farm.Machine, "err", err)
}

// control takes a frame of held that belongs to no run's receiver:
// a queue report and a provision state go to the state record and a lease answer to the lease that waits for it.
// A release offer is taken aside from the caller, unless a fetch of the farm's running release takes it as its manifest.
// A release chunk is spooled before control returns.
// Any other frame goes to the channel that claims its type, and is dropped when none does.
func (h *hub) control(held *heldFarm, frame farmwire.Frame) {
	switch frame.Type {
	case farmwire.FrameProvisionState:
		var state farmwire.ProvisionState
		if err := json.Unmarshal(frame.Body, &state); err != nil {
			netlog.Warn("farmlisten: a provision state does not decode", "machine", held.farm.Machine, "err", err)
			return
		}
		held.handle.Report(state.Ready, state.Down)
	case farmwire.FrameQueueReport:
		var report farmwire.QueueReport
		if err := json.Unmarshal(frame.Body, &report); err != nil {
			netlog.Warn("farmlisten: a queue report does not decode", "machine", held.farm.Machine, "err", err)
			return
		}
		if held.link == nil {
			return
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		record := &held.link.record
		switch {
		case report.Refusal == "":
			record.RefusedSince = time.Time{}
		case record.Queue == nil || record.Queue.Refusal != report.Refusal:
			record.RefusedSince = time.Now().UTC()
		}
		record.Queue = &report
		h.writeRecord()
	case farmwire.FrameLeaseAnswer:
		var answer farmwire.LeaseAnswer
		if err := json.Unmarshal(frame.Body, &answer); err != nil {
			netlog.Warn("farmlisten: a lease answer does not decode", "machine", held.farm.Machine, "err", err)
			return
		}
		h.mu.Lock()
		defer h.mu.Unlock()
		if relay := held.relays[answer.RunID]; relay != nil {
			// A second answer to one request finds the first still there and is dropped.
			select {
			case relay.answer <- answer:
			default:
			}
		}
	case farmwire.FrameReleaseOffer:
		if h.signKeep(held, frame.Body) {
			return
		}
		if h.opts.Release != nil {
			h.offers.Go(func() { h.offer(held, frame.Body) })
		}
	case farmwire.FrameReleaseChunk:
		h.receiveChunk(held, frame.Body)
	default:
		for _, channel := range h.opts.Channels {
			if slices.Contains(channel.Frames, frame.Type) {
				channel.Receive(held.handle, frame)
				return
			}
		}
	}
}

// recordProvision records whether held's farm is ready for runs, or down for why.
func (h *hub) recordProvision(held *heldFarm, ready bool, down string) {
	if down != "" {
		netlog.Warn("farmlisten: the farm takes no run of this hub", "machine", held.farm.Machine, "cause", down)
	} else {
		netlog.Info("farmlisten: the farm is provisioned", "machine", held.farm.Machine)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	held.farm.Provisioned, held.farm.Down, held.farm.Updating = ready, down, false
	h.recordHeld(held)
}

// greet reads the farm's Hello from conn and answers with the candidates.
// It returns the farm and its Hello.
func (h *hub) greet(conn *farmwire.Conn) (Farm, farmwire.Hello, error) {
	frame, err := conn.Receive()
	if err != nil {
		return Farm{}, farmwire.Hello{}, err
	}
	if frame.Type != farmwire.FrameHello {
		return Farm{}, farmwire.Hello{}, fmt.Errorf("farmlisten: the first frame has type %d, not Hello", frame.Type)
	}
	var hello farmwire.Hello
	if err := json.Unmarshal(frame.Body, &hello); err != nil {
		return Farm{}, farmwire.Hello{}, fmt.Errorf("farmlisten: decode the Hello: %w", err)
	}
	// A link whose forward port is not known yet is told the listener's own addresses, as a farm that dials direct is.
	addresses := h.forwardCandidates(hello.PeerName)
	if addresses == nil {
		addresses = h.opts.Candidates()
	}
	body, err := json.Marshal(farmwire.Candidates{Addresses: addresses})
	if err != nil {
		panic(err)
	}
	if err := conn.Send(farmwire.Frame{Type: farmwire.FrameCandidates, Body: body}); err != nil {
		return Farm{}, farmwire.Hello{}, err
	}
	farm := Farm{
		Machine: hello.Machine, Peer: hello.PeerName, BuildID: hello.BuildID, Protocol: hello.Protocol, Slots: hello.Slots, Threads: hello.Threads,
		Since: time.Now().UTC(), ReleaseSerials: helloReleaseSerials(hello),
	}
	if h.opts.Release != nil {
		farm.ReleaseDown = standingReleaseCause(*h.opts.Release, hello.ReleaseRunning)
	}
	return farm, hello, nil
}

// hold makes farm on conn the held farm of its peer, whose link admits it.
// toolchains, which the farm's Hello reports holding, become that peer's held toolchains in the record.
// While the peer's farm is held it records farm as refused and reports false, and the caller closes conn.
func (h *hub) hold(farm Farm, toolchains []farmwire.Toolchain, conn *farmwire.Conn) (*heldFarm, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	link := h.linkOf(farm.Peer)
	if held := link.held; held != nil {
		// A refused farm redials about once a second, so only a machine's first refusal is news.
		log := netlog.Warn
		if held.refused[farm.Machine] {
			log = netlog.Debug
		}
		held.refused[farm.Machine] = true
		log("farmlisten: a farm is refused while another is held",
			"refused", farm.Machine, "held", held.farm.Machine)
		link.record.Refused = &RefusedFarm{Machine: farm.Machine, At: time.Now().UTC()}
		h.writeRecord()
		return nil, false
	}
	link.held = &heldFarm{
		farm: farm, link: link, conn: conn, mux: farmwire.NewMux(conn),
		relays: map[uint32]*runRelay{}, refused: map[string]bool{}, lost: make(chan struct{}),
	}
	link.record.Farms, link.record.Lost, link.record.Held = []Farm{farm}, nil, toolchains
	h.record.Unchosen = nil
	h.writeRecord()
	return link.held, true
}

// admits reports whether the listener may hold farm: any farm while it names no peer, else one of a named peer.
// A farm that names no peer, as one of an earlier build does, is held too, so it can be sent the build that names one.
// Gate calls give such a farm no run.
func (h *hub) admits(farm Farm) bool {
	return h.linkOf(farm.Peer) != nil
}

// turnAway records farm as closed for being the farm of no peer the listener holds.
func (h *hub) turnAway(farm Farm) {
	netlog.Info("farmlisten: a farm of another peer than the listener's is closed", "machine", farm.Machine, "peer", farm.Peer, "peers", h.opts.Peers)
	h.mu.Lock()
	defer h.mu.Unlock()
	h.record.Unchosen = &RefusedFarm{Machine: farm.Machine, At: time.Now().UTC()}
	h.writeRecord()
}

// drop forgets the held farm and its queue, records it as lost, and ends every run on it with no result.
// The record is written before the runs end, so a gate call that a lost run refuses reads the farm as lost.
func (h *hub) drop(held *heldFarm) {
	h.mu.Lock()
	if link := held.link; link != nil {
		link.held = nil
		link.record.Farms, link.record.Queue, link.record.Held = []Farm{}, nil, nil
		link.record.RefusedSince = time.Time{}
		link.record.Lost = &LostFarm{Machine: held.farm.Machine, At: time.Now().UTC()}
		h.writeRecord()
		// A lost farm runs nothing a deploy's check may count.
		if deploy := h.deploys[link.record.Peer]; deploy != nil {
			deploy.running = 0
		}
	}
	relays := held.relays
	held.relays = nil
	close(held.lost)
	h.mu.Unlock()
	for _, relay := range relays {
		relay.close()
	}
}

// writeRecord writes the state record; the caller holds mu.
func (h *hub) writeRecord() {
	if err := writeState(h.opts.Paths, h.stateRecord()); err != nil {
		netlog.Warn("farmlisten: the state record is not updated", "path", h.opts.Paths.State, "err", err)
	}
}

// stateRecord returns the record as it is written.
// It holds the listener's own fields, the first peer's link and each further peer's link.
// The caller holds mu, or no other goroutine uses h yet.
func (h *hub) stateRecord() State {
	record := h.record
	first := h.links[0].record
	record.Peer, record.Farms, record.Queue, record.RefusedSince = first.Peer, first.Farms, first.Queue, first.RefusedSince
	record.Refused, record.Lost, record.Held, record.Forward = first.Refused, first.Lost, first.Held, first.Forward
	for _, link := range h.links[1:] {
		record.Others = append(record.Others, link.record)
	}
	return record
}
