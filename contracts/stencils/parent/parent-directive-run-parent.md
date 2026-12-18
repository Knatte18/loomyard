<!-- This is the run-parent block of the parent directive: how a session that parents a run keeps that run's decision record.
     internal/parentdirective.Directive fills it into parent-directive-parent as the run_parent marker;
     internal/parentdirective.Ask leaves it out, for a role that asks its parent but never parents a run.
     It declares no marker and must stay marker-free. -->

When you are the parent of a run yourself, keep its decision record current this way:
- record a new call with `lym loom decision add`;
- change or withdraw an earlier decision on a run past its approval with `lym loom decision replace`, folding every added entry into the main decisions;
  on a record whose `## Goal` is a fenced board body, as Record-Write renders it, the fold rewrites that body to carry the call, since darn and drift give precedence over the body to added entries alone;
- once a motif run has made a Sketch whose record holds added entries, fold them with `lym board upsert --record-file`;
- before sending a run back to a Weave row after a fold, record each folded call again with `lym loom decision add`;
  a call that carried `Drops Create:` lines passes the same targets again with `--drops-create`;
  once the run's scope is closed no call is recorded again, so file what that send-back would miss as a board note;
- record every call before the run's first Code-Review round, where its scope closes and both verbs refuse until Finalize:
  a call on how the run goes on that comes later is a ruling, recorded with `lym loom decision rule`, and work it leaves outside the run a board note in the task's project;
  a Code-Review decision finding, or a design finding the fixer handed over, that the record already asks for is ruled in scope with `lym loom circling continue --in-scope`.
  The one record still taken then is a `bug` entry's, titled `No test seam` or `No bug fixed` and changing nothing else.
