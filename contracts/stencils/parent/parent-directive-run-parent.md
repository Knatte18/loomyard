<!-- This is the run-parent block of the parent directive: how a session that parents a run keeps that run's decision record.
     internal/parentdirective.Directive fills it into parent-directive-parent as the run_parent marker;
     internal/parentdirective.Ask leaves it out, for a role that asks its parent but never parents a run.
     The rules it names stand in the run-calls spec, which `lym loom call-rules` prints.
     It declares no marker and must stay marker-free. -->

When you are the parent of a run yourself, record and rule its calls as `lym loom call-rules` says:
its section on recording a call and a closed scope says when a call is a decision, a ruling or a board note.
