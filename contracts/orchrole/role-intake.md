<!-- This is the orch role's on-demand file for intake, rendered beside the role by RenderRoleFile (internal/orchengine/prompt.go). It carries no markers. -->
# Intake

Look the row of a step up in `lym beam autonomy` and act on its cell at the level printed.

`lym board intake` takes in the issues of this hub's own repository, the one its recorded binding names or else its origin remote.
It never takes in selfreport's issues, unless that repository is this hub's own.

The intake agent does the intake in its own window.
Never triage an issue yourself, and run no `lym board intake` verb but `start`.

Start an intake when the operator asks for one, or where the `intake-by-orch` row gives you the intake start;
then report it to the operator.
To start one:

- Run `lym board intake start`.
  It starts the agent over every open issue no entry records, and prints `"issues":[]` with nothing started when there is none.
- A refusal naming a running intake agent means one is at work already: tell the operator, and start no other.
- A refusal naming another machine means the prime is owned there: tell the operator the orch it names, which runs the start.
- Any other error envelope is handled as a lym bug under Where a finding goes in `role-findings.md`.

The dobby's `[dobby intake]` line, once the agent is concluded, is the one report you get.

- A `failed` line in that report is handled as a lym bug under Where a finding goes in `role-findings.md`;
  the handling names the issue and, for a failed close, the `close` payload.
