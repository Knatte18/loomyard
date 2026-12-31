// postreply.go relays the orch's reply to a forwarded post to the strand that sent the post.
// It also tells the orch of each reply of its that reached nobody.

package relayengine

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/logger"
)

// forwardedPost is what the relay keeps of one strand's post it forwarded to the orch.
type forwardedPost struct {
	// ID is the post's creel id.
	ID int64 `json:"id"`
	// Sender is the strand that sent the post.
	Sender string `json:"sender"`
	// StrandGUID is the identity of that strand, empty when it was unknown at the forward.
	StrandGUID string `json:"strand_guid,omitempty"`
	// SenderEnded reports that the sender had already ended at the forward.
	SenderEnded bool `json:"sender_ended,omitempty"`
	// Run is the slug of the run the post concerns, empty for none.
	Run string `json:"run,omitempty"`
}

// replyTarget is whom a reply of the orch was meant for, as far as the relay knows it.
// The zero value names nobody.
type replyTarget struct {
	// Run is the slug of the run the reply concerns.
	Run string `json:"run,omitempty"`
	// Strand is the strand that sent what the reply answers, and GUID its identity.
	Strand string `json:"strand,omitempty"`
	GUID   string `json:"guid,omitempty"`
	// Ended reports that the strand had already ended when the relay forwarded what it sent.
	Ended bool `json:"ended,omitempty"`
	// OpenQuestion is the id of the question the reply was meant to answer, where the orch now holds it, else zero.
	OpenQuestion int64 `json:"open_question,omitempty"`
}

// owedNotice is a notice of an undelivered reply that did not reach the orch and is still to be sent.
type owedNotice struct {
	// ReplyID is the creel id of the orch's reply, and ReplyTo the id it answers.
	ReplyID int64 `json:"reply_id"`
	ReplyTo int64 `json:"reply_to"`
	// From is the orch strand that sent the reply, and Body its text.
	From string `json:"from"`
	Body string `json:"body"`
	// Why is the reason the reply reached nobody.
	Why    string      `json:"why"`
	Target replyTarget `json:"target"`
}

// target returns the strand and run of the post.
func (p forwardedPost) target() replyTarget {
	return replyTarget{Run: p.Run, Strand: p.Sender, GUID: p.StrandGUID, Ended: p.SenderEnded}
}

// keepPost records that forwardID stands for the post item, when a strand sent item as a post.
// A failure is only logged, since the post already went out:
// a reply to it is then told to the orch as not delivered.
func (m *Relay) keepPost(forwardID int64, item Item) {
	if _, err := agentname.Parse(item.Sender); err != nil || item.Kind != KindRunPost || item.ID == 0 {
		return
	}
	guid, ended := m.senderIdentity(item.Sender)
	post := forwardedPost{ID: item.ID, Sender: item.Sender, StrandGUID: guid, SenderEnded: ended, Run: item.Slug}
	err := m.updateRecord(func(record *relayRecord) {
		if record.Posts == nil {
			record.Posts = map[int64]forwardedPost{}
		}
		record.Posts[forwardID] = post
	})
	if err != nil {
		logger.Warn("relayengine: a forwarded post was not recorded, so a reply to it reaches nobody",
			"post", item.ID, "forward", forwardID, "error", err)
	}
}

// relayToPoster sends the orch's reply on to the strand that sent post.
// A strand that ended, and a reply creel refuses, are told to the orch instead.
func (m *Relay) relayToPoster(ctx context.Context, reply creelengine.Message, post forwardedPost) error {
	strands, known := m.listStrands()
	if post.SenderEnded || (known && hasEnded(strands, post.Sender, post.StrandGUID)) {
		return m.tellUndelivered(ctx, reply, post.target(), fmt.Sprintf("%s, which sent post #%d, has ended", post.Sender, post.ID))
	}
	text, err := m.answerText(reply)
	if err != nil {
		return err
	}
	if _, err := m.deps.Creel.Reply(post.ID, text); err != nil {
		if !creelengine.IsDaemonRefusal(err) {
			return fmt.Errorf("reply to #%d for %s: %w", post.ID, post.Sender, err)
		}
		return m.tellUndelivered(ctx, reply, post.target(), fmt.Sprintf("creel refused it: %v", err))
	}
	m.record(post.Run, fmt.Sprintf("relayed %s's reply to post #%d to %s", reply.From, post.ID, post.Sender),
		"the orch answered the forward of the post")
	return nil
}

// tellUndelivered mails the orch that sent reply that the reply reached nobody, for the reason why.
// The mail names the strand to post to in its place and holds the reply's text.
func (m *Relay) tellUndelivered(ctx context.Context, reply creelengine.Message, target replyTarget, why string) error {
	logger.Info("relayengine: a reply of the orch reached nobody, so the orch is told",
		"id", reply.ID, "from", reply.From, "answers", reply.ReplyTo, "why", why)
	line := fmt.Sprintf("your reply #%d to #%d was not delivered: %s; way forward: %s\nThe reply was:\n%s",
		reply.ID, reply.ReplyTo, why, m.repostStep(target), reply.Body)
	if err := m.dispatch(ctx, Item{Kind: KindNotice, Slug: target.Run, Line: line, Sender: m.deps.Sender}, reply.From); err != nil {
		return err
	}
	m.record(target.Run, fmt.Sprintf("told %s that its reply #%d was not delivered", reply.From, reply.ID), why)
	return nil
}

// oweNotice records the notice that reply reached nobody, for the reason why, as still to be sent.
func (m *Relay) oweNotice(reply creelengine.Message, target replyTarget, why string) error {
	owed := owedNotice{ReplyID: reply.ID, ReplyTo: reply.ReplyTo, From: reply.From, Body: reply.Body, Why: why, Target: target}
	return m.updateRecord(func(record *relayRecord) { record.Owed = append(record.Owed, owed) })
}

// sendOwedNotices sends each owed notice of an undelivered reply, and forgets the ones that went out.
// A notice about a run that left this dobby is forgotten unsent.
func (m *Relay) sendOwedNotices(ctx context.Context) error {
	record, err := m.readRecord()
	if err != nil || len(record.Owed) == 0 {
		return err
	}
	var runs []string
	runsKnown := false
	if m.deps.Runs != nil {
		runs, runsKnown = m.deps.Runs()
	}
	var failures []error
	var done []int64
	for _, owed := range record.Owed {
		if owed.Target.Run == "" || !runsKnown || slices.Contains(runs, owed.Target.Run) {
			reply := creelengine.Message{ID: owed.ReplyID, ReplyTo: owed.ReplyTo, From: owed.From, Body: owed.Body}
			if err := m.tellUndelivered(ctx, reply, owed.Target, owed.Why); err != nil {
				failures = append(failures, err)
				continue
			}
		}
		done = append(done, owed.ReplyID)
	}
	if len(done) > 0 {
		failures = append(failures, m.updateRecord(func(record *relayRecord) {
			record.Owed = slices.DeleteFunc(record.Owed, func(owed owedNotice) bool { return slices.Contains(done, owed.ReplyID) })
		}))
	}
	return errors.Join(failures...)
}

// repostStep returns the step that gets a reply meant for target to an agent.
// A question the orch now holds is answered itself.
// Otherwise it names target's own strand while that has not ended, and else the live agents of target's run.
func (m *Relay) repostStep(target replyTarget) string {
	const command = "lym creel post %s \"<text>\""
	if target.OpenQuestion != 0 {
		return fmt.Sprintf("answer the question itself with `lym creel post --reply %d \"<text>\"`", target.OpenQuestion)
	}
	strands, known := m.listStrands()
	if target.Strand != "" && !target.Ended && (!known || !hasEnded(strands, target.Strand, target.GUID)) {
		return fmt.Sprintf("post it with `"+command+"`", target.Strand)
	}
	if target.Run == "" {
		return fmt.Sprintf("post it to the strand it is for with `"+command+"`", "<strand>")
	}
	var agents []string
	for _, strand := range strands {
		if strand.Live && agentname.TaskSlug(strand.Name) == target.Run && !creelengine.IsOrchStrand(strand.Name) {
			agents = append(agents, strand.Name)
		}
	}
	if len(agents) == 0 {
		return fmt.Sprintf("no agent of %s is known to run now, so post it to the run's next agent with `"+command+"`", target.Run, "<strand>")
	}
	return fmt.Sprintf("post it with `"+command+"` to an agent of %s that runs now: %s", "<strand>", target.Run, strings.Join(agents, ", "))
}

// forwardRun returns the slug of the run that the relay's forward id concerns.
// It is empty for a forward about no run and for one whose log is gone.
func (m *Relay) forwardRun(id int64) (string, error) {
	entries, err := m.deps.Creel.Log(creelengine.LogFilter{ID: id})
	if err != nil {
		return "", fmt.Errorf("read the log of forward #%d: %w", id, err)
	}
	for _, entry := range entries {
		if entry.ID == id && entry.Subject != "" {
			return forwardLineSlug(entry.Subject), nil
		}
	}
	return "", nil
}

// prunePosts drops the forwarded posts whose run left this dobby, once the run listing is known.
// A post about no run goes once creel's log of it is gone.
func (m *Relay) prunePosts() error {
	record, err := m.readRecord()
	if err != nil || len(record.Posts) == 0 {
		return err
	}
	var runs []string
	runsKnown := false
	if m.deps.Runs != nil {
		runs, runsKnown = m.deps.Runs()
	}
	var failures []error
	var done []int64
	for _, forwardID := range slices.Sorted(maps.Keys(record.Posts)) {
		post := record.Posts[forwardID]
		if post.Run != "" {
			if runsKnown && !slices.Contains(runs, post.Run) {
				done = append(done, forwardID)
			}
			continue
		}
		standing, err := m.originalStateOf(post.ID)
		if err != nil {
			failures = append(failures, err)
		} else if standing == originalGone {
			done = append(done, forwardID)
		}
	}
	if len(done) > 0 {
		failures = append(failures, m.updateRecord(func(record *relayRecord) {
			maps.DeleteFunc(record.Posts, func(forwardID int64, _ forwardedPost) bool { return slices.Contains(done, forwardID) })
		}))
	}
	return errors.Join(failures...)
}
