<!-- This is the refusal `lym orch` posts as creel mail when the orchestrator session answers `defer` to a handoff request that cannot be declined.
     RenderDeferRefusal (internal/orchengine/prompt.go) renders it.
     Its markers are {{.handoff_path}}, the file the session writes its handoff to,
     and {{.note_template_path}}, the template the handoff follows. -->
Your `defer` was refused: this context cycle cannot be declined, and it is still waiting for your handoff.
Write the handoff to {{.handoff_path}} following the template {{.note_template_path}}, naming any work still in flight, then end your turn.
If the handoff is already written, end your turn; no reply is needed.
