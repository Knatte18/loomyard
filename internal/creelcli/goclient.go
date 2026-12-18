// goclient.go is the Go-side client of creel, which programs and strands use to call the daemon.
// Each method builds its request here.

package creelcli

import (
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// goCallTimeout bounds every request a GoClient makes except a wait for mail;
// a caller holding a lock waits at most this long per call.
const goCallTimeout = 30 * time.Second

// replyPeekTimeout bounds a look for the outcome of a posted message: an outcome that already stands answers at once.
const replyPeekTimeout = 2 * time.Second

// GoClient calls the creel daemon of one hub as a program or as a strand.
// It connects on its first call, starting the daemon when none answers.
type GoClient struct {
	client    *creelengine.Client
	shortname string
	// journalDir is the hub's creel journal directory, which exists once a daemon has served the hub.
	journalDir string
}

// NewProgramClient returns a client that signs as the program named program under the hub's shortname.
// program is an upper-case name such as BATTEN.
// Its claim carries no strand name, whatever $LYM_STRAND_NAME holds, so it never claims a strand.
// It refuses a location outside a hub, and a program name that is not well formed.
func NewProgramClient(location *lymcwd.Location, program string) (*GoClient, error) {
	return newGoClient(location, programClaim("", program))
}

// NewScopedProgramClient returns a client that signs as the program named program for the beam slug.
// The sender is "<shortname>:<slug>:<NAME>", and an empty slug gives the two-segment sender instead.
// Its claim carries no strand name.
// It refuses a location outside a hub, a malformed slug and a program name that is not well formed.
func NewScopedProgramClient(location *lymcwd.Location, slug, program string) (*GoClient, error) {
	return newGoClient(location, programClaim(slug, program))
}

// programClaim returns the claim builder of a program client:
// the program sender scoped to slug, or the two-segment sender for an empty slug.
func programClaim(slug, program string) func(shortname string) (creelengine.Claim, error) {
	return func(shortname string) (creelengine.Claim, error) {
		full, err := agentname.FormatScopedProgram(shortname, slug, program)
		if err != nil {
			return creelengine.Claim{}, fmt.Errorf("creel: the program name %q is not usable: %w", program, err)
		}
		return creelengine.Claim{Program: full}, nil
	}
}

// NewStrandClient returns a client that claims the strand named strandName and no program.
// The daemon accepts the claim only from a process in that strand's pane.
// It refuses a location outside a hub.
func NewStrandClient(location *lymcwd.Location, strandName string) (*GoClient, error) {
	return newGoClient(location, func(string) (creelengine.Claim, error) {
		return creelengine.Claim{StrandName: strandName}, nil
	})
}

// StartHubDaemon makes the daemon socket of the location's hub accept a connection, starting the daemon when none does.
// It sends no request.
// It refuses a location outside a hub, and fails when no daemon comes up.
func StartHubDaemon(location *lymcwd.Location) error {
	client, err := newGoClient(location, func(string) (creelengine.Claim, error) { return creelengine.Claim{}, nil })
	if err != nil {
		return err
	}
	return client.client.Reach()
}

// newGoClient resolves the creel geometry of the location's hub;
// it builds a client signing with the claim that claim returns for the hub's shortname.
func newGoClient(location *lymcwd.Location, claim func(shortname string) (creelengine.Claim, error)) (*GoClient, error) {
	if location == nil || location.HubPath == "" {
		return nil, errors.New("creel: a client needs a hub, and this location is not in one; way forward: call it from a worktree of a lym hub")
	}
	geometry, _, err := hubGeometry(location.HubPath)
	if err != nil {
		return nil, err
	}
	signed, err := claim(geometry.Shortname)
	if err != nil {
		return nil, err
	}
	hubPath := location.HubPath
	client := creelengine.NewClient(geometry, signed, func() (creelengine.Spawn, error) { return seam.spawn(hubPath, geometry.DaemonLogPath) }, seam.clock)
	return &GoClient{client: client, shortname: geometry.Shortname, journalDir: geometry.JournalDir}, nil
}

// Shortname returns the shortname of the client's hub.
func (c *GoClient) Shortname() string { return c.shortname }

// Post leaves body as a message for receiver and returns its id.
func (c *GoClient) Post(receiver, body string) (int64, error) {
	return c.PostTagged(receiver, body, creelengine.PostTags{})
}

// PostTagged leaves body as a message for receiver carrying tags and returns its id.
// A topic replaces the caller's unread mail to receiver under the same topic.
func (c *GoClient) PostTagged(receiver, body string, tags creelengine.PostTags) (int64, error) {
	resp, err := c.client.Call(creelengine.Request{
		Verb: creelengine.VerbPost, Receiver: receiver, Text: body, Topic: tags.Topic, Run: tags.Run, Fallback: tags.Fallback,
		TurnReply: tags.TurnReply,
	}, goCallTimeout, nil)
	return resp.ID, err
}

// Ask leaves body as a question for receiver carrying tags and returns its id.
// The question expects a reply, so creel chases a strand that reads it and leaves it unanswered.
func (c *GoClient) Ask(receiver, body string, tags creelengine.PostTags) (int64, error) {
	resp, err := c.client.Call(creelengine.Request{
		Verb: creelengine.VerbPost, Receiver: receiver, Text: body, ExpectReply: true, Topic: tags.Topic, Run: tags.Run, Fallback: tags.Fallback,
		TurnReply: tags.TurnReply,
	}, goCallTimeout, nil)
	return resp.ID, err
}

// Reply answers message id with text, as the message's holder, and returns the reply's id.
func (c *GoClient) Reply(id int64, text string) (int64, error) {
	resp, err := c.client.Call(creelengine.Request{Verb: creelengine.VerbReply, ID: id, Text: text}, goCallTimeout, nil)
	return resp.ID, err
}

// SettleUnanswered settles unanswered the open question id that the caller holds.
// Only a program client may settle.
func (c *GoClient) SettleUnanswered(id int64) error {
	_, err := c.client.Call(creelengine.Request{Verb: creelengine.VerbSettleUnanswered, ID: id}, goCallTimeout, nil)
	return err
}

// MarkHeld marks the posts in ids that the caller holds as still tended.
// A post the caller does not hold is skipped.
// Only a program client may mark.
func (c *GoClient) MarkHeld(ids []int64) error {
	_, err := c.client.Call(creelengine.Request{Verb: creelengine.VerbMarkHeld, IDs: ids}, goCallTimeout, nil)
	return err
}

// DropRun returns undelivered the hub's unread mail tagged with run, whoever sent it, and answers what it dropped.
// Only a program client may drop.
// A hub whose creel journal does not exist holds no mail, so the call answers none and starts no daemon.
func (c *GoClient) DropRun(run string) ([]creelengine.WithdrawnMessage, error) {
	if _, err := os.Stat(c.journalDir); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	resp, err := c.client.Call(creelengine.Request{Verb: creelengine.VerbDropRun, Run: run}, goCallTimeout, nil)
	return resp.Dropped, err
}

// ReadAll reads every unread message of the caller without waiting and hands them to handle.
// The daemon marks them read only once handle returns nil, so a handler error leaves them unread.
// With nothing unread handle is not called.
func (c *GoClient) ReadAll(handle func([]creelengine.Message) error) error {
	_, err := c.client.Call(creelengine.Request{Verb: creelengine.VerbRead}, goCallTimeout, func(resp creelengine.Response) error {
		return handle(resp.Messages)
	})
	return err
}

// ReadWait blocks until the caller has unread mail.
// It hands the mail to handle and acknowledges it only when handle returns nil.
// It returns nil once the daemon confirms the acknowledgement.
// Its timeout bounds the wait for mail, the handler and the confirmation together;
// an ErrWaitTimeout can follow a handler that ran.
// A connection lost before or after the handler ran sends the read again, up to creelengine.MaxReconnects;
// so the handler can run a second time for mail it already saw.
// A refused confirmation, the timeout and exhausted reconnects return their error;
// a handle error releases the read unacknowledged and is returned as is.
func (c *GoClient) ReadWait(timeout time.Duration, handle func([]creelengine.Message) error) error {
	_, err := c.client.Call(creelengine.Request{Verb: creelengine.VerbRead, Wait: true}, timeout, func(resp creelengine.Response) error {
		return handle(resp.Messages)
	})
	return err
}

// HubStrands lists the strands of the hub at hubPath, live or not.
// It follows the creel daemon's listing, so a caller reads the same strand set the daemon does.
// The listing reads reed's tmux server, so inside a tent it refuses, naming the host shell.
func HubStrands(hubPath string) ([]creelengine.Strand, error) {
	if tenting.Inside() {
		return nil, shuttleengine.NoBrokerRequest("listing the hub's strands reaches reed's tmux server")
	}
	return NewHubDelivery(hubPath, reedengine.Outside{}).Strands()
}

// Inject queues text to be typed into receiver's pane at its next idle and returns the inject's id;
// a zero ttl takes the default.
func (c *GoClient) Inject(receiver, text string, ttl time.Duration) (int64, error) {
	resp, err := c.client.Call(creelengine.Request{Verb: creelengine.VerbInject, Receiver: receiver, Text: text, TTLSeconds: int64(ttl / time.Second)}, goCallTimeout, nil)
	return resp.ID, err
}

// InjectCommand queues command to be run in the strand receiver at its next idle and returns the inject's id;
// a zero ttl takes the default.
func (c *GoClient) InjectCommand(receiver string, command creelengine.Command, ttl time.Duration) (int64, error) {
	resp, err := c.client.Call(creelengine.Request{
		Verb: creelengine.VerbInject, Receiver: receiver, Command: command.Name, Argument: command.Argument, TTLSeconds: int64(ttl / time.Second),
	}, goCallTimeout, nil)
	return resp.ID, err
}

// WaitInject waits up to timeout for the outcome of inject id, which this client queued, and returns it.
// An inject still queued at the timeout fails with creelengine.ErrWaitTimeout.
func (c *GoClient) WaitInject(id int64, timeout time.Duration) (creelengine.OutcomeKind, error) {
	resp, err := c.client.Call(creelengine.Request{Verb: creelengine.VerbWaitInject, ID: id, Wait: true}, timeout, nil)
	return resp.Outcome, err
}

// ReplyOutcome reads what came of message id, which this client posted, without waiting for it.
// It answers the outcome with its message once one stands: a reply, or the message unanswered or returned.
// An empty outcome means none stands yet.
func (c *GoClient) ReplyOutcome(id int64) (creelengine.OutcomeKind, *creelengine.Message, error) {
	resp, err := c.client.Call(creelengine.Request{Verb: creelengine.VerbWaitReply, ID: id, Wait: true}, replyPeekTimeout, nil)
	if errors.Is(err, creelengine.ErrWaitTimeout) {
		return "", nil, nil
	}
	return resp.Outcome, resp.Message, err
}

// PendingCommand returns the id of the command inject named name to receiver that has no outcome yet, 0 for none.
func (c *GoClient) PendingCommand(receiver string, name creelengine.CommandName) (int64, error) {
	resp, err := c.client.Call(creelengine.Request{Verb: creelengine.VerbPendingCommand, Receiver: receiver, Command: name}, goCallTimeout, nil)
	return resp.ID, err
}

// Log returns the journal entries matching filter, oldest first.
func (c *GoClient) Log(filter creelengine.LogFilter) ([]creelengine.LogEntry, error) {
	resp, err := c.client.Call(creelengine.Request{Verb: creelengine.VerbLog, ID: filter.ID, From: filter.From, Receiver: filter.To, Since: filter.Since}, goCallTimeout, nil)
	return resp.Log, err
}

// AwaitsReply reports whether strand awaits the reply to a question it asked.
func (c *GoClient) AwaitsReply(strand string) (bool, error) {
	resp, err := c.client.Call(creelengine.Request{Verb: creelengine.VerbAwaitsReply, From: strand}, goCallTimeout, nil)
	return resp.AwaitsReply, err
}

// OpenQuestions returns the questions the hub's strands asked that are still open, oldest first.
func (c *GoClient) OpenQuestions() ([]creelengine.OpenQuestion, error) {
	resp, err := c.client.Call(creelengine.Request{Verb: creelengine.VerbOpenQuestions}, goCallTimeout, nil)
	return resp.OpenQuestions, err
}

// AwaitsReplyProbe returns a probe that reports whether a strand of the location's hub awaits a reply.
// The reply is the answer to a question the strand asked.
// Each call asks the hub's daemon.
// A caller in the pane of a strand that is not an orch's signs as that strand.
// It signs as program when the daemon refuses that claim as coming from outside the pane.
// Any other caller signs as program.
func AwaitsReplyProbe(location *lymcwd.Location, program string) func(strand string) (bool, error) {
	return func(strand string) (bool, error) {
		if claimed := os.Getenv(agentname.StrandNameEnv); claimsNonOrchStrand(claimed) {
			client, err := NewStrandClient(location, claimed)
			if err != nil {
				return false, err
			}
			awaits, err := client.AwaitsReply(strand)
			if !errors.Is(err, creelengine.ErrStrandClaimOutsidePane) {
				return awaits, err
			}
		}
		client, err := NewProgramClient(location, program)
		if err != nil {
			return false, err
		}
		return client.AwaitsReply(strand)
	}
}

// claimsNonOrchStrand reports whether name is a strand name whose role is not an orch's.
func claimsNonOrchStrand(name string) bool {
	parsed, err := agentname.Parse(name)
	return err == nil && !agentname.MatchesRole(parsed.Role, agentname.RoleOrch)
}

// Hold holds receiver's deliveries to the caller's own for duration.
func (c *GoClient) Hold(receiver string, duration time.Duration) error {
	_, err := c.client.Call(creelengine.Request{Verb: creelengine.VerbHold, Receiver: receiver, ForSeconds: int64(duration / time.Second)}, goCallTimeout, nil)
	return err
}

// Release ends the caller's hold on receiver and reports whether there was one.
func (c *GoClient) Release(receiver string) (bool, error) {
	resp, err := c.client.Call(creelengine.Request{Verb: creelengine.VerbRelease, Receiver: receiver}, goCallTimeout, nil)
	return resp.Released, err
}

// TakeMachine answers the pending messages to other machines, oldest first.
// Only a carrier's program client may take.
func (c *GoClient) TakeMachine() ([]creelengine.MachineOutbound, error) {
	resp, err := c.client.Call(creelengine.Request{Verb: creelengine.VerbMachineTake}, goCallTimeout, nil)
	return resp.MachineOutbound, err
}

// ReportMachine tells creel the relay holds message id for reason.
// Only a carrier's program client may report.
func (c *GoClient) ReportMachine(id int64, reason string) error {
	_, err := c.client.Call(creelengine.Request{Verb: creelengine.VerbMachineReport, ID: id, Reason: reason}, goCallTimeout, nil)
	return err
}

// SettleMachineDelivered settles message id as delivered.
// slackTS is the Slack timestamp of the relay's post, and empty for the peer service.
// Only a carrier's program client may settle.
func (c *GoClient) SettleMachineDelivered(id int64, slackTS string) error {
	_, err := c.client.Call(creelengine.Request{Verb: creelengine.VerbMachineSettle, ID: id, Delivered: true, SlackTS: slackTS}, goCallTimeout, nil)
	return err
}

// SettleMachineReturned settles message id as returned to its sender for reason.
// Only a carrier's program client may settle.
func (c *GoClient) SettleMachineReturned(id int64, reason string) error {
	_, err := c.client.Call(creelengine.Request{Verb: creelengine.VerbMachineSettle, ID: id, Reason: reason}, goCallTimeout, nil)
	return err
}

// DeliverMachine offers creel one message from an orch of another machine and answers the id it has here.
// Only a carrier's program client may deliver.
func (c *GoClient) DeliverMachine(mail creelengine.MachineMail) (int64, error) {
	resp, err := c.client.Call(creelengine.Request{Verb: creelengine.VerbMachineDeliver, Machine: &mail}, goCallTimeout, nil)
	return resp.ID, err
}

// Withdraw removes the caller's own queued injects to receiver and its own unread mail held by receiver;
// it answers what it removed.
func (c *GoClient) Withdraw(receiver string) (creelengine.WithdrawResult, error) {
	resp, err := c.client.Call(creelengine.Request{Verb: creelengine.VerbWithdraw, Receiver: receiver}, goCallTimeout, nil)
	if err != nil || resp.Withdrawn == nil {
		return creelengine.WithdrawResult{}, err
	}
	return *resp.Withdrawn, nil
}
