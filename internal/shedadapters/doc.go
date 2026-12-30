// Package shedadapters holds the shedengine.ShedProducer adapters for a Shed-built product's flat producer list.
// Each adapter lets Shed drive one engine as an ordinary producer, as a thin translation layer over that engine.
// WeaverProducer wraps one Weaver run.
// BurlerReviewProducer and BurlerFixProducer each wrap one half of a Burler round.
// MultiLLMProducer wraps one seat table as a single Shed row.
// Bouncer is the generic review-gate producer and the exception:
// it is new logic that composes its own prompt.
// CommandProducer wraps no engine: it runs one shell command once, for side actions a run must never halt over.
//
// # Outcome mapping
//
// Each adapter maps its own verdict onto Done or Stuck.
// The Bouncer alone also maps onto Awaiting, the hand-off to the run's parent.
// It does so when its judge finds the review circling or its bounce budget is spent.
//
//   - WeaverProducer: the engine's "done" outcome is Done with the engine's summary path.
//     Its "stuck" outcome and its run errors are Stuck, except a build-skew error.
//     A Stuck from a "stuck" outcome consults the plan-conflict record and may ask for a reroute (OutputPointer.Reroute).
//   - BurlerReviewProducer and BurlerFixProducer: a finished half maps to Stuck, never Done.
//     That Stuck is a routine hand-off, not a stuck condition:
//     the review row hands to the fix row, and the fix row hands to the segment's Bouncer.
//     Only the judge decides that a round is finished.
//     Hand-ons are BudgetExempt, so the Bouncer's own budget check is the segment's one budget.
//     A half that ended on an uncleared API-error stall is retried like a died one.
//   - MultiLLMProducer: the chair's done outcome is Done with the chair's first output as the path.
//     A done chair whose gate failed is Stuck.
//     A chair that started and timed out is Stuck with an empty path, because its outputs may not exist.
//     That chair is already stopped,
//     so its reason says the session was stopped and that a resume starts the row over;
//     it also names the elapsed time, the limit and the last session state.
//     A writer seat that ended the step decides it instead of the chair.
//     Every such Stuck reason ends with the way forward of running `lym loom resume`.
//   - Bouncer: the judge's verdict is CONVERGED, CONTINUE or CIRCLING.
//     CONVERGED maps to Done only on the harvest that earns it, within the Call that produced it.
//     CONTINUE maps to Stuck, and CIRCLING to Awaiting.
//     All three report the round's ledger path.
//     Every other path reports an empty Path.
//
// A pointer is either an existing file or empty, because Shed never stats a pointer.
// A gated producer is a gate carrier: its pointers carry the gate count and spans of the run.
// A gated producer told a findings path keeps an exhausted gate's findings in it, and its Stuck reason names the file.
// A later call whose gate passed leaves the file in place, so a halt never names a removed file.
//
// # Told, never derived
//
// Every constructor receives already-resolved absolute paths and already-constructed engines (or a factory over them).
// No adapter derives a path from the working directory or git, and no adapter writes the literals _lym or .lym.
// Each constructor also takes a name string, used only as a log field and in error text.
// Call(ctx) carries no identity of its own, so two instances of one adapter type in a producer list are expected.
// An injected clock resolves only the archive filename's same-second collision suffix.
// It never feeds Shed's own history[].at field.
// NewBouncer is the one validating, error-returning constructor:
// validating lazily at first Call would turn a wiring typo into a mid-run failure in an unattended segment.
//
// # The round-artifact convention
//
// This is the binding two-sided contract between the Burler rows and their segment's Bouncer.
// Artifact names are one canonical set per round with no attempt suffix:
// round-<N>-review.md, round-<N>-fixer-report.md and the acceptance record round-<N>-acceptance.md.
// N is a positive decimal integer with no leading zeros.
// A file an agent writes lies in the folder of its role and round, `round-<N>/<role>/`, which package agentdirs names.
// The records lym writes, the acceptance record among them, lie flat in the told run directory.
// Lym writes in an agent's folder only once that agent has ended, and only an empty focus file or a corrected ledger.
// The run directory is archived only once no agent that writes in it lives.
// A retry writes to the same paths.
// The presence of all three files means only that round N has an accepted review and a fixer report.
// It never means that anyone has judged the round, nor that the fix finished:
// a fixer writes its report before its gate runs, so only the round's snapshot record tells that the fix finished.
// The review row therefore also requires round N's bouncer verdict and ledger to exist and parse before it advances:
// otherwise a Bouncer's degraded Stuck would buy an extra fixer round over a review nobody judged.
// The Bouncer must never be entered over an orphaned review, one left by a process killed between the two rows:
// it resolves the round from the review file alone.
// A row that finds an orphaned review archives it before the Bouncer is routed to.
//
// The next-round directive is round-<N>-focus.md, YAML frontmatter carrying round, exclude_lenses and focus.
// Its token names the round the directives are for: a Bouncer rejecting round N writes the file for round N+1,
// and the seed call writes the file for round 1.
// A directive that does not read counts as no directive.
// A fanned round's lens exclusions accumulate across the segment generation and return only with a new generation.
// Every completed round also leaves round-<N>-usage.yaml and round-<N>-snapshot.json in the told run directory.
// The usage record also keeps the warnings of the audits of the round's forks.
// The judge's facts file repeats those of the review's forks, so a lens that never reported is not read as a clean one.
//
// The told run directory's whole content is durable record the wiring layer commits.
// So is every timestamped archive the adapters write beside or inside it.
// The adapters therefore write nothing there that is not meant for git.
//
// # Shared cancellation rule
//
// A Call whose context is already cancelled starts nothing.
// On exit, a cancelled context replaces every result except a genuine success verdict:
// shuttle's OutcomeDone, Weaver's "done", or the Bouncer's own harvested verdict.
// Such a verdict is returned as its mapped outcome with its pointer.
// Discarding it would leave Shed no history entry and make the next Call pay for the same LLM session twice.
// A harvested verdict is a verdict and ledger that both exist and parse.
// It is returned even when the run that produced them reported an error.
//
// The Burler rows are the exception:
// they always surface cancellation as a non-nil error, never as Stuck, including on a finished half.
// A finished-then-cancelled half keeps its files, so from-disk round resolution advances past it on the next call.
//
// A cancel during a run is observed only once the wrapped run reaches a terminal outcome or its own configured deadline.
//
// # Every spawning adapter probes for a live agent first
//
// Every adapter asks whether an agent for this exact step is still alive before it starts anything.
// A driver crash leaves the round's agent alive, and without a probe the next Call would spawn a second agent over it:
// two sessions would write one review, and on a fix-scope: source row two sessions would commit to one branch.
// The probe always runs before the archive.
// Archiving renames the files a live agent is about to write and would make an attached run unable to classify done.
// A live agent is resumed or waited on; a done or gone one falls through to a fresh spawn, archiving first.
// A MultiLLMProducer's fresh-spawn preparation runs only on the fresh path, after the probe and before the archive,
// so it cannot be a decorator, which would run before the probe.
// WeaverProducer leaves this to the Weaver run itself, which resumes from the run's state.
//
// The re-bounce spawns nothing, but a parsing round-1 focus file proves only that the seed wrote its output;
// it does not prove that the seed exited, so returning Stuck without waiting could abandon a live seed.
// The entry probe uses the judge spec's own three output paths:
// attaching makes that call the judgment's harvest, rather than clearing or replaying over a live judge.
//
// # The review row and the fix row
//
// BurlerReviewProducer and BurlerFixProducer split a review segment's round into two Shed rows,
// each driving one half of a Burler round through BurlerHalfRunner.
// The acceptance record holds the round and the SHA-256 of the accepted review in YAML frontmatter.
// Only the review row writes it, after the review passed the strict parse.
// A record that is absent or does not parse reads as absent.
//
// The review row spawns at most two attempts, the second only after a died, timed-out or fork-count-violating first.
// An accepted review writes its record and hands on BudgetExempt with the review as the pointer's path.
// Every other end archives the round's review, fixer report and acceptance record,
// except that nothing is archived when the reviewer could not be stopped.
// A review with no acceptance record beside it is an orphan and is reviewed again.
// The fix row requires the next round's accepted review, unless it finds the gate's mark below.
// A row told to require fans refuses a round with no recorded fan names once no live fixer is found, and archives it.
// The review's decision-class findings go to the run's parent when a fresh fix starts, never on the resume of a live one.
// A finished fix hands on BudgetExempt, and the round's snapshot record marks it finished.
// A resume that finds that mark on an unjudged round hands the round on for judgment with no fixer run.
// A resume that finds a fixer report without the mark resumes the live fixer, or runs the fixer again when none is live.
// No round is so judged before its fix gate has run.
// A fixer that could not be stopped archives nothing, since it may still be writing the round's files.
// A finished fix whose gate failed archives the round's files and returns a counted Stuck with an empty path,
// so the Bouncer's next round reviews afresh.
// The round's snapshot record marks it retired by its gate until the next fix over it starts.
// When that Stuck spends the row's bounce budget, the run blocks at the fix row with the round already archived,
// so a resume finds the mark and hands on BudgetExempt with an empty path, as the Stuck would have.
// A gate that failed terminally halts the run at the fix row instead:
// such a stop, as a cost baseline is, is one that no fix or review mends.
// A budget stop whose fixer report passes its check keeps the round,
// so a resume once the stop is settled hands the finished fix to judgment.
// Any other terminal stop archives the fixer report alone, so that resume runs the fixer again and its gate with it.
// Any other fix failure archives the fixer report alone, so a resume re-spawns the fixer without the reviewer.
// The round's snapshot record keeps why the report was set aside, under the accepted review's digest.
// The next fixer over that review is told it runs again, why, and where the report went;
// so is a retry that finds a report its died or timed-out first attempt left.
//
// Reviewer and fixer fans are recorded in the round's usage record before the first attempt.
// A later edit of the per-round fan lists therefore changes only rounds spawned after the edit.
//
// # The Bouncer
//
// The Bouncer does not trust the judge alone with the rules it states.
// A CONVERGED with an open BLOCKING ledger entry is archived and re-judged within the bounce budget.
// So is a CONVERGED over a BLOCKING review, and any verdict over a review that does not read or parse.
// So is any verdict whose ledger drops a key of the previous round's ledger.
// Only keys are compared across ledgers.
// So is any verdict whose ledger does not account for each BLOCKING finding of the round's own review.
// A ledger entry lists the review findings mapped to it under `findings`.
// An entry that closes or downgrades a BLOCKING finding needs that finding's id in the verdict's rationale.
// On the decision route, so does an entry that gives class decision to a BLOCKING finding of another class.
// An entry closed over a fix the round's fixer reported is opened again until the verifier pass confirms the fix.
// A verdict file must carry exactly CONVERGED, CONTINUE or CIRCLING; any other word reads as no judgment.
// Call acts on a judgment that provably happened: a verdict and ledger that both exist and parse.
// It acts regardless of what the shuttle run itself reported.
//
// From round 2 on, the judge's decision rule lets a gating key first raised in the latest round converge.
// Such a key is carried into the decision record's `## Open risks`.
// A Bouncer with FirstRaisedGates set, as a hardener campaign's is, rules every round by round 1's rule instead.
//
// A CONTINUE or CIRCLING round escalates to the run's parent instead of halting for a human.
// The causes are budget, circling, hard-cap, decision and stalemate; BouncerConfig names the seams that enable each.
// A stalemate is also a round below the soft-cap window whose fixer deferred a carried finding.
// The finding is MEDIUM or BLOCKING, and the round before had deferred it too.
// Another fix round would only defer it again, so the round escalates.
// That check needs no seam.
// An escalation writes round-<N>-escalation.md and round-<N>-parent-notice.md and returns Awaiting with the ledger path.
// A re-call over an existing record rewrites nothing and returns the same Awaiting.
// With BouncerConfig.OperatorSettles set, an escalated round is accepted at once instead:
// the record stands, and the carry-over takes the round's open findings to the row that puts them to the operator.
// A round with a finding of class decision or a handed one can be held back from that accept first.
// It is re-judged over a refused judgment, at a spent budget too.
// It runs another round over an open BLOCKING entry of another class outside the soft-cap window.
// A recorded decision is acted on first, whatever the budget.
// A pending accept settles its record and maps to Done after Approve and Commit.
// A continue below the hard cap maps to Stuck, BudgetExempt when the cause is budget or the budget is reached.
// A spent budget over an open BLOCKING ledger entry escalates with cause budget, so no automatic accept passes the round.
// The escalation record also marks an escalation raised over an input that could not be read, and a red live gate.
// The record also marks whether the round is at or past the hard cap.
// ReadEscalationFacts reads those marks.
// It also reads the round's open BLOCKING entries and the BLOCKING findings its fixer deferred.
// It reports too whether the segment's one continue past a spent budget is spent.
// That continue is one with cause budget that no Bouncer recorded.
// Before it does, a verifier pass checks the fix commits.
// It covers the entries whose findings the round's fixer reported fixed.
// It writes round-<N>-verification.md, and each entry it closes is resolved in the ledger.
// The parent hears only of the rest.
// A harvested judgment and a replayed one settle alike.
// A pass that settles a judged round calls the CarryOver seam, which only writes the segment's `## Open risks` entry
// and approves nothing.
// The entry of an accepted round also holds each finding the ledger names nowhere.
// Those come from the round's review and from the parent's report to its judge.
// The entry says so when that report cannot be read.
// The parent rules on a review's decision-class findings and on the design findings the round's fixer handed to it.
// A handed finding's line in the decision escalation carries the fixer's reason,
// and a fix producer that notifies the parent sends the handed findings once the fix finishes.
// BuildRoundContext marks both kinds held on the next round's prior findings.
// A continue recorded through RecordInScopeContinue names findings the parent rules on that it ruled in scope;
// BuildRoundContext marks them on the next round's prior findings, so that round's fixer takes them.
// A decision recorded through RecordArbiterDecision is marked as the arbiter's, which ReadEscalationFacts reports;
// its continue may name findings ruled in scope too, under the same rule as RecordInScopeContinue.
// A segment holds at most one hard-cap grant, recorded through RecordHardCapGrant at an escalated round.
// It raises the segment's hard cap for every reader of the cap, through GrantedHardCap,
// so the round after the granted one runs in the generation that granted it; a new generation carries it.
// While it stands, RecordInScopeContinue rules findings in scope at an escalation of any cause.
// BouncerConfig.ScopeClosed marks a segment after the task's scope closed.
// Its decision escalation names that ruling and a board note in place of a decision-record entry.
// The exception is a bug entry's no-test-seam or no-bug-fixed entry, which the record still takes.
// A decision halt is a recorded accept held by a refusal at the budget and the hard cap.
// It archives the judge outputs and halts the run with a Reason opening with DecisionHaltPrefix.
// Drift-Verify opens the Reason of its decision halts with the same prefix.
// A Reason that opens with it marks a halt for the run's parent.
//
// Re-entry over a settled verdict depends on the generation and settle records.
// A live settle record over an unchanged subject re-settles with no spawn.
// A changed subject starts a new generation, which archives the run directory with its records.
// A segment without BouncerConfig.FullGeneration starts an amendment under BouncerConfig.AmendAllowance instead.
// With no record at all, the run clears and re-seeds.
//
// # The round context
//
// BuildRoundContext returns what a round's review is judged against, from round N-1's files in the run directory.
// RoundContextSources names what it reads beyond the run directory; an empty path or a nil reader reads nothing.
// The context's AmendingTexts holds the full text of every added entry whose title the plan amendment record lists.
// That includes entries added before the round's start.
// The caller provides the reader of those titles.
// The context's Rulings holds the text of every ruling recorded in the decision record since round N-1 started,
// so a ruling that narrows the parent's in-scope call on a finding reaches round N's review.
//
// # The Command producer
//
// CommandProducer runs one shell command once, through CommandDeps, and derives no path.
// The command is read only through ExecutableSetting, over the template and board default layer,
// so it runs with the operator's rights and never from a layer a pair can write.
// An empty command, or a value cmd cannot quote, is Done with no process.
// A non-zero exit, a timeout and a runner error are each Done with a warning naming the log path.
package shedadapters
