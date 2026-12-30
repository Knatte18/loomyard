# PATTERN-refusal-way-forward

The entry binds weaver, shed and loom: the `internal/weaver*`, `internal/shed*` and `internal/loom*` packages.
Another module joins by a change to this entry.

- Every refusal reachable through a bound module's verbs names its way forward in a trailing `way forward:` clause,
  as `contracts/specs/refusal-spec.md` defines it.
- A guard in a bound module that does not protect correctness warns and records rather than halts.
- A test that reaches a refusal asserts its message, way forward included.
  Which refusals get a test follows [PATTERN-test-speed](PATTERN-test-speed.md#test-economy).
- The message is the record: no table lists the refusals.
- Review alone holds these rules; no scan does.

## No denied recovery

The agent that receives a refusal performs its way forward, and its settings deny some commands.
A refusal, stencil, spec or skill never offers a denied command as a step.
When a recovery needs one, lym performs it behind a guarded verb, such as `lym weaver reset`,
and the text names that verb.

- The closed list of denied forms is `deniedRecoveryForms` in `cmd/lym/norecoverydeny_test.go`:
  the forms of `internal/shellguard`'s table, plus the denies the operator's permission set owns.
- Some denies are pattern-shaped and stay outside the closed list and its token scan:
  the `raw-go` row, the computed-path `rm` deny, the `systemctl` sleep verbs behind flag words
  and the `tmux` and `script` deny.
- An operator's permission rule such as `Bash(rm -rf /*)` denies `rm -rf` on every absolute path,
  so a text that offers the removal of a folder names a literal path relative to the working directory.
- No refusal, stencil or spec names a raw module-wide `go` run as a way forward; the way forward is `lym gate test`.
  A spec may still describe the plan verify commands Go runs.
- The raw `go` deny also refuses a command naming the slot, strand, prebuilt-binary or own-call variable,
  so no refusal, stencil or spec may spell one.
- A fabric, batten or runpusher way forward may name `lym fabric git-push` where no other lym verb does the step,
  and never a raw `git push`.
  `fabriclayout.HandPush` words the command with the clause that says the step is the orch's or the operator's,
  and a module that passes such a text on, as loom's landing halt does, keeps the clause with it.
  Review holds this, since the scan does not reach those modules.
- `git reset --keep <sha>`, `git checkout <head> -- <path>` and a plain `rm <path>` are not denied and stay valid steps.

The test enforces this over `contracts/specs/`, `contracts/stencils/`, `plugins/ly/skills/`
and the string literals of the bound modules' non-test Go files.
`pattern/` is unscanned, since these background files name the denied forms,
and so are test files, which plant them on purpose.
A form matches only as a whole command token sequence.
The one exemption is `never ` directly before the form, case-insensitive, with an optional backtick between:
it marks the form as the direct object of a prohibition.
A denied form offered later in the same sentence, or preceded by anything else, still fails.
