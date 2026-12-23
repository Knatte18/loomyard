<!-- This is the resume prompt `lym orch` types after a context clear or compact and uses as the launch prompt when a fresh launch resumes.
     RenderResumePrompt (internal/orchengine/prompt.go) renders it.
     It must render to ONE line: shuttle's Send refuses multi-line text.
     Its markers are {{.role_path}}, the role file to read, and {{.handoff_path}}, the handoff to resume from. -->
Read {{.role_path}} in full as your procedure as the hub orchestrator, then read the handoff {{.handoff_path}} and continue from it.
