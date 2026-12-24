//go:build windows

// template_windows.go embeds the Windows reed.yaml template, whose tmux and shell defaults are tmux and pwsh,
// resolved through PATH.

package reedengine

import _ "embed"

// configTemplate is the Windows reed.yaml template.
// Its tmux default may land on psmux, a Windows port that identifies itself as tmux.
// LYM_REED_TMUX and LYM_REED_SHELL override the tmux and shell defaults.
// Set them when PATH resolution is not enough: a broken Windows App Execution Alias stub can shadow pwsh.exe.
//
//go:embed template_windows.yaml
var configTemplate string
