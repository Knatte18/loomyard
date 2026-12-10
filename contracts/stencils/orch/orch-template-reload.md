<!-- This is the reload pointer `lym orch` types after an auto-compaction, once `/reload-plugins` has run.
     RenderReloadPrompt (internal/orchengine/prompt.go) renders it.
     The orch's skills are loaded in their own turn;
     it is typed after that turn unless the session-start hook already delivered it.
     It must render to ONE line: shuttle's Send refuses multi-line text.
     Its one marker is {{.role_path}}, the role file to read. -->
Read {{.role_path}} in full as your procedure as the hub orchestrator, then continue the work you were doing.
