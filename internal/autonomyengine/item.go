// item.go declares the items the autonomy module takes, the verdict each kind gets,
// and the stencils a verdict picks for an item's forward file.

package autonomyengine

import (
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// Kind names one kind of item the module takes.
// A kind names no autonomy level: the level comes from the item's run.
type Kind string

// The kinds of item the module takes.
const (
	// KindQuestion is an agent's question, held by a program for the module.
	KindQuestion Kind = "question"
	// KindRunPost is a post a run sent to its parent.
	KindRunPost Kind = "run-post"
	// KindRunNotice is a notice about a run the dobby drives, such as a halt.
	KindRunNotice Kind = "run-notice"
	// KindChase is the chase of an operational stall.
	KindChase Kind = "chase"
	// KindGateHold is the notice of a gate slot a run holds past its bound.
	KindGateHold Kind = "gate-hold"
	// KindRunWatch is a status line about a run the dobby watches.
	KindRunWatch Kind = "run-watch"
	// KindTriage is a `[dobby triage]` line.
	KindTriage Kind = "triage"
	// KindIntake is a `[dobby intake]` line.
	KindIntake Kind = "intake"
	// KindReport is a `[dobby report]` batch.
	KindReport Kind = "report"
	// KindDraftOffer is the module's offer of releasable drafts, one line each.
	// Each is a draft task or a project with its draft member tasks.
	KindDraftOffer Kind = "draft-offer"
	// KindNotice is any other line the dobby posts.
	// Examples are a landing line, an orphan-pair notice, a push summary and the Slack reach warning.
	KindNotice Kind = "notice"
)

// Item is one thing the module takes: a mailbox item or a line the dobby hands on.
type Item struct {
	// Kind is the item's kind.
	Kind Kind
	// Slug is the run the item concerns, empty for a line about no run.
	Slug string
	// Line is the original message.
	Line string
	// Sender is the strand or program that signed the original.
	Sender string
	// ID is the creel id of a mailbox item, zero for a dobby line.
	ID int64
	// Tags are the creel tags of a mailbox item.
	// For a dobby line they are the tags its forward carries, zero for a line with none.
	Tags creelengine.PostTags
	// Orch resolves the orch strand the item goes to and reports whether one is recorded.
	// Nil means the module's own orch resolution.
	// A seam whose line goes to one orch alone sets it, so the module sends the item where the seam sends it.
	Orch func() (strand string, recorded bool)
	// HandOn is the reason the module's answerer handed the question on, quoted under it in the forward file.
	// It is empty for an item no answerer took.
	HandOn string
}

// verdictOf returns the verdict of an item of kind, read at reading where a settlement row decides the kind.
// The orch settles every stop of a run it parents, so each item of a run's stops is the orch's at every level.
// It reports false for a kind that gives the orch no step.
func verdictOf(kind Kind, reading stopclass.Reading) (stopclass.Verdict, bool) {
	switch kind {
	case KindQuestion, KindRunPost, KindRunNotice, KindChase, KindGateHold:
		return stopclass.VerdictOrch, true
	case KindTriage:
		return stopclass.Decide(stopclass.ActionNoteToTask, reading), true
	case KindDraftOffer:
		return stopclass.Decide(stopclass.ActionReleaseDraft, reading), true
	}
	return "", false
}

// The names a forward file's stencils are built from.
const (
	verdictStencilPrefix = "autonomy-verdict-"
	kindStencilPrefix    = "autonomy-kind-"
	infoLabel            = "info"
	// The closing rules an instruction may end with.
	chasePostedStencilName    = "autonomy-chase-posted"
	questionNarrowStencilName = "autonomy-question-narrow"
)

// closingStencils maps a kind to the stencil of the rule that ends its instruction; a kind it lacks ends with none.
var closingStencils = map[Kind]string{
	KindChase:    chasePostedStencilName,
	KindQuestion: questionNarrowStencilName,
}

// instruction names what a forward file's instruction is built from.
type instruction struct {
	// label is the verdict the file names: orch, operator or info.
	label string
	// verdictStencil is the stencil that gives the instruction its frame.
	verdictStencil string
	// kindStencil is the stencil whose text fills the frame's rules.
	kindStencil string
	// closingStencil is the stencil whose text ends the frame's rules, empty for none.
	closingStencil string
}

// instructionOf picks the stencils for an item of kind with verdict.
// asksStep is false for an item that gives the orch no step, which picks the information frame.
// So does any verdict that names neither the orch, the operator nor the module.
// An item whose row answers module picks the orch frame.
// Such an item reaches the orch only as what the module's own taker handed on, such as a triage agent's line.
func instructionOf(kind Kind, verdict stopclass.Verdict, asksStep bool) instruction {
	label := infoLabel
	if asksStep {
		switch verdict {
		case stopclass.VerdictOrch, stopclass.VerdictOperator:
			label = string(verdict)
		case stopclass.VerdictModule:
			label = string(stopclass.VerdictOrch)
		}
	}
	return instruction{
		label:          label,
		verdictStencil: verdictStencilPrefix + label,
		kindStencil:    kindStencilPrefix + string(kind),
	}
}
