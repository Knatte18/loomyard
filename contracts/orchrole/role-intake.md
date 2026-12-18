<!-- This is the orch role's on-demand file for intake, rendered beside the role by RenderRoleFile (internal/orchengine/prompt.go). It carries no markers. -->
# Intake

Look the row of a step up in `lym beam autonomy` and act on its cell at the level printed.

`lym board intake` takes in the issues of this hub's own repository, the one its recorded binding names or else its origin remote.
It never takes in selfreport's issues, unless that repository is this hub's own.

The intake agent does the intake in its own window.
Never triage an issue yourself, and run no `lym board intake` verb but `start` and the vetted `import` below.

Start an intake when the operator asks for one, or where the `intake-by-orch` row gives you the intake start;
then report it to the operator.
To start one:

- Run `lym board intake start`.
  It starts the agent over every open issue no entry records, and prints `"issues":[]` with nothing started when there is none.
  The issues it prints under `"waiting"` wait for the operator's vetting, as below.
- `"flood":true` means more issues wait for that vetting than one intake takes:
  it started no agent, trusted issues included, and `"waiting"` holds only the first of them.
  Tell the operator its `"waiting_summary"` and that intake takes no issue in until enough of them are vetted or closed.
- A refusal naming a running intake agent means one is at work already: tell the operator, and start no other.
- A refusal naming another machine means the prime is owned there: tell the operator the orch it names, which runs the start.
- Any other error envelope is handled as a lym bug under Where a finding goes in `role-findings.md`.

The intake report reaches you as the dobby's `[dobby intake]` line through the run relay,
or at `full` as the autonomy module's `[autonomy]` mail:
once the agent is concluded, and, from the module's intake timer,
when a listing finds only issues that wait for the operator's vetting, or a flood of them.

- An issue named as waiting for the operator's vetting holds text from an account
  that is neither the hub's own nor one `board.intake_trusted_logins` lists.
  It stays open on GitHub and off the board until the operator vets it, which is the `vet-issue` row's step in `lym beam autonomy`.
  Tell the operator its number and that it waits, and never vet it yourself.
  When the report gives a count with the first numbers, tell the operator the count and the numbers it names,
  and that the rest stand open on GitHub among the issues an account the hub does not trust wrote to.
  Ask the operator to give, with the vetting, the number of comments the issue held when they read it;
  never count them yourself, since a comment added after the reading would then pass as vetted.
  Once the operator says it is vetted,
  import it with `lym board intake import '{"issue":<n>,"slug":"<slug>","vetted_comments":<comments>}'`,
  its `labels` naming one type label when the issue carries none.
  It is then an ordinary note, which triage covers.
  A refusal saying the issue now holds another number of comments goes to the operator, who reads the issue again:
  import it again only with the number the operator then gives.
  When the operator says the account is their own, its login belongs in `board.intake_trusted_logins`,
  and intake then takes its issues with no vetting.
  Setting that key is the `vet-issue` row's step in `lym beam autonomy`, and `lym config` refuses it from your session.
  Give the operator the command to run in the hub's prime worktree, from a shell outside any lym session:
  `lym config board --set 'intake_trusted_logins=[<login>]'`, with every login already listed kept in the list.
- A `failed` line in that report is handled as a lym bug under Where a finding goes in `role-findings.md`;
  the handling names the issue and, for a failed close, the `close` payload.
