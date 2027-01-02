// doc.go carries the package godoc for pattern:
// the active check, the directive roles, the inlined overview and the PATTERN format.

// Package pattern answers one question for every code-touching lym agent:
// is PATTERN active in this worktree, and what should the agent be told?
// It returns the role-appropriate directive text for that agent's prompt.
// The text is read from a stencil file and, for every role but the judge and the fixer, carries the PATTERN overview.
//
// # The active check
//
// PATTERN lives at a worktree's anchor, beside everything else lym keeps in the worktree:
// `PATTERN.md` is the overview, and background files sit under `pattern/` beside it.
// A repository that kept PATTERN in its worktree root is read there until it moves PATTERN to the anchor:
// the overview at the anchor is read first, then the one at the root.
// Every read of PATTERN, from the working tree or from a commit, takes both paths and keeps that order.
// PATTERN is active when the overview read holds anything but whitespace.
// An absent file, a directory in its place and a whitespace-only file are all inactive.
// Any other content, however malformed, is active and inlined verbatim: the committed form's format is not checked.
//
// # The local form
//
// A repository can keep its rules out of git instead, in files rendered at the anchor and git-excluded.
// `PATTERN.local.md` is an overview of entry lines like the committed one's,
// and `pattern.local/<the entry's own name>.md` beside it holds an entry's background, which the entry's link names.
// The overview is read at the anchor alone.
// An earlier render left each background in `PATTERN.local.md` itself, under a heading of its ID.
// Until the next render gives such a worktree the files, a read of the overview leaves those backgrounds out.
// The relative links of a local entry's text resolve from the anchor;
// its rendered background file holds them as they resolve from there.
// When both forms are there, both are read, the committed overview first.
// An ID both hold is read from the committed form, since that text travels, is reviewed and reverts with the code.
// The growth checks of the overview read the committed form alone, since a branch never holds the local one.
// ParseLocalEntry and RenderLocal hold the local form's shape, and CommittedEntries turns the committed form into it.
//
// # Why the roles differ
//
// Directive's Role parameter selects the directive-text variant worded for what that agent shape does.
// No role is for the fix half of the burler review.
// RoleJudge is worded for weighing findings the review already made,
// because the judge never opens the artifacts and must not downgrade a finding that cites an entry.
// RoleFixer is worded for a cold gate fixer, which fixes the failures a gate reports.
//
// # Why the overview is inlined and the background files are not
//
// A role that edits, reviews or designs has a directive stencil that carries the required `{{.pattern_overview}}` marker.
// Directive fills that marker with the overview.
// The judge's and the fixer's stencils carry none and point at `PATTERN.md` instead.
// The judge reads that file only to weigh an entry a finding cites;
// a fixer reads it only when a fix goes beyond the lines a failure names.
// Every directive stencil carries one optional `{{.pattern_changes}}` marker.
// Directive fills it with the task's declared changes.
// An entry listed with a new text is followed and judged by it, never by the overview's current text.
// One listed as `background` keeps its rule and is read with its background edited.
// Inlining the overview guarantees every agent that acts on the code sees the rules.
// It also keeps the prompt prefix cache-stable.
// The background files stay fixed relative `pattern/` and `pattern.local/` pointers in the stencil's own body.
// Sessions run at the anchor, so each pointer resolves beside an overview there.
// An interpolated absolute path would vary per worktree and defeat equality checks across worktrees.
//
// # The bar for a new entry
//
// A new entry must earn its place, and one stencil states the bar it passes.
// The designer's and the implementer's stencils point at its deployed file.
// Only a session that adds an entry then reads it.
// Directive fills their required `{{.stencils_dir}}` marker with the stencils directory every worktree of a hub shares.
//
// # The PATTERN format
//
// Another repository starts a PATTERN by writing `PATTERN.md` at its anchor; there is no init verb.
// The overview is a thin list of entry lines, grouped under `##` topic headings.
// An entry line is one line:
//
//   - `PATTERN-<name>` — <when it applies>: <what it requires>. (test) — [background](pattern/PATTERN-<name>.md)
//
// The name matches `PATTERN-[a-z0-9-]+` and is unique in the overview.
// `(test)` marks a rule a test enforces, and is left out for a rule held by review alone.
// On a cluster entry it means at least one member rule is test-enforced,
// and the cluster's background file marks each member rule that is review-only.
// The background link is optional.
// When present it points at `pattern/<the entry's own name>.md`, and that file exists.
// Every file under `pattern/` is named by exactly one entry.
//
// A background file holds the rule, when it applies, its exceptions and its bounds.
// It gives the reason where the rule does not show it.
// It names the test or lint that enforces the rule, or says that review alone holds it.
// How a mechanism works, and a list the code already holds, belong in the code and its documentation.
//
// Review holds the shape of a committed PATTERN.
// ParseLocalEntry refuses a local entry of another shape, or one whose rule text is over MaxEntryTextChars.
// MaxOverviewBytes is the hard cap on an overview, and no check caps a background.
// Headroom binds a branch's own growth to the HeadroomBytes line.
// The size a merge of the parent left is not the branch's own growth, so it answers only to the cap.
// PATTERN text states rules for the code only:
// it never says how an agent, a run, a stencil or a workflow uses it.
package pattern
