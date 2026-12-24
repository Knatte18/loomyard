# PATTERN-refusal-way-forward

The entry binds weaver, shed and loom: the `internal/weaver*`, `internal/shed*` and `internal/loom*` packages.
Another module joins by a change to this entry.

- Every refusal reachable through a bound module's verbs names its way forward in a trailing `way forward:` clause.
  `contracts/specs/refusal-spec.md` defines that clause.
- A guard in a bound module that does not protect correctness warns and records rather than halts.
- A test that reaches a refusal asserts its message, way forward included.
  Which refusals get a test follows [PATTERN-test-speed](PATTERN-test-speed.md#test-economy).
- The message is the record: no table lists the refusals.
- Enforcement is review discipline; there is no scan.

## No denied recovery

A way forward is performed by the agent that receives the refusal, and that agent's settings deny some commands.
A refusal, stencil, spec or skill that offers one of them as a step strands the agent:
it either breaks its settings or stops.
When a recovery needs a denied step, lym performs it behind a guarded verb and the text names that verb.
An example is `lym weaver reset`.

- The closed list of denied forms:
  `git reset --hard`, `git push` with any flags, `rm -rf`, `python` and `python3`;
  `systemctl sleep`, `systemctl hibernate` and `systemctl suspend`;
  `systemctl hybrid-sleep` and `systemctl suspend-then-hibernate`.
  `internal/shellguard`'s table owns lym's own denies, and the operator's permission set owns the rest;
  the list in `cmd/lym/norecoverydeny_test.go` reads the table's forms and lists the operator's.
- The raw `go` deny in `shellguard`'s table is pattern-shaped and stays outside this closed list and its token scan.
  Specs legitimately describe the plan verify commands Go runs.
  No refusal, stencil or spec names a raw module-wide `go` run as a way forward; the way forward is `lym gate test`.
  The raw `go` deny also refuses a command naming the slot, strand or prebuilt-binary variable,
  so no refusal, stencil or spec may spell one.
- The computed-path `rm` deny, the `systemctl` sleep verbs behind flag words and the `tmux` and `script` deny are pattern-shaped.
  They stay outside the closed list and its token scan.
- A form matches only as a whole command token sequence, so `git reset --keep` is not `git reset --hard`.
- The scanned surface covers `contracts/specs/`, `contracts/stencils/` and `plugins/ly/skills/`.
  It also covers the string literals of the non-test Go files of the bound modules.
  `pattern/` itself is unscanned, because these background files name the denied forms to explain the rule.
  Test files are unscanned too, since they plant the forms on purpose.
- The one exemption marker is `never ` directly before the form, case-insensitive, with an optional backtick between:
  it marks the form as forbidden.
  The marker covers the form only as the direct object of "never", a prohibition;
  a denied form offered later in the same sentence, or preceded by anything else, still fails.
- A fabric, batten or runpusher way forward may name a raw `git push` where no lym verb does the step.
  A module that passes such a text on, as loom's landing halt does, keeps the clause with it.
  It then puts `fabriclayout.RawPushOwner` right after the command, which says the step is the orch's or the operator's.
  This is review discipline, since the scan does not reach those modules.
- `git reset --keep <sha>`, `git checkout <head> -- <path>` and a plain `rm <path>` are not denied and stay valid steps.
- The scan reports each hit with file and line, and a self-test plants the shapes above to pin it.
