# Verdict: raddle-proposal-checks

The blind review's verdict as it wrote it.
X is the lean arras result and Y the darn result, both on base `f18ec1b47`.
Line numbers are in the new file of each diff.

## Scores

| criterion | X | Y |
|---|---|---|
| Meets the task | 8 | 7 |
| Correctness | 7 | 6 |
| Tests | 8 | 6 |
| Fit | 7 | 7 |
| total | 30 | 26 |

## Defects X

- LOW | internal/raddleparser/check.go:488 | `depends-landed` now also fires on a `board_checked` entry gone from the board; the base rule passed such an entry as landed, and the existing test row `DependsOnCheckedEntryGoneFromTheBoardPasses` is flipped to a refusal, so a prune between propose and approve now fails approval.
- LOW | internal/raddleparser/check.go:692 | `cost-line-size` runs at Raddle-File's filing check too, so a proposal approved before this change, without a `<N> changed lines` figure, can no longer file.
- LOW | internal/raddleparser/check.go:706 | The `darn-too-large` detail drops the "then run lym loom raddle-propose again" clause that every other way forward in the file carries.
- LOW | internal/loomcli/raddlecontext.go:161 | A stored proposal that no longer parses is silently dropped (`proposal, _ = raddleparser.Parse(data)`), with no log, so `depends-missing` goes blind to that split without a trace.
- LOW | internal/loomcli/raddlecontext.go:186 | `inFlightRuns` discards `readPeerLine`'s `Unreadable`, so a run in flight whose changes cannot be read, such as one on another machine, drops out of `depends-missing` silently.
- LOW | internal/boardengine/doc.go:36 | The merge rule over filed parts is documented inside the Membership paragraph about projects rather than beside the raddle store section it depends on.
- LOW | internal/boardengine/merge.go:89 | The refusal text chains two colons ("...record: plan-b hold them: fold...") and reads poorly; "hold" also disagrees with a single slug.
- LOW | internal/boardengine/merge_test.go:22 | One sequential scenario only: no case for another filed part still holding the id, a sibling removed in the same merge, a done part's exemption, or an entry no Sketch filed.

## Defects Y

- MEDIUM | internal/raddleparser/check.go:496 | `missingEdges` has no `Filing` guard, and `raddleBoardContext` builds claims from git reads at filing (internal/loomcli/raddlecontext.go:112). A run that starts after approval and touches a part's package therefore blocks Raddle-File. This contradicts the rationale Y gives for skipping `depends-landed` at filing.
- MEDIUM | internal/raddleparser/check.go:688 | `cost-line-sum` fires only when the cost line states some count (`len(stated) > 0`), and neither the spec nor the stencil requires one, so a writer passes by stating no count at all.
- LOW | internal/raddleparser/check.go:141 | `lineCountPattern` counts any `N lines` phrase, such as a cut threshold or a test-line aside, as a stated count. A cost line that mentions only such a figure is refused, and `\d[\d,]*` accepts malformed groupings such as `1,50`.
- LOW | internal/boardengine/raddlemerge.go:28 | A removed part that is done is not exempt, so merging away a landed part whose decisions are built is refused unless another record holds its ids.
- LOW | internal/raddleparser/check.go:480 | The details of `depends-landed` (480), `depends-missing` (514) and `cost-line-sum` (689) drop the "then run lym loom raddle-propose again" clause the file's other ways forward carry.
- LOW | internal/raddleparser/doc.go:17 | The package doc gains only the `depends-missing` rule; the cut-bullet, `depends-landed`, `cost-line-sum` and `darn-too-large` refusals go unmentioned.
- LOW | internal/boardcli/cli.go:1179 | The help text breaks a sentence mid-phrase at a fixed column ("left in no / surviving record").
- LOW | internal/loomcli/raddlecontext_integration_test.go:96 | The integration test covers only the stored-proposal claim. The run-in-flight claim, built from `readPeerLine`'s changed paths, is untested at any level that reads git.
- LOW | internal/boardengine/raddlemerge_test.go:47 | The refusal rows assert only the substring `--record-file`, not the lost decision id, so a refusal that names the wrong ids passes.

## Preference

X, clearly.
Both cover the seven checks with the same shape: `edges_left_out` as the waiver, a record-bullet cut check and a store-backed merge refusal, with `slug-invalid` already present at base.
X keeps the edge checks out of the filing run and skips the git reads there. It requires every cost line to state its sum, and it tests the run-in-flight path end to end against a real pair.
Y refuses filing when a run starts after approval. Its cost-line check passes a line that states no count, and its run-in-flight path and refusal texts are less tested.
