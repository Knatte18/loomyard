// Package burlerengine runs the two halves of one review+fix round over an artifact:
// a review half that returns a verdict and a fix half that repairs the findings.
// Each half is a fresh session, the chair of its own one-seat table on the seats engine (internal/seatengine).
// Each half is its own shuttle run, and neither waits on, messages or knows of the other.
//
// A burler half runs once and exits.
// It knows nothing about round loops, caps, convergence, or progress across rounds; its caller composes those.
// The dependency runs one way, caller -> burler -> shuttle.
//
// Told-geometry tier: burlerengine is a producer.
// It is told the absolute paths it operates on through its Geometry struct (WorktreeRoot, AnchorPath).
// It derives none of its own and requires none of the three resolution tiers, so it runs outside a git repository.
// internal/hubgeom (hub mode) and internal/standalonegeom (told mode) are Geometry's only constructors.
// This is a review obligation, not machine-enforced: no import-allowlist test polices the absence of internal/lymcwd.
// See PATTERN-cwd-resolution.
//
// # Skills and the parent directive
//
// Both seats load the skills agents.yaml lists for role `burler`.
// A half whose `Profile.LanguageSkills` marks a code round also loads the language skills told to `New`.
// The chair's parent directive names Geometry.ParentName.
// hubgeom.BurlerGeometry fills it from the worktree's origin record.
// Standalone geometry leaves it empty, which renders the no-parent variant.
//
// # The review half
//
// Engine.Review runs one fresh reviewer session.
// The reviewer explores the target, judges it against the fasit and writes the review file;
// its write surface is the review file alone, in every fix scope.
// Its gate is the review-parse entry (ReviewGateEntry), then the round-check entry (RoundCheckGateEntry).
// A done reviewer's end is accepted by `acceptReview`:
// the cluster audit for a fanned round, then ParseCurrentReview on the review file.
// ReviewResult carries the verdict, the findings and the Digest, the hex SHA-256 of the accepted bytes.
// An unparseable review after the gate's budget is the strict-parse error, never a gate-failed outcome.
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
// ProbeReview and ResumeReview build the same table from the same RunOpts,
// so the caller passes the recorded token and assistant.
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
// Every move takes the record's one lock, so an answer and a timeout never both land.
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
// HandedToParent reads those from a report, and the caller routes them as it routes decision-class findings.
// A ruling that reaches the fixer makes the ruled finding its work, and the fixer-report records it under Rulings.
// A held finding the parent ruled in scope is marked PriorFinding.InScope.
// The next round's review carries it outside class decision, so that round's fixer takes it.
// The round check refuses a carry that keeps class decision.
// RoundContext.Rulings lists the rulings recorded since the round before started.
// The prior-findings block then tells the review that a ruling bearing on a finding narrows it.
// It also tells the review to check the ruling's premise against the code first.
// A held finding not ruled in scope keeps the held rule.
//
// The fixer-report opens with `---`-delimited YAML frontmatter over its prose.
// `dispositions` holds one entry per finding the fixer owns:
// fixed, fixed-differently, disputed, deferred, ruling or to-parent.
// ParseFixerReport is the sole parser of that frontmatter and refuses any top-level key but `dispositions` and `spawned`.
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
// Profile.FixFan names a fan from the lenses.yaml library; an unknown fan fails the half before any spawn.
// With a fan, the fixer spawns one read-only fork per lens over its change set before it writes the fixer-report.
// It records the judged result in a `## Self-check` section.
// A done twill fixer is audited by `auditFixRound` before its gate is looked at.
// A fork that wrote, ran a mutating git command, called the Agent tool or was spawned with a name is a hard error,
// whether or not the gate passed.
// Its way forward says when the audit found no target change:
// no write or edit call, and no state-changing git command outside a repository a fork created.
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
// They are read at call time via stencilstore.Read from the hub's stencils directory (fabriclayout.StencilsDir).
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
// The seats engine stops every seat before it returns, including a timed-out or errored one.
// A seat that cannot be stopped is seatengine.ErrSeatNotStopped, returned wrapped in ErrHalfNotStopped beside it.
// The seat is never retried or archived over.
// The message ends with the way forward: run "lym reed remove <guid>", then re-step the row.
//
// # Resuming a half
//
// A caller that finds a previous session's half on disk asks ProbeReview or ProbeFix what became of it.
// A probe does not wait on the half.
// A half is live when the shuttle holds a run for its seat, even when its output file is on disk.
// It is done when it has no live run and its output file is present, and gone otherwise.
// A caller stops a live half by the LiveHalf Handle's strand guid.
// ResumeReview and ResumeFix attach to a live half; they start nothing, and the resumed half ends as a fresh one does.
// A LiveHalf that is not live, or did not come from the half's probe, is refused.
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
// An empty Fasit degenerates the round to a pure internal-consistency check, which validateReview rejects.
// RunOpts holds run-tuning that a caller resolves from config and may vary per invocation.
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
//     and names the changed Go packages as targets.
//     Otherwise the hub's gate refuses `--guards`, and the call names neither the flag nor a target.
//     Each commit names its own paths, so an entry staged for another finding stays out of it.
//     The message format is "<module-or-target>: fix <finding-id> — <one-line what/why>".
//     Findings whose changes touch a file in common are fixed and committed together, the subject naming every id.
//   - FixScopeOverlay: the target is lym system state, such as plan, discussion and review artifacts,
//     reached through the _lym junction.
//     The fixer's write surface is Target.Paths plus the fixer-report, never the review file.
//     The round runs no git commands at all:
//     the Fabric Git Invariant reserves committing that class of file to the loop owner, never an agent.
//
// Any other FixScope value, including empty, is a validation error:
// the field selects safety-critical behavior and gets no silent default.
//
// # Fabric-blindness
//
// burlerengine never imports the fabric module and never constructs a _lym/... path;
// the results return the review and fixer-report paths the caller supplied, resolved absolute.
// Committing them is the loop owner's job, via the fabric engine in-process.
// See PATTERN-fabric-boundary.
// The one exception is an agent's own code under FixScopeSource, an ordinary repo commit rather than a fabric operation.
//
// # Cluster fan-out (fork subagents)
//
// ClusterFan names a fan from the lenses.yaml library, owned by the lenses package.
// The fan's entry count becomes the fork count, one fork per listed lens.
// An empty ClusterFan is a single-reviewer round; a fan longer than lenses.MaxFanLenses entries fails validation.
//
// ClusterExclude drops lenses from the resolved fan.
// The survivors are what prompt composition and the audit's exact-N fork check both read,
// so a trimmed round demands exactly the forks it named and ErrClusterForksMissing stays fail-loud.
// ClusterExclude or ClusterExcludeHeld with an empty ClusterFan is a validation error, a Go caller's mistake.
// A name not in the resolved fan is a no-op with a warning, since an operator may edit the fan between rounds.
// An exclusion that would empty the fan falls back to ClusterExcludeHeld.
// When that would empty it too, the whole fan runs: running more lenses costs tokens, never correctness.
//
// A cluster round runs as one shuttle session, the handler, in three phases:
// it explores the target;
// it spawns all N unnamed lens forks in one message while it reviews holistically;
// then waits inside `lym shuttle await-forks` and consolidates the forks' findings and its own into the one review file.
// Each fork's final message is saved verbatim as a lens report (internal/lensreport, twill-lens-report-spec).
// Every kept finding carries an `origin:` key, lens:<name> or handler.
// False positives go in a ## Rejected prose section, which never appears in the parsed findings.
// The consolidated review is accepted before the fix half spawns, so review-before-fix holds as in a solo round.
//
// Fork discipline is read-only evidence gathering:
// no write or edit tool call, and no write to a file outside a repository the fork created;
// no git command that may change a repository the fork did not create;
// no touching the round's ReviewPath or FixerReportPath, and no nested Agent calls.
// `auditClusterRound` enforces it once the run reaches shuttleengine.OutcomeDone, rather than trusting the prompt.
// It fails loud: a fork transcript count other than len(clusterLenses) is ErrClusterForksMissing;
// that is never a degrade-to-solo.
// Any fork with Agent calls, writes, a git-mutating Bash command or a name is a hard error.
// A git-mutating command's error names the rule it broke, such as a push after ln.
// A command counted for running outside every repository the fork created also names the directory it ran in.
// For a directory the audit cannot resolve, it says why.
// The error of a review round and of a fixer's self-check alike ends with its way forward.
// The way forward says when the audit found no change to the target.
// A fork that ran clean but returned no report is a ReviewResult.ClusterWarnings entry and never fails the round.
//
// A Bash command is git-mutating when the subcommand word of one of its git invocations mutates.
// A mutating verb named as an argument passes, and so does a -h or --help request.
// A here-document's body is data, not read for git invocations.
// Every body of a command is read for them in three cases.
// First, the command may run shell code outside the bodies.
// It may when a word names a shell-code runner, bare or behind a path, or when output goes to a >( ) process.
// It may when sudo or doas starts a shell with -s or -i.
// It may when a command name, or any word behind a wrapper such as env, holds a $ or backquote the audit cannot read.
// Second, a body with an unquoted delimiter holds a $( or a backquote.
// Third, a body has no line equal to its delimiter, or has a line that opens with the delimiter and a ).
// A shell-code runner is a command such as a shell, eval, source, . or ssh, which may run what it reads.
// A `git tag` that names no tag or runs in list mode passes too.
// A tag-writing option or an unparsed short-option cluster, such as -ln, keeps it mutating.
// So does a word the shell may split, unless a list-mode option stands before it or in it.
// So do read-only `git branch` forms.
// A mutating invocation also passes inside a repository the fork created by git init, git clone or git worktree add.
// So a fork may experiment on a throwaway repository under `.scratch`.
// A directory may name a shell variable that the same command set earlier in a segment of NAME=value words.
// That segment must be one the shell surely runs and keeps.
// It follows the start, a ; or a newline, and ends at a ;, a newline, a && or a || or at the end.
// It stands outside parentheses, backquotes and backgrounded lists.
// It also stands ahead of any compound command, here-document or new IFS value.
// A later word that is the variable's name alone or starts with NAME= forgets it.
// So `d=.scratch/x; git init $d; git -C $d commit` passes.
// --git-dir, --work-tree and an unresolvable directory never pass that way.
// Under --git-dir alone git takes the directory it runs in as the working tree.
// Under --work-tree alone it finds the repository from that directory but works on the files of the named tree.
// So the audit never places such a call, and its error names git -C as the form that passes.
// A variable set any other way is unresolvable: in another command, by a loop or read, or from a command substitution.
// So is a value built from a variable the command never set.
// The same holds for an unquoted reference to a value holding whitespace or a glob character.
// A `git push` passes when its destination leads into such a repository:
// a remote that git remote add, git remote set-url or git clone pointed into one, or a path into one.
// A push with no destination never passes, and neither does one under --git-dir or --work-tree.
// Nor does one after a config key that may redirect it.
// Such a key starts with remote., url., branch., include. or includeif.
// A remote's fetch or push key and a branch's remote, pushremote or merge key are not such keys.
// They pick refs, or the upstream of a push with no destination.
// A section rename or removal that names them makes them count.
// A key still holding a $ or a backquote after the audit's variable expansion counts too, since it may name any key.
// So does such a text the shell may split into more words, a key among them, wherever it stands in:
// a git config option or option value, a word before the subcommand, or a git clone -c or --config setting.
// A double-quoted value stays one word, a list such as "$@" apart, and a backquote counts as splitting.
// Nor does a push after any ln, since the link may lead out.
// Nor does a push after a git remote change under --git-dir or --work-tree, or after a bare cd or cd -.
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
// ParseReview enforces unique, non-empty ids fail-loud, so cross-round hydration can cite a finding unambiguously.
// Gate is the review-parse gate outcome passed through, nil when the reviewer never ran gated.
// SessionStates is the chair's session states on every ending, the audit error included.
// No decision reads the usage, timing or lens fields the results carry.
// A died or timeout outcome is a normal loop event with an empty Verdict; a caller branches on the result's Outcome.
//
// # The review-parse gate
//
// The entry re-prompts the reviewer in its own session while the round's review file does not parse.
// It lets the run through after its attempt budget, so a still-invalid file fails at the strict parse in acceptReview.
// Both reach ParseCurrentReview, the strict parse of the current round's review:
// ParseReview plus a non-empty `fix` on every finding,
// `verdict`, `findings` and `prior` as the frontmatter's only top-level keys,
// and one `### [SEVERITY]` prose block per finding, matching the frontmatter's count per severity.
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
// Profile.HaltReason adds a halt-reason block to the review prompt.
// RoundContext.HaltReason lets the finding it asks for sit outside the changed files.
// That finding is tagged `origin: webster` (WebsterOrigin), and it must still be BLOCKING in an incremental round.
// RoundContext.HardenerRound, set for a hardener round, holds none of its findings to the BLOCKING or changed-file rules:
// the round drives behaviour, and a fault it drives sits where it lives, whatever the fixes changed.
package burlerengine
