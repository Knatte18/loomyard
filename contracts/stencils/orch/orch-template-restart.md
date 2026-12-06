<!-- This is the restart pointer a start types when it resumes the orch's recorded session after a reboot, a stop or a dead strand.
     RenderRestartPrompt (internal/orchengine/prompt.go) renders it.
     The resumed session keeps its context, role and skills, so the pointer asks for no reread unless its reread marker is set, and no skills are loaded before it.
     It must render to ONE line: shuttle's Send refuses multi-line text.
     Its markers are {{.role_path}}, the role file, and {{.role_reread}}, set only when a role file was modified after the session's launch or the session may have lost the role from its context, or a reread an earlier pointer asked for is still owed. -->
[lym orch] Your session was resumed after a restart and keeps its context, role and skills, so continue the work you were doing.{{if .role_reread}} Read {{.role_path}} in full again first: the orch role changed, or left your context, since you last read it.{{end}}
