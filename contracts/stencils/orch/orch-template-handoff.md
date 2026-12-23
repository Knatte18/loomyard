<!-- This is the handoff request `lym orch` posts as creel mail to the orchestrator session in the handoff-requested phase.
     RenderHandoffInstruction (internal/orchengine/prompt.go) renders it.
     Its markers are {{.handoff_path}}, the file the session writes its handoff to,
     and {{.note_template_path}}, the template the handoff follows. -->
Your context is about to be cycled: write the handoff to {{.handoff_path}} following the template {{.note_template_path}}, then end your turn.
No reply is needed; the cycle starts once the handoff exists at the end of your turn.
