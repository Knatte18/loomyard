//go:build !windows

// template_posix.go embeds the POSIX reed.yaml template.
// Its tmux and shell defaults are the PATH-resolved names tmux and bash.
// Every non-Windows GOOS uses these defaults, so the filename must carry no _linux suffix.
// See template_windows.go for the Windows counterpart and template.go for the shared ConfigTemplate accessor.

package reedengine

import _ "embed"

//go:embed template_posix.yaml
var configTemplate string
