// auditengine.go declares the audit engine interface and the engine lookup webster reads its sessions through.
// It also resolves the engine a recorded session ran under.

package websterengine

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// AuditEngine is an engine that parses a run's events and audits its fork subagents.
// Webster's recover path needs both:
// it reads the batch's turn ends through the Engine and its fork writes through the ForkAuditor.
type AuditEngine interface {
	shuttleengine.Engine
	shuttleengine.ForkAuditor
}

// AuditEngines is the engine lookup webster reads its sessions through.
// An empty name resolves the default engine, and DefaultName names that engine.
// EngineName names the engine a model choice launches on, which each launch renders its prompt for.
type AuditEngines interface {
	Lookup(name string) (shuttleengine.Engine, error)
	DefaultName() string
	shuttleengine.EngineNamer
}

// noFollowAuditor is an engine that can audit a session without following a link on the way to a transcript.
type noFollowAuditor interface {
	AuditForksNoFollow(sessionID, workdir string) (shuttleengine.ForkAudit, error)
}

// noFollowEngines is an engine lookup whose every engine audits without following a link.
type noFollowEngines struct {
	AuditEngines
}

// NoFollowEngines returns engines with every looked-up engine auditing its sessions without following a link.
// It serves a caller reading transcripts another process writes.
// Looking up an engine that cannot audit so is refused.
func NoFollowEngines(engines AuditEngines) AuditEngines {
	return noFollowEngines{AuditEngines: engines}
}

// Lookup returns the engine registered under name, auditing without following a link.
func (e noFollowEngines) Lookup(name string) (shuttleengine.Engine, error) {
	engine, err := e.AuditEngines.Lookup(name)
	if err != nil {
		return nil, err
	}
	audit, isAudit := engine.(AuditEngine)
	noFollow, isNoFollow := engine.(noFollowAuditor)
	if !isAudit || !isNoFollow {
		if name == "" {
			name = e.DefaultName()
		}
		return nil, fmt.Errorf("webster: engine %q cannot read a session's transcripts without following a link; way forward: the operator runs `lym webster reset --to report-head` from a host shell", name)
	}
	return noFollowEngine{AuditEngine: audit, auditor: noFollow}, nil
}

// noFollowEngine is one engine whose audits follow no link.
type noFollowEngine struct {
	AuditEngine
	auditor noFollowAuditor
}

// AuditForks audits the session without following a link.
func (e noFollowEngine) AuditForks(sessionID, workdir string) (shuttleengine.ForkAudit, error) {
	return e.auditor.AuditForksNoFollow(sessionID, workdir)
}

// AuditForksIncremental audits the session without following a link and leaves out the transcripts in seen.
func (e noFollowEngine) AuditForksIncremental(sessionID, workdir string, seen map[string]bool) (shuttleengine.ForkAudit, error) {
	audit, err := e.auditor.AuditForksNoFollow(sessionID, workdir)
	if err != nil {
		return shuttleengine.ForkAudit{}, err
	}
	audit.Forks = slices.DeleteFunc(audit.Forks, func(fork shuttleengine.ForkReport) bool { return seen[fork.TranscriptPath] })
	return audit, nil
}

// roleAuditEngine checks that the engine a role's choice resolves to can audit forks.
// Webster needs fork audit to read every session it spawns.
// An empty engine resolves the default engine.
// The refusal names the role's key in webster.yaml and the engine.
// It wraps the lookup's error for an engine engines does not hold.
func roleAuditEngine(engines AuditEngines, role Role, choice shuttleengine.ModelChoice) error {
	name := choice.Engine
	if name == "" {
		name = engines.DefaultName()
	}
	const wayForward = "set %s in webster.yaml to an alias whose engine audits forks with lym config webster, then re-run the verb, or under the Weave row re-step the row"
	engine, err := engines.Lookup(choice.Engine)
	if err != nil {
		return fmt.Errorf("webster: the %s role's engine %q is not held by this lym: %w; way forward: "+wayForward, role, name, err, keyName(string(role)))
	}
	if _, ok := engine.(AuditEngine); !ok {
		return fmt.Errorf("webster: the %s role's engine %q cannot audit forks, which webster needs; way forward: "+wayForward, role, name, keyName(string(role)))
	}
	return nil
}

// MasterInstructionFiles returns a function that lists the instruction files the master role's engine loads.
// The lookup is lazy: it runs when the lister is called.
// A verb that never calls it is never refused for the webster.master key.
// An engine without the shuttleengine.InstructionFileLister capability lists none.
// An engine engines does not hold is refused, wrapping the lookup's error.
// The way forward is to set master in webster.yaml.
func MasterInstructionFiles(engines AuditEngines, master shuttleengine.ModelChoice) func() ([]string, error) {
	return func() ([]string, error) {
		engine, err := engines.Lookup(master.Engine)
		if err != nil {
			name := master.Engine
			if name == "" {
				name = engines.DefaultName()
			}
			return nil, fmt.Errorf("webster: the master role's engine %q is not held by this lym: %w; way forward: set %s in webster.yaml to an alias whose engine the set holds with lym config webster, then re-run the verb", name, err, keyName("master"))
		}
		lister, ok := engine.(shuttleengine.InstructionFileLister)
		if !ok {
			return nil, nil
		}
		return lister.InstructionFiles(), nil
	}
}

// sessionAuditEngine resolves the engine a session ran under, from the engine name recorded in its state entry.
// A name the engine set holds resolves to that engine.
// One without fork audit is an internal error, since every spawn checks its engine before it runs.
// A name engines does not hold is refused, wrapping the lookup's error, naming the session and the engine.
// An empty name, from an entry written before engines were recorded, reads as the default engine.
// It is refused when that default has no fork audit.
func sessionAuditEngine(engines AuditEngines, session, recorded string) (AuditEngine, error) {
	engine, err := engines.Lookup(recorded)
	if err != nil {
		if recorded == "" {
			return nil, fmt.Errorf("webster: resolve the default engine for session %s, which records none: %w", session, err)
		}
		return nil, fmt.Errorf("webster: session %s ran under engine %q, which this lym does not hold: %w; way forward: re-run the verb, or under the Weave row re-step the row, with a lym whose engine set holds %q", session, recorded, err, recorded)
	}
	auditEngine, ok := engine.(AuditEngine)
	if ok {
		return auditEngine, nil
	}
	if recorded == "" {
		return nil, fmt.Errorf("webster: session %s records no engine, and %s %q cannot audit forks, which webster needs; way forward: set %s in shuttle.yaml back to an engine with fork audit, then re-run the verb, or under the Weave row re-step the row", session, shuttleEngineKeyName(), engines.DefaultName(), shuttleEngineKeyName())
	}
	return nil, fmt.Errorf("webster: internal error: session %s ran under engine %q, which cannot audit forks", session, recorded)
}
