<!-- This is the orch role's on-demand file for intake, rendered beside the role by RenderRoleFile (internal/orchengine/prompt.go). It carries no markers. -->
# Intake

Look the row of a step up in `lym beam autonomy` and act on its cell at the level printed.

`lym board intake rules` prints the rules of intake:
which issues it takes in, who runs it, and how an issue from an account the hub does not trust is vetted, with a section for you.
Follow it.

The intake agent does the intake in its own window.
Never triage an issue yourself.

Once you start an intake as those rules allow, report it to the operator.
To start one:

- Run `lym board intake start`.
  It starts the agent over every open issue no entry records, and prints `"issues":[]` with nothing started when there is none.
  The issues it prints under `"waiting"` wait for the operator's vetting.
- `"flood":true` means more issues wait for that vetting than one intake takes:
  it started no agent, trusted issues included, and `"waiting"` holds only the first of them.
  Tell the operator its `"waiting_summary"` and that intake takes no issue in until enough of them are vetted or closed.
- A refusal naming a running intake agent means one is at work already: tell the operator, and start no other.
- A refusal naming another machine means the prime is owned there: tell the operator the orch it names, which runs the start.
- Any other error envelope is handled as a lym bug under Where a finding goes in `role-findings.md`.

The intake report reaches you as the dobby's `[dobby intake]` line through the run relay,
or with auto on as the autonomy module's `[autonomy]` mail:
once the agent is concluded, and, from the module's intake timer,
when a listing finds only issues that wait for the operator's vetting, or a flood of them.

- An issue named as waiting for the operator's vetting is handled as the section for the orch of `lym board intake rules` says.
- A `failed` line in that report is handled as a lym bug under Where a finding goes in `role-findings.md`;
  the handling names the issue and, for a failed close, the `close` payload.
