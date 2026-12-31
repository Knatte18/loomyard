<!-- This is the soft-trigger handoff request `lym orch` posts as creel mail to the orchestrator session at a natural break below the hard cap.
     RenderSoftHandoffInstruction (internal/orchengine/prompt.go) renders it.
     Its markers are {{.handoff_path}}, the file the session writes its handoff to,
     {{.note_template_path}}, the template the handoff follows,
     and {{.handoff_max_bytes}}, the most bytes the handoff may hold.
     The mail's id is assigned when it is posted, so the text names the id the `[creel]` line carrying it opens with, for the `defer` reply. -->
A context cycle is due but optional: if work a cycle would lose is in flight (a subagent or fork mid-task, an edit half done), answer this message with `lym creel post --reply <id> defer` and write no file, where `<id>` is the number after `#` in the `[creel]` line that carried this message.
Otherwise write the handoff, at most {{.handoff_max_bytes}} bytes, to {{.handoff_path}} following the template {{.note_template_path}}, then end your turn, with no reply.
