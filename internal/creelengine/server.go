// server.go runs the per-hub daemon: it takes the hub's lock, binds the socket, and serves one request per connection.
// It delivers what the pool holds until its binary is replaced.

package creelengine

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"runtime"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	// pollInterval is how often the daemon asks whether its binary was replaced and whether the UTC day changed.
	pollInterval = time.Second
	// requestReadTimeout bounds how long a connection may take to send its request line.
	requestReadTimeout = 30 * time.Second
	// ackReadTimeout bounds how long a reading client may take to acknowledge the messages it was handed.
	ackReadTimeout = 30 * time.Second
	// PlacementLockWait is how long a daemon waits for the hub's lock when no daemon answers on its socket.
	// A daemon of an older binary binds another socket path and holds the lock until its binary-replaced poll.
	PlacementLockWait = 2 * pollInterval
)

// Options configures Run with the hub's geometry, its delivery and its clock, and with optional hooks the daemon calls.
type Options struct {
	Geometry Geometry
	Delivery Delivery
	Clock    Clock
	// ParentPID reports the parent of a process, which the peer's ancestry walk follows.
	// When nil, the walk finds no parents.
	ParentPID func(pid int) (parent int, ok bool)
	// GOOS is the platform the daemon runs on; only "linux" resolves identity from process ancestry.
	GOOS string
	// OtherArea reports whether a process is inside the area of a hub other than this daemon's.
	// An error means the process cannot be read, a process that is gone included.
	// Such a peer, and one OtherArea reports inside another hub's area, is served deliver and confirm alone.
	// When nil, no peer is inside another hub's area.
	OtherArea func(pid int) (bool, error)
	// LockWait is how long Run waits for a held hub lock while no daemon answers on the socket; zero waits not at all.
	LockWait time.Duration
	// PollClock times the daemon's poll in place of Clock; nil means Clock times it.
	// A test sets it to step the poll apart from the delivery's waits.
	PollClock Clock
	// Replaced reports whether the daemon's binary was replaced; nil never reports it.
	Replaced func() bool
	// Hubs reaches the other hubs of the machine and records this one; nil means a daemon that serves no other hub.
	Hubs HubDirectory
	// Bridge tells the daemon this machine's names and whether an orch may post to another machine;
	// nil means a daemon started without the Slack bridge, which refuses such a post.
	Bridge MachineBridge
	// RecordEvent receives one hub event draft for each post stored to the hub's Slack relay program; nil records none.
	RecordEvent func(hubevents.Draft)
	// Tenting tells the daemon the hub's tenting switch, each launch's tenting and the tented senders' Slack budget.
	// When nil, every launch is untented and no Slack budget is spent.
	Tenting Tenting
	// Broker serves the strand broker's verbs; nil means a daemon that carries no broker, which refuses them.
	Broker Broker
	// ParentReceiver resolves the receiver and fallback of a post to its sender's parent.
	// A nil one refuses such a post, since the daemon's wiring always fills it.
	ParentReceiver func(sender Sender) (receiver, fallback string, err error)
	// FallbackAfter is how long a program may leave mail that carries a fallback untended.
	// The sweep then moves the mail to that strand.
	// Zero moves none.
	FallbackAfter time.Duration
	// Ready, when set, is called once the daemon listens on its socket.
	Ready func()
	// beforeOutcomeWait is a test seam, nil in production.
	// It is called with each waiting verb's waiter and the channel its close watch closes.
	// The call happens after the interim response and before the wait's select.
	beforeOutcomeWait func(waiter *Waiter, clientClosed <-chan struct{})
}

// Run serves the hub until ctx ends or its binary is replaced, then returns nil.
// It returns ErrDaemonRunning when another daemon holds the hub's lock.
// While no daemon answers on the socket, it first waits up to opts.LockWait for the lock.
// On a replaced binary it starts no new send.
// It waits for the sends in flight and journals their outcomes, closes its listener and releases the lock.
func Run(ctx context.Context, opts Options) error {
	if opts.ParentPID == nil {
		opts.ParentPID = func(int) (int, bool) { return 0, false }
	}
	if opts.GOOS == "" {
		opts.GOOS = runtime.GOOS
	}
	if opts.PollClock == nil {
		opts.PollClock = opts.Clock
	}
	geom := opts.Geometry
	if err := os.MkdirAll(geom.StateDir, 0o755); err != nil {
		return fmt.Errorf("creel: create %s: %w", geom.StateDir, err)
	}
	held, err := takeDaemonLock(geom, opts.LockWait)
	if err != nil {
		return err
	}
	defer func() { _ = held.Release() }()

	srv := &daemon{opts: opts, done: make(chan struct{})}
	srv.recordHub()
	if err := removeUnansweredSocket(geom.SocketPath); err != nil {
		return err
	}
	store, err := OpenStore(geom, opts.Delivery, opts.Clock)
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()
	store.SetHubs(opts.Hubs, opts.GOOS)
	store.SetMachineBridge(opts.Bridge)
	store.SetEventRecorder(opts.RecordEvent)
	store.SetTenting(opts.Tenting)
	store.SetFallbackAfter(opts.FallbackAfter)
	srv.store = store
	if err := store.ReconcileFlags(); err != nil {
		logger.Warn("creel daemon: could not reconcile the strands' mail flags", "error", err)
	}
	listener, err := net.ListenUnix("unix", &net.UnixAddr{Name: geom.SocketPath, Net: "unix"})
	if err != nil {
		return fmt.Errorf("creel: listen on %s: %w", geom.SocketPath, err)
	}

	runCtx, stop := context.WithCancel(ctx)
	defer stop()
	scheduler := NewScheduler(store, opts.Delivery, opts.Clock)
	scheduler.Start()
	srv.wg.Add(2)
	go srv.accept(listener)
	go srv.poll(runCtx, stop, journalDay(opts.Clock.Now()), opts.PollClock.After(pollInterval))
	if opts.Ready != nil {
		opts.Ready()
	}

	<-runCtx.Done()
	scheduler.Stop()
	_ = listener.Close()
	close(srv.done)
	srv.wg.Wait()
	return nil
}

// takeDaemonLock takes the hub's single-instance lock, and returns ErrDaemonRunning when another daemon keeps it.
// A held lock with a daemon answering on the socket is that daemon's.
// A held lock with none answering may be a daemon of an older binary, bound at another socket path,
// so the lock is waited for up to wait before the start counts as lost.
func takeDaemonLock(geom Geometry, wait time.Duration) (*lock.FileLock, error) {
	held, acquired, err := lock.TryAcquireWriteLock(geom.LockPath)
	if err != nil {
		return nil, fmt.Errorf("creel: take the daemon lock: %w", err)
	}
	if acquired {
		return held, nil
	}
	if wait <= 0 || socketAnswers(geom.SocketPath) {
		return nil, ErrDaemonRunning
	}
	held, acquired, err = lock.AcquireWriteLockWithin(geom.LockPath, wait)
	if err != nil {
		return nil, fmt.Errorf("creel: take the daemon lock: %w", err)
	}
	if !acquired {
		return nil, ErrDaemonRunning
	}
	return held, nil
}

// socketAnswers reports whether a listener accepts a connection on the socket at path; it closes the connection at once.
func socketAnswers(path string) bool {
	conn, err := DialSocket(path)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// removeUnansweredSocket removes a socket file no listener answers.
// It dials the path, and only on a refusal re-stats and removes the same file,
// so a daemon that just bound is never unlinked.
func removeUnansweredSocket(path string) error {
	first, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("creel: stat socket %s: %w", path, err)
	}
	if first.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("creel: %s exists and is not a socket", path)
	}
	if socketAnswers(path) {
		return fmt.Errorf("creel: a daemon already answers on %s", path)
	}
	second, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("creel: restat socket %s: %w", path, err)
	}
	if !os.SameFile(first, second) {
		return nil
	}
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("creel: remove the stale socket %s: %w", path, err)
	}
	return nil
}

// daemon is one running Run.
type daemon struct {
	opts  Options
	store *Store
	// done is closed when the daemon shuts down, which ends every waiting connection.
	done chan struct{}
	wg   sync.WaitGroup
	// hubRecord is what the daemon remembers of recording its hub.
	// The daemon records its hub at startup and again on each request that resolves a sender.
	hubRecord hubRecordState
}

// poll asks every pollInterval whether the binary was replaced, which ends the daemon.
// It also asks whether the UTC day changed, which runs retention.
func (d *daemon) poll(ctx context.Context, stop context.CancelFunc, lastDay string, timer <-chan time.Time) {
	defer d.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer:
		}
		if d.opts.Replaced != nil && d.opts.Replaced() {
			logger.Info("creel daemon: the binary was replaced, shutting down")
			stop()
			return
		}
		if day := journalDay(d.opts.Clock.Now()); day != lastDay {
			lastDay = day
			if err := d.store.RollDay(); err != nil {
				logger.Warn("creel daemon: could not roll the journal to the new day", "error", err)
			}
		}
		timer = d.opts.PollClock.After(pollInterval)
	}
}

func (d *daemon) accept(listener *net.UnixListener) {
	defer d.wg.Done()
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			return
		}
		d.wg.Add(1)
		go func() {
			defer d.wg.Done()
			defer conn.Close()
			d.serve(conn)
		}()
	}
}

// serve answers the one request on conn.
func (d *daemon) serve(conn *net.UnixConn) {
	reader := bufio.NewReader(conn)
	_ = conn.SetReadDeadline(time.Now().Add(requestReadTimeout))
	line, err := readLine(reader, maxRequestBytes)
	_ = conn.SetReadDeadline(time.Time{})
	if err != nil {
		d.fail(conn, fmt.Errorf("creel: could not read the request line: %w", err))
		return
	}
	var req Request
	if err := json.Unmarshal(line, &req); err != nil {
		d.fail(conn, fmt.Errorf("creel: the request line is not valid JSON: %w", err))
		return
	}
	if req.Verb == VerbDeliver || req.Verb == VerbConfirm {
		if err := d.serveHubCall(conn, req); err != nil {
			d.fail(conn, err)
		}
		return
	}
	// A broker verb is routed ahead of resolve:
	// the broker places the caller itself, and the peer's pidfd must stay open for it.
	if IsBrokerVerb(req.Verb) {
		if err := d.serveBroker(conn, req); err != nil {
			d.fail(conn, err)
		}
		return
	}
	sender, err := d.resolve(conn, req)
	if err != nil {
		d.fail(conn, err)
		return
	}
	d.recordHub()
	if err := d.dispatch(conn, reader, sender, req); err != nil {
		d.fail(conn, err)
	}
}

// placementChecked reports whether sender's pane is checked against the strand identity records.
// A tented sender is checked.
// So is a program or EXTERNAL sender judged untented when reed's state finds it in no strand pane.
// That holds while the hub's tenting switch is on or cannot be read.
// A tented session can strip its own strand from reed's state and sign as a program.
// No pane is then found for it, so only the records tell where it runs.
// A sender in a strand's pane is judged by that strand's launch record, so an untented strand without a record posts on.
// A daemon with no tenting seam checks nobody.
func (d *daemon) placementChecked(peer peerProcess, sender Sender, strands []Strand, strandsErr error) bool {
	if d.opts.Tenting == nil {
		return false
	}
	if sender.Tented {
		return true
	}
	if sender.Kind == KindStrand {
		return false
	}
	if pane, _ := paneOfPeer(peer.pid, strands, strandsErr, d.opts.ParentPID); pane != nil {
		return false
	}
	on, err := d.opts.Tenting.HubTenting()
	return on || err != nil
}

// resolve decides who sent the request from the connecting peer and its claim, and whether it runs inside a tent.
// It refuses a peer inside another hub's area and one whose process cannot be read.
// It refuses a placementChecked peer whose pane reed's state places otherwise than the strand identity records.
// It refuses such a peer whose records cannot be read too.
// The placement refusal covers every verb that resolve serves, reads included.
// It also refuses one whose process exited before the daemon read it, reaped or not.
// The exit is polled after every read of the peer's process, so a pid reused since never stands for the peer.
func (d *daemon) resolve(conn *net.UnixConn, req Request) (Sender, error) {
	peer, err := readPeer(conn)
	if err != nil {
		return Sender{}, err
	}
	defer peer.close()
	if err := d.refuseOtherArea(peer.pid, req.Verb); err != nil {
		return Sender{}, err
	}
	strands, strandsErr := d.opts.Delivery.Strands()
	sender, err := resolveSender(peer.pid, req.Claim, d.opts.Geometry.Shortname, strands, strandsErr, d.opts.ParentPID, d.opts.GOOS)
	if err != nil {
		return Sender{}, err
	}
	sender.Tented = d.senderTented(peer, sender, strands, strandsErr)
	if d.placementChecked(peer, sender, strands, strandsErr) {
		placed, err := d.opts.Tenting.PlacedPanes()
		if err != nil {
			return Sender{}, fmt.Errorf("creel: the strand identity records that place the calling process cannot be read (%w); nothing was done", err)
		}
		if err := checkTentedPlacement(peer.pid, strands, placed, d.opts.ParentPID); err != nil {
			return Sender{}, err
		}
	}
	gone, err := peer.gone()
	if err != nil {
		return Sender{}, fmt.Errorf("creel: the calling process %d cannot be told alive (%w), so only %s and %s are served to it; nothing was done", peer.pid, err, VerbDeliver, VerbConfirm)
	}
	if gone {
		return Sender{}, fmt.Errorf("creel: the calling process %d exited before its %s was read, so only %s and %s are served to it; nothing was done", peer.pid, req.Verb, VerbDeliver, VerbConfirm)
	}
	return sender, nil
}

// refuseOtherArea refuses verb from the peer pid when it is inside another hub's area or cannot be read.
// A pid of 0, where the platform cannot tell the peer, is never refused.
func (d *daemon) refuseOtherArea(pid int, verb string) error {
	if d.opts.OtherArea == nil || pid <= 0 {
		return nil
	}
	other, err := d.opts.OtherArea(pid)
	if err != nil {
		return fmt.Errorf("creel: the calling process %d cannot be read (%w), so only %s and %s are served to it; nothing was done", pid, err, VerbDeliver, VerbConfirm)
	}
	if other {
		return fmt.Errorf("creel: the calling process %d runs inside the area of another hub, so only %s and %s are served to it, and %s is refused; way forward: post to %s through the creel daemon of the caller's own hub", pid, VerbDeliver, VerbConfirm, verb, d.opts.Geometry.Shortname+":orch")
	}
	return nil
}

// write sends one response line carrying the hub path.
func (d *daemon) write(conn net.Conn, resp Response) error {
	resp.HubPath = d.opts.Geometry.HubPath
	line, err := encodeLine(resp)
	if err != nil {
		return err
	}
	_, err = conn.Write(line)
	return err
}

// fail answers a refusal, with the code of the refusals a Go caller tells apart.
func (d *daemon) fail(conn net.Conn, err error) {
	resp := Response{OK: false, Error: err.Error()}
	if errors.Is(err, ErrStrandClaimOutsidePane) {
		resp.Code = CodeStrandClaimOutsidePane
	} else if errors.Is(err, ErrProgramClaimInStrandPane) {
		resp.Code = CodeProgramClaimInStrandPane
	} else if errors.Is(err, ErrTentedSlackBudgetRepeat) {
		resp.Code = CodeTentedSlackBudgetRepeat
	} else if errors.Is(err, ErrTentedSlackBudget) {
		resp.Code = CodeTentedSlackBudget
	}
	_ = d.write(conn, resp)
}

// closeWatcher notices the client closing a connection while the daemon waits for an outcome.
type closeWatcher struct {
	conn   net.Conn
	reader *bufio.Reader
	closed chan struct{}
	exited chan struct{}
}

func watchClose(conn net.Conn, reader *bufio.Reader) *closeWatcher {
	watcher := &closeWatcher{conn: conn, reader: reader, closed: make(chan struct{}), exited: make(chan struct{})}
	go func() {
		defer close(watcher.exited)
		if _, err := reader.ReadByte(); err != nil && !errors.Is(err, os.ErrDeadlineExceeded) {
			close(watcher.closed)
		}
	}()
	return watcher
}

// stop ends the watch and leaves the connection readable again.
func (w *closeWatcher) stop() {
	_ = w.conn.SetReadDeadline(time.Now())
	<-w.exited
	_ = w.conn.SetReadDeadline(time.Time{})
}

// dispatch runs the verb of the request as sender and writes its response.
func (d *daemon) dispatch(conn *net.UnixConn, reader *bufio.Reader, sender Sender, req Request) error {
	store := d.store
	ok := Response{OK: true, Sender: sender.Name}
	switch req.Verb {
	case VerbPost:
		receiver, fallback := req.Receiver, req.Fallback
		if req.ToParent {
			if d.opts.ParentReceiver == nil {
				return errors.New("creel: the daemon has no parent wiring, so it cannot resolve a post to the sender's parent")
			}
			var err error
			if receiver, fallback, err = d.opts.ParentReceiver(sender); err != nil {
				return err
			}
			ok.Receiver = receiver
		}
		posted, err := store.PostWith(sender, receiver, req.Text, PostOptions{
			Wait: req.Wait, Interrupt: req.Interrupt, ExpectReply: req.ExpectReply,
			Tags: PostTags{Topic: req.Topic, Run: req.Run, Fallback: fallback, TurnReply: req.TurnReply},
		})
		if err != nil {
			return err
		}
		if req.Wait {
			stamp := postStamp{interrupted: posted.Interrupted, receiverLive: posted.ReceiverLive, delivered: posted.Delivered, warning: posted.Warning, receiver: ok.Receiver}
			return d.awaitOutcome(conn, reader, posted.Waiter, posted.ID, sender, stamp)
		}
		ok.ID, ok.Interrupted = posted.ID, posted.Interrupted
		ok.ReceiverLive, ok.Delivered, ok.Warning = posted.ReceiverLive, posted.Delivered, posted.Warning
	case VerbWaitReply:
		waiter, err := store.WaitReply(sender, req.ID)
		if err != nil {
			return err
		}
		return d.awaitOutcome(conn, reader, waiter, req.ID, sender, postStamp{})
	case VerbReply:
		replied, err := store.ReplyWith(sender, req.ID, req.Text)
		if err != nil {
			return err
		}
		ok.ID, ok.ReceiverLive, ok.Delivered, ok.Warning = replied.ID, replied.ReceiverLive, replied.Delivered, replied.Warning
	case VerbRead:
		return d.read(conn, reader, sender, req)
	case VerbClaim:
		reading, err := store.ClaimAtBoundary(sender, Boundary{Stop: req.Stop, StopHookActive: req.StopHookActive})
		if err != nil {
			return err
		}
		return d.handOut(conn, reader, sender, reading)
	case VerbHookWait:
		waiter, err := store.HookWait(sender, req.TakesMail)
		if err != nil {
			return err
		}
		return d.awaitOutcome(conn, reader, waiter, 0, sender, postStamp{})
	case VerbInbox:
		inbox, err := store.Inbox(sender)
		if err != nil {
			return err
		}
		ok.Inbox = &inbox
	case VerbAwaitsReply:
		awaits, err := store.AwaitsReply(req.From)
		if err != nil {
			return err
		}
		ok.AwaitsReply = awaits
	case VerbOpenQuestions:
		open, err := store.OpenQuestions()
		if err != nil {
			return err
		}
		ok.OpenQuestions = open
	case VerbSettleUnanswered:
		if err := store.SettleUnanswered(sender, req.ID); err != nil {
			return err
		}
	case VerbMarkHeld:
		if err := store.MarkHeld(sender, req.IDs); err != nil {
			return err
		}
	case VerbPendingCommand:
		ok.ID = store.PendingCommand(req.Receiver, req.Command)
	case VerbForward:
		if err := store.Forward(sender, req.ID, req.Receiver); err != nil {
			return err
		}
	case VerbLog:
		ok.Log = store.Log(LogFilter{ID: req.ID, From: req.From, To: req.Receiver, Since: req.Since})
	case VerbInject:
		ttl := time.Duration(req.TTLSeconds) * time.Second
		if req.Command != "" || req.Argument != "" {
			if req.Wait || req.Interrupt {
				return errors.New("creel: a command inject takes neither wait nor interrupt")
			}
			result, err := store.InjectCommand(sender, req.Receiver, Command{Name: req.Command, Argument: req.Argument}, ttl)
			if err != nil {
				return err
			}
			ok.ID = result.ID
			break
		}
		if req.Wait {
			result, waiter, err := store.InjectWait(sender, req.Receiver, req.Text, ttl, req.Interrupt)
			if err != nil {
				return err
			}
			return d.awaitOutcome(conn, reader, waiter, result.ID, sender, postStamp{})
		}
		result, err := store.Inject(sender, req.Receiver, req.Text, ttl, req.Interrupt)
		if err != nil {
			return err
		}
		ok.ID, ok.Interrupted = result.ID, result.Interrupted
	case VerbWaitInject:
		waiter, err := store.WaitInject(sender, req.ID)
		if err != nil {
			return err
		}
		return d.awaitOutcome(conn, reader, waiter, req.ID, sender, postStamp{})
	case VerbInterrupt:
		sent, err := store.Interrupt(sender, req.Receiver)
		if err != nil {
			return err
		}
		ok.Sent = sent
	case VerbHold:
		held, err := store.Hold(sender, req.Receiver, time.Duration(req.ForSeconds)*time.Second)
		if err != nil {
			return err
		}
		ok.Hold = &held
	case VerbRelease:
		released, err := store.Release(sender, req.Receiver)
		if err != nil {
			return err
		}
		ok.Released = released
	case VerbWithdraw:
		withdrawn, err := store.Withdraw(sender, req.Receiver)
		if err != nil {
			return err
		}
		ok.Withdrawn = &withdrawn
	case VerbDropRun:
		dropped, err := store.DropRun(sender, req.Run)
		if err != nil {
			return err
		}
		ok.Dropped = dropped
	case VerbMachineTake:
		taken, err := store.TakeMachineOutbound(sender)
		if err != nil {
			return err
		}
		ok.MachineOutbound = taken
	case VerbMachineReport:
		if err := store.ReportMachineHold(sender, req.ID, req.Reason); err != nil {
			return err
		}
	case VerbMachineSettle:
		var err error
		if req.Delivered {
			err = store.SettleMachineDelivered(sender, req.ID, req.SlackTS)
		} else {
			err = store.SettleMachineReturned(sender, req.ID, req.Reason)
		}
		if err != nil {
			return err
		}
	case VerbMachineDeliver:
		if req.Machine == nil {
			return fmt.Errorf("creel: a %s request carries no mail", req.Verb)
		}
		id, err := store.DeliverMachine(sender, *req.Machine)
		if err != nil {
			return err
		}
		ok.ID = id
	default:
		return fmt.Errorf("%s %q", unknownVerbText, req.Verb)
	}
	return d.write(conn, ok)
}

// postStamp is what a waiting post's responses carry about its receiver beside the outcome; other waits carry none.
type postStamp struct {
	interrupted  bool
	receiverLive *bool
	delivered    *bool
	warning      string
	receiver     string
}

// awaitOutcome answers a waiting verb with an interim response that carries the id at once.
// A stamp's warning follows at once as a progress response.
// It then sends a progress response for each stall note of a waiting inject.
// The outcome follows when the waiter is answered.
// The interim and final responses carry the resolved sender's name.
// They also carry whether the verb stopped the receiver's turn and whether the receiver was live.
// A client that closes its connection, or a daemon that shuts down, ends the wait with no answer.
func (d *daemon) awaitOutcome(conn net.Conn, reader *bufio.Reader, waiter *Waiter, id int64, sender Sender, stamp postStamp) error {
	defer waiter.Cancel()
	if err := d.write(conn, Response{OK: true, Pending: true, ID: id, Sender: sender.Name, Interrupted: stamp.interrupted, ReceiverLive: stamp.receiverLive, Delivered: stamp.delivered, Receiver: stamp.receiver}); err != nil {
		return nil
	}
	if stamp.warning != "" {
		if err := d.write(conn, Response{OK: true, Progress: true, ID: id, Warning: stamp.warning}); err != nil {
			return nil
		}
	}
	watcher := watchClose(conn, reader)
	defer watcher.stop()
	if d.opts.beforeOutcomeWait != nil {
		d.opts.beforeOutcomeWait(waiter, watcher.closed)
	}
	for {
		select {
		case note := <-waiter.Progress:
			if err := d.write(conn, progressResponse(id, note)); err != nil {
				return nil
			}
		case outcome := <-waiter.C:
			// A note read before the outcome still goes out first, so the client sees the last stall in order.
			select {
			case note := <-waiter.Progress:
				if err := d.write(conn, progressResponse(id, note)); err != nil {
					return nil
				}
			default:
			}
			if reading := outcome.Reading; reading != nil {
				// The close watch reads the connection the acknowledgement arrives on, so it ends first.
				watcher.stop()
				_ = d.write(conn, Response{OK: true, ID: id, Sender: sender.Name, Outcome: outcome.Kind, Messages: reading.Messages, AckRequired: true})
				// Handed over even when the write failed: the ack line's failed read then releases the reading.
				return d.awaitAck(conn, reader, sender, reading)
			}
			resp := Response{
				OK: true, ID: id, Sender: sender.Name, Interrupted: stamp.interrupted, ReceiverLive: stamp.receiverLive,
				Delivered: stamp.delivered, Receiver: stamp.receiver, Outcome: outcome.Kind, Stall: outcome.Stall, StallAt: outcome.StallAt,
			}
			if outcome.Kind == OutcomeReply || outcome.Kind == OutcomeReturned || outcome.Kind == OutcomeUnanswered {
				resp.Message = &outcome.Message
			}
			_ = d.write(conn, resp)
			return nil
		case <-watcher.closed:
			return nil
		case <-d.done:
			return nil
		}
	}
}

// progressResponse is the interim response that carries a stall note of the inject id.
func progressResponse(id int64, note StallNote) Response {
	return Response{OK: true, Progress: true, ID: id, Stall: note.Stall, StallAt: note.At}
}

// read answers a read: the caller's messages, reserved until the client acknowledges them on the same connection.
// With Wait it first waits until the caller holds unread mail.
func (d *daemon) read(conn *net.UnixConn, reader *bufio.Reader, sender Sender, req Request) error {
	var reading *Reading
	for {
		var err error
		if reading, err = d.store.Read(sender, req.From); err != nil {
			return err
		}
		if !req.Wait || len(reading.ids) > 0 {
			break
		}
		reading.Release()
		waiter, err := d.store.WaitMail(sender)
		if err != nil {
			return err
		}
		if !d.waitFor(conn, reader, waiter) {
			return nil
		}
	}
	return d.handOut(conn, reader, sender, reading)
}

// handOut answers the messages of reading.
// It journals them read only once the client acknowledges them on the same connection.
// Any other answer, or none in time, releases them.
func (d *daemon) handOut(conn *net.UnixConn, reader *bufio.Reader, sender Sender, reading *Reading) error {
	resp := Response{OK: true, Sender: sender.Name, Messages: reading.Messages, Echo: reading.Echo, AckRequired: len(reading.ids) > 0 || len(reading.echoIDs) > 0}
	if err := d.write(conn, resp); err != nil {
		reading.Release()
		return nil
	}
	if !resp.AckRequired {
		return nil
	}
	return d.awaitAck(conn, reader, sender, reading)
}

// awaitAck reads the client's acknowledgement of reading under ackReadTimeout.
// It journals the messages read and answers the confirmation or the refusal.
// Any other answer, or none in time, releases them.
func (d *daemon) awaitAck(conn net.Conn, reader *bufio.Reader, sender Sender, reading *Reading) error {
	_ = conn.SetReadDeadline(time.Now().Add(ackReadTimeout))
	line, err := readLine(reader, maxRequestBytes)
	var ack ackLine
	if err != nil || json.Unmarshal(line, &ack) != nil || !ack.Ack {
		reading.Release()
		return nil
	}
	if err := reading.Ack(); err != nil {
		// A claim's and a ring's Ack log their failure themselves, as ack-failed, so only a read logs it here.
		if reading.read {
			logger.Warn("creel daemon: could not journal an acknowledged read", "error", err)
		}
		return d.write(conn, Response{OK: false, Error: err.Error()})
	}
	return d.write(conn, Response{OK: true, Sender: sender.Name})
}

// waitFor blocks until the waiter is answered, and reports false when the client left or the daemon is shutting down.
func (d *daemon) waitFor(conn net.Conn, reader *bufio.Reader, waiter *Waiter) bool {
	defer waiter.Cancel()
	watcher := watchClose(conn, reader)
	defer watcher.stop()
	select {
	case <-waiter.C:
		return true
	case <-watcher.closed:
	case <-d.done:
	}
	return false
}
