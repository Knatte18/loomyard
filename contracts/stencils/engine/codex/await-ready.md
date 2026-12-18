<!-- This is the Codex engine's copy of the await-ready engine block:
     how a session runs a wait command that answers `ready: false` until what it waits for is there.
     A stencil names the command and pulls the block in right after it with {{template "engine-await-ready"}}.
     internal/stencilstore reads it for the launch's engine.
     It declares no marker. -->
in the foreground with the shell command timeout set to 3600000 milliseconds.
While it answers `ready: false`, run it again in a turn that does nothing else, until it answers `ready: true`.
