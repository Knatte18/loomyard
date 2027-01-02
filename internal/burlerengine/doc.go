// Package burlerengine runs the two halves of one review+fix round over an artifact:
// a review half that returns a verdict and a fix half that repairs the findings.
// Each half is a fresh session, the chair of its own one-seat table.
// Each half is its own shuttle run, and neither waits on, messages or knows of the other.
//
// A burler half runs once and exits.
// It knows nothing about round loops, caps, convergence, or progress across rounds.
//
// Told-geometry tier: burlerengine is a producer.
// It is told the absolute paths it operates on through its Geometry struct (WorktreeRoot, AnchorPath).
// It derives none of its own and requires none of the three resolution tiers, so it runs outside a git repository.
// A run's Geometry is built only by internal/hubgeom (hub mode) and internal/standalonegeom (told mode).
// It must not import internal/lymcwd, since it derives no path of its own;
// this is a review obligation, not machine-enforced.
//
// # Skills and the parent directive
//
// Both seats load the skills agents.yaml lists for role `burler`.
// A half whose `Profile.LanguageSkills` marks a code round also loads the language skills told to `New`.
// The chair's parent directive names Geometry.ParentName.
// An empty ParentName, as in standalone geometry, renders the no-parent variant.
//
// # The review half
//
// Engine.Review runs one fresh reviewer session.
// The reviewer explores the target, judges it against the fasit and writes the review file;
// its write surface is the review file alone, in every fix scope.
// Its gate is the review-parse entry (ReviewGateEntry), then the round-check entry (RoundCheckGateEntry).
// The entries of RunOpts.Gate follow, and judge a review only when its verdict is APPROVED.
// One that never passes on its cap leaves the round with no verdict when the approval cannot satisfy it.
// A done reviewer's end is accepted when the review file passes ParseCurrentReview
// and, for a fanned round, the cluster audit passes.
// ReviewResult carries the verdict, the findings and the Digest, the hex SHA-256 of the accepted bytes.
//
// # The assistant reviewer
//
// RunOpts.Assist adds an assistant reviewer seat to the review table, on any engine its model choice names.
// The chair waits for the assistant and judges its findings with a fork's skepticism.
// It keeps those that hold, each with `origin: assist:<seat name>`.
// The verdict stays the chair's.
// RunOpts.AssistFan fans the assistant out through its engine's own subagents; no lym fork audit covers them.
// RunOpts.AssistTimeout bounds its run, and RunOpts.AssistSkip keeps it from starting.
// ReviewResult.Assists says what became of each assistant.
// A done assistant's report is copied beside the review at AssistCopyPath; no verdict or finding reads the copy.
// ProbeReview and ResumeReview take the same RunOpts, with the recorded token and assistant.
//
// # Parent-review asks
//
// RunOpts.ParentAsk names the round's ask to its parent orch.
// Asks live in a machine-local record that ParentReviewFilesOf locates.
// Every write also mirrors the record and each report under the kept directory (ParentReviewFiles.Kept),
// and a read or write that finds no live record seeds it from that mirror.
// An ask moves only from pending-post to open and from either to an end state:
// done, timeout, no-parent, undelivered or not-sent.
// An ended ask may be cleared (ClearParentAsk): a cleared ask answers nothing, and the seat that made it asks again.
// The one move out of an end state is AnswerParentAskOrUnreached's answer to a latest ask that never reached the parent:
// one that ended no-parent or undelivered under the tag the caller names becomes done.
// An answer and a timeout never both land.
// The chair keeps every finding of a done parent report, tagged `origin: parent` (ParentOrigin).
// It lists the report ids it covers in `parent_ids` (Finding.ParentIDs).
// ParentCoverageGateEntry fails naming each report id no parent finding covers, and never passes on its cap.
// It first sets a still-open ask timeout, so a late answer is refused once the chair is done.
//
// # The fix half
//
// Engine.Fix runs one fresh fixer session.
// The review's bytes must hash to the digest Fix is told;
// a review edited after acceptance is ErrReviewChanged and never reaches a fixer.
// A review with findings of any severity spawns the fixer.
// A review with none runs the round's gates once.
// When they pass, Fix writes a fixer report with `spawned: false` and returns a skipped OutcomeDone with no session.
// When a gate fails, the fixer is spawned with the failing gates' findings as its work.
// The fixer's write surface is the fixer-report alone beyond the target scope (see FixScope).
// Its gate is RunOpts.Gate, then the fixer-report entry.
//
// RunOpts.Rerun marks a fix that runs again over a review an earlier fixer session worked.
// The fixer's work then says it runs again, not for new work, why, and where the earlier report was archived.
//
// RunOpts.DecisionsRouted marks a caller that sends decision-class findings to the run's parent.
// Fix then counts those findings as no work until the parent rules on one.
// The flag also lets the fixer hand the parent a design-class finding that no fix round can build.
// Its fixer-report gives such a finding the disposition to-parent and a reason.
// HandedToParent reads those from a report, to be routed as decision-class findings are.
// A ruling that reaches the fixer makes the ruled finding its work, and the fixer-report records it under Rulings.
// A held finding the parent ruled in scope is marked PriorFinding.InScope.
// The next round's review carries it outside class decision, so that round's fixer takes it.
// RoundContext.Rulings lists the rulings recorded since the round before started.
// The prior-findings block then tells the review that a ruling bearing on a finding narrows it.
// It also tells the review to check the ruling's premise against the code first.
// A held finding not ruled in scope keeps the held rule.
//
// The fixer-report opens with `---`-delimited YAML frontmatter over its prose.
// `dispositions` holds one entry per finding the fixer owns:
// fixed, fixed-differently, disputed, deferred, ruling or to-parent.
// ParseFixerReport is the sole parser of that frontmatter.
// Only the engine writes `spawned`.
// CheckFixerReport judges a fixer-written report against the accepted review's findings.
// FixerReportGateEntry lets the round through on its cap,
// so a slip in the frontmatter never fails the fix half, archives a round or spends a bounce.
//
// The fixer carries no rubric, fasit, PATTERN directive, focus file or prior rounds,
// so `premise false` means false against the code it reads.
// The profile's target instructions are the one row-specific text it does carry, after the fix step's work statement.
// The fixer is the round's only friction-note writer.
//
// # The fixer fan (twill fixer)
//
// Profile.FixFan names a fan from the lenses.yaml library.
// With a fan, the fixer spawns one read-only fork per lens over its change set before it writes the fixer-report.
// It records the judged result in a `## Self-check` section.
// A done twill fixer is audited:
// its forks are held to the rules of a cluster round's, whether or not the gate passed.
// The fixer commits before and after its forks, so only the span in which they ran is compared.
// When the end of that span was not recorded, the audit warns that the target was not compared.
// A wrong fork count or a fork that returned no report is a warning only, since the fix is on disk.
// Subagents the fixer starts to make its fixes are not audited.
// Such a subagent may spawn forks of its own: they are part of its work, so the audit neither checks nor counts them.
// Only the self-check forks, and whatever they spawn, are held to the read-only rule.
//
// # Review before fix
//
// Review-before-fix is a hard gate:
// the review is on disk, and accepted by Go, before the fix half spawns, so no target file is touched earlier.
// Fixing findings as they are spotted turns the review into a post-hoc rationalization of edits already made.
// No file or message rides between the halves;
// the digest the review half returns carries the acceptance, and the caller records it and hands it to the fix half.
// Nothing in a round is self-graded:
// a round ends on a verdict, and each fix is its own commit on the code branch, never pushed.
// A review segment converges only on a judge verdict.
// The fixer holds neither the fasit nor the rubric, so neither is a dispute ground:
// the reviewer applies both before it writes, and the judge rules on a finding that breaks them.
// The fix from round N is judged by a fresh reviewer in round N+1.
// That cross-round independence is the caller's discipline;
// a single round guarantees review-before-fix only within itself.
//
// The prompt assets are the seat stencils `burler-template-*`.
// They also include the instruction files `burler-step-*` and `burler-review-format`.
// They are read at call time from the hub's stencils directory.
// No compiled-in copy is used.
// Each half renders its instruction files per call into a fresh directory under `.lym` at AnchorPath.
// Nothing prunes those directories; `.lym` is machine-local and never committed.
//
// # How a half ends
//
// A half returns a nil error for every shuttleengine outcome except a hard failure.
// A hard failure is an invalid profile, a shuttle start failure, a half that cannot be stopped or a changed review.
//   - A half whose provider never came up is OutcomeDied with NotStarted, a StartError and a nil error.
//   - A half that dies or times out returns its outcome with a nil error.
//   - A done reviewer whose review gate failed is an error naming the gate, never a verdict.
//   - A done reviewer whose cluster audit or strict parse fails is that error, returned with the outcome and fork audit.
//   - A done fixer returns its Gate, passed through; a failing fixer gate returns it with a nil error.
//
// A defaulted verdict could silently terminate a caller's round loop on a malformed round,
// so a verdict parse failure on a done review is loud.
//
// Every seat is stopped before a half returns, including a timed-out or errored one.
// A seat that cannot be stopped is seatengine.ErrSeatNotStopped, returned wrapped in ErrHalfNotStopped beside it.
// The seat is never retried or archived over.
// The message ends with the way forward: run "lym reed remove <guid>", then re-step the row.
//
// # Resuming a half
//
// ProbeReview and ProbeFix tell what became of a previous session's half found on disk.
// A probe does not wait on the half.
// A half is live when the shuttle holds a run for its seat, even when its output file is on disk.
// It is done when it has no live run and its output file is present, and gone otherwise.
// A live half is stopped by the LiveHalf Handle's strand guid.
// ResumeReview and ResumeFix attach to a live half; they start nothing, and the resumed half ends as a fresh one does.
// A live half is never started a second time.
//
// # What the fixer fixes
//
// Every recorded finding is fixed by the fixer, all severities including LOW and NIT.
// Severity affects how a finding is reported, never whether it gets fixed;
// unfixed nits re-surface or silently vanish across rounds instead of ever closing.
// Three exceptions exist.
// A finding is disputed, with cited evidence in the fixer-report's Disputed section, on one of two grounds:
// its premise is false against the code, or the premise holds but every change that addresses it makes the target worse.
// Severity, size, cost or disagreement with the rubric never justify a dispute.
// A dispute never converges a segment on its own.
// A finding whose only sound change leaves the fixer's write surface is deferred, with its reason.
// On a round that routes findings to the parent, a design-class finding no fix round can build goes to the parent.
// The fixer hands it over with its reason.
// When the premise holds and the proposed change is wrong, the fixer fixes with its own change.
// It marks the finding fixed differently.
//
// # Finding class
//
// Every finding carries a required Class beside its severity:
// design (the design is wrong or a decision is missing);
// scope (the work missed a call site, file or case);
// decision (a choice is left open that the author must make);
// or consistency (two parts disagree).
// GatingClass (design) is the one class that decides when a review loop stops, in every segment.
// Class decides who decides and when the loop stops, never whether a finding is fixed.
// Filing a real problem under a low class to dodge the fix-everything default is the trap to design against.
//
// A loop that counts every blocking finding does not converge: scope findings recur.
// They recur because the author keeps adding the newly named files instead of fixing the cause.
// So the loop stops on a round with no design finding rather than on a flat cap.
// An exclusion has to be written on both sides:
// telling the writer not to enumerate X while the reviewer still flags a missing X recreates the non-convergent loop.
//
// # Profile vs RunOpts
//
// Profile is the content contract for one round: what to review (Target) and what to judge it against (Fasit).
// RunOpts holds run-tuning that is resolved from config and may vary per invocation.
// An example is each half's model and effort per round of the same artifact.
//
// # FixScope: overlay vs source
//
// FixScope selects the fixer's write surface and git discipline, content-agnostic:
// the split is never about file type.
//
//   - FixScopeSource: the target is the repo's own files.
//     The fixer's write surface is the working tree.
//     It commits each finding's fix on its own once green and never pushes.
//     Green is a passing gate call.
//     When Geometry.GuardsAccepted is set, the call carries `--guards`, which also runs the repository's guard tests,
//     and names the changed Go packages as targets, or none when the fix changed code of another language too.
//     Otherwise the hub's gate refuses `--guards`, and the call names neither the flag nor a target.
//     A pass is not green for a changed file the call names as untested.
//     Such a file counts as tested when another passing call over the same tree tested it.
//     With `--guards`, it is not green either for a changed Go package that holds no test of any tier the call ran.
//     Each commit names its own paths, so an entry staged for another finding stays out of it.
//     The message format is "<module-or-target>: fix <finding-id> — <one-line what/why>".
//     Findings whose changes touch a file in common are fixed and committed together, the subject naming every id.
//   - FixScopeOverlay: the target is lym system state, such as plan, discussion and review artifacts,
//     reached through the _lym junction.
//     The fixer's write surface is Target.Paths plus the fixer-report, never the review file.
//     The round runs no git commands at all:
//     the Fabric Git Invariant reserves committing that class of file to the loop owner, never an agent.
//
// FixScope selects safety-critical behavior and gets no silent default.
//
// # Fabric-blindness
//
// burlerengine never imports the fabric module and never constructs a _lym/... path;
// the results return the review and fixer-report paths the caller supplied, resolved absolute.
// Committing them is the loop owner's job.
// The one exception is an agent's own code under FixScopeSource, an ordinary repo commit rather than a fabric operation.
//
// # Cluster fan-out (fork subagents)
//
// ClusterFan names a fan from the lenses.yaml library.
// The fan's entry count becomes the fork count, one fork per listed lens.
// An empty ClusterFan is a single-reviewer round.
//
// ClusterExclude drops lenses from the resolved fan.
// A trimmed round demands exactly the forks it named, so ErrClusterForksMissing stays fail-loud.
// A name not in the resolved fan is a no-op with a warning, since an operator may edit the fan between rounds.
// An exclusion that would empty the fan falls back to ClusterExcludeHeld.
// When that would empty it too, the whole fan runs: running more lenses costs tokens, never correctness.
//
// A cluster round runs as one shuttle session, the handler, in three phases:
// it explores the target;
// it spawns all N unnamed lens forks in one message while it reviews holistically;
// then waits inside `lym shuttle await-forks` and consolidates the forks' findings and its own into the one review file.
// Each fork's final message is saved verbatim as a lens report (twill-lens-report-spec).
// Every kept finding carries an `origin:` key, lens:<name> or handler.
// False positives go in a ## Rejected prose section, which never appears in the parsed findings.
// The consolidated review is accepted before the fix half spawns, so review-before-fix holds as in a solo round.
//
// Fork discipline is read-only evidence gathering:
// no write or edit tool call, and no change to the target;
// state changes only in a throwaway repository or a trial folder under `.scratch`, and no push to a remote;
// no touching the round's ReviewPath or FixerReportPath, and no nested Agent calls.
// An audit enforces it once the run reaches shuttleengine.OutcomeDone, rather than trusting the prompt.
// It fails loud: a fork transcript count other than the trimmed fan's lens count is ErrClusterForksMissing;
// that is never a degrade-to-solo.
// The audit's warnings on the forks that did run come back beside that error.
// Any fork with Agent calls, writes or a name is a hard error, and so is a changed target.
// A write that a guard refused as it happened is none.
// The handler may also start a fresh subagent, such as one for a lookup.
// Neither it nor what it spawns counts as a fork, and each may spawn, take a name and write outside the target.
// Its edit tool calls into the target are a hard error whenever it made them.
// Its shell commands are read for a push whenever they ran, like a fork's.
// A change such a command makes in the target counts only inside a span in which the forks ran:
// one made before, between or after those spans is not seen.
// A subagent whose kind is not recorded counts as a fork.
// The error of a review round and of a fixer's self-check alike ends with its way forward.
// The way forward says when the target did not change.
// It gives the command that removes a few new untracked files or nested repositories, when nothing else is held.
// A fork that ran clean but returned no report is a ReviewResult.ClusterWarnings entry and never fails the round.
//
// What a fork did to the target is judged by comparing the target, not by reading how its commands are written.
// The target is the repository, and its git state before and after the forks is compared:
// HEAD, index, working tree, local branches, tags and stash, and the branch's head on origin.
// For a review the end of the run stands in for a missing end of the forks, since the reviewer changes nothing either.
// An untracked file that came and went is a warning, whoever made it.
// Such a file is there neither before the first forks nor at the end of the run.
// HEAD, the index and every tracked file must also be at that end as they were before those forks.
// A change that is still there is a hard error, and so is an undone edit of a tracked file:
// a fork may have read or tested the changed file.
// `.scratch`, the round's own output files and the lens reports beside them are no part of the target.
// Changes that others make during the round do not count, such as a head of origin that took in the branch's own commits.
// Every worktree shares the branches, the tags and the stash.
// A change of one counts only when a fork's git command writes it.
// The command may name it as the ref it writes; a ref it only reads does not count.
// Run in the target, it may also write it through a variable.
// A push with an option such as --mirror writes it when the push reaches the target.
// It does so by a path, or from a clone of the target.
// A change of a checked-out branch counts only for a command run in the target.
// A change no command writes is a warning.
// It is nothing for a branch some worktree has checked out, which that worktree moves.
// A target or a point of it that could not be compared is a warning, never a halt.
//
// The error of a changed target names each fork or subagent and each of its commands that accounts for a change.
// It names the session's own commands the same way, whenever the session ran them.
// The warning about files that came and went does so too, and leaves out what a command only removes or moves away.
// A fork's command accounts for a changed file by the file's name, or by a git call that can change files.
// A redirect counts also inside quoted text, such as the code of a shell -c, a quoted substitution or an awk program.
// One whose & is quoted or escaped there, as in 2>\&1, makes a file named &1.
// It accounts for any other change by a git call that can make that kind of change.
// A command of the session accounts only for a changed file it can make by name.
// Its git call or its removal is named too, but may only have undone or followed what a fork did.
// For a ref and for the branch on origin, one command of each is named.
// It thus names a likely cause: another one's command may write a file of the same name.
// When nothing accounts for a change or a changed path, the message names it and every transcript.
//
// The comparison cannot see a push to a remote.
// The forks' Bash commands are therefore read for a push and for the files and shared refs they write.
// The session's own commands are read for the files and refs they write, and not for a push.
// A `git push` from a repository that is no throwaway one is a hard error, even when it was refused.
// The fork makes a throwaway repository with git init or git clone.
// A worktree that git worktree add made from such a repository is one too.
// A push whose repository the audit cannot place is a warning.
// Such a push stands behind a variable, a bare cd, --git-dir or --work-tree.
// So does one behind a cd inside or after parentheses.
// A push from a directory under `.scratch` where the fork made no repository is another.
// A push is also a warning when the audit cannot tell how the command runs it:
// behind a wrapper such as timeout, in a substitution or in the code a shell is given with -c.
// The same holds for a push in or after a here-document that may be shell code.
// A push from a throwaway repository that names a network address in the command itself is a warning.
// One to a remote's name passes.
// A here-document's body is data unless the command may run it as shell code.
//
// Forks run in the handler's own session under the handler's own model; there is no model-per-fork axis.
// Named forks silently lose their inherited context in Claude Code releases up to and including 2.1.206.
// Forks must therefore stay unnamed; fork subagents need Claude Code v2.1.117+.
// Cluster rounds get no automatic timeout scaling: a wider fan needs a longer RunOpts.Timeout from the caller.
// A slow host surfaces as shuttleengine.OutcomeTimeout, never as a fork-shortfall error.
//
// # What the halves return
//
// ReviewResult is an invariant contract regardless of what was reviewed.
// It carries a Verdict (VerdictApproved or VerdictBlocking), the parsed Findings and the Digest.
// The ids in a ParseReview result are unique and non-empty, so cross-round hydration can cite a finding unambiguously.
// Gate is the review-parse gate outcome passed through, nil when the reviewer never ran gated.
// SessionStates is the chair's session states on every ending, the audit error included.
// No decision reads the usage, timing or lens fields the results carry.
// A died or timeout outcome is a normal loop event with an empty Verdict; a caller branches on the result's Outcome.
//
// # The review-parse gate
//
// The entry re-prompts the reviewer in its own session while the round's review file does not parse.
// It lets the run through after its attempt budget, so a still-invalid file fails at the strict parse.
// The strict parse of the current round's review is ParseCurrentReview:
// ParseReview plus a non-empty `fix` on every finding,
// `verdict`, `findings` and `prior` as the frontmatter's only top-level keys,
// and one `### [SEVERITY]` prose block per finding, matching the frontmatter's count per severity.
// It refuses a heading that opens with a severity in any other form, naming the line,
// so a finding that stands only in the prose never reads as an approval.
// ParseReview tolerates a missing `fix`, so an older round's review still hydrates.
// `lym burler validate-review <review-file>` runs CheckReviewFile read-only as the gate's self-check.
//
// # The round checks
//
// A review after the first round answers the findings of the round before it.
// RoundContext holds those findings, each with the fixer's disposition, and the files the round's fixes changed.
// The review's `prior` list gives each earlier finding a status: resolved, open, outdated or withdrawn;
// a finding links the earlier one it carries forward with `carries`.
// CheckReviewRound judges the review against the context alone, so the package reads no format of its caller.
// RoundCheckGateEntry lets the round through on its cap.
// A review that passes on the cap keeps its out-of-bound findings, which the fixer works.
// A plan card file that an entry of RoundContext.AmendingTexts names is exempt from the changed-file rule.
// The entry names the file by one of its spellings, as a whole token.
// The spellings are the file's stem, the stem without its number's leading zeros, and the stem without its number.
// A spelling counts when it has 4 characters or more.
// RoundContext.HardenerRound, set for a hardener round, holds none of its findings to the BLOCKING or changed-file rules:
// the round drives behaviour, and a fault it drives sits where it lives, whatever the fixes changed.
package burlerengine
