// item.go declares the items the autonomy module takes, the settlement row each kind maps to,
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
	// KindGateHold is a review round or run the settlement table holds.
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
	// For a dobby line they are the tags of the seam's own post of it, zero where that post carries none.
	Tags creelengine.PostTags
	// Direct posts the item as the dobby would without the module, for an item the module does not route.
	Direct func() error
	// Orch resolves the orch strand the item goes to and reports whether one is recorded.
	// Nil means the module's own orch resolution.
	// A seam whose line goes to one orch alone sets it, so the module sends the item where the seam sends it.
	Orch func() (strand string, recorded bool)
	// HandOn is the reason the module's answerer handed the question on, quoted under it in the forward file.
	// It is empty for an item no answerer took.
	HandOn string
}

// rowOf maps kind to the settlement row the module asks for its verdict, and reports false for a kind no row covers.
func rowOf(kind Kind) (stopclass.Action, bool) {
	switch kind {
	case KindQuestion:
		return stopclass.ActionDesignQuestion, true
	case KindRunPost, KindRunNotice, KindChase:
		return stopclass.ActionResume, true
	case KindGateHold:
		return stopclass.ActionHold, true
	case KindTriage:
		return stopclass.ActionDarnFromTriage, true
	case KindDraftOffer:
		return stopclass.ActionReleaseDraft, true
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
	chaseRelayedStencilName   = "autonomy-chase-relayed"
	questionNarrowStencilName = "autonomy-question-narrow"
)

// instruction names what a forward file's instruction is built from.
type instruction struct {
	// label is the verdict the file names: orch, operator, held or info.
	label string
	// verdictStencil is the stencil that gives the instruction its frame.
	verdictStencil string
	// kindStencil is the stencil whose text fills the frame's rules.
	kindStencil string
	// closingStencil is the stencil whose text ends the frame's rules, empty for none.
	closingStencil string
}

// instructionOf picks the stencils for an item of kind whose row answered verdict.
// A kind no row covers, and any verdict that gives the orch no step, pick the information frame.
// An item whose row answers lym reaches the orch only as what lym's own taker handed on, such as a triage agent's line,
// so it picks the orch frame.
func instructionOf(kind Kind, verdict stopclass.Verdict, covered bool) instruction {
	label := infoLabel
	if covered {
		switch verdict {
		case stopclass.VerdictOrch, stopclass.VerdictOperator, stopclass.VerdictHeld:
			label = string(verdict)
		case stopclass.VerdictLym:
			label = string(stopclass.VerdictOrch)
		}
	}
	return instruction{
		label:          label,
		verdictStencil: verdictStencilPrefix + label,
		kindStencil:    kindStencilPrefix + string(kind),
	}
}
