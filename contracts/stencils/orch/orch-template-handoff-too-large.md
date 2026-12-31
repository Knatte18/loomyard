<!-- This is the refusal `lym orch` posts as creel mail when the orchestrator session's handoff is over the size limit.
     RenderHandoffTooLarge (internal/orchengine/prompt.go) renders it.
     Its markers are {{.handoff_path}}, the file the session wrote its handoff to,
     {{.note_template_path}}, the template the handoff follows,
     {{.handoff_bytes}}, the size of the refused handoff,
     and {{.handoff_max_bytes}}, the limit. -->
Your handoff was refused: it is {{.handoff_bytes}} bytes and the limit is {{.handoff_max_bytes}} bytes.
Write a shorter one to {{.handoff_path}} following the template {{.note_template_path}}, then end your turn.
Cut settled matters, and whatever the board, the role file or a `lym` command gives.
No reply is needed; the context cycle is still waiting for the handoff.
