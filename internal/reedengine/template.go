// template.go holds the untagged accessor for the reed.yaml template.
// template_posix.go or template_windows.go embeds the text, depending on GOOS.

package reedengine

// ConfigTemplate returns the default reed.yaml template text.
// Keys written as ${env:VAR:-default} take an environment override and keep their default when it is unset;
// every other key is a plain literal.
// The template names no provider tool: reed stays provider-invariant per the Shuttle Provider-Seam Invariant,
// so a claude path belongs in shuttle's template.
// On Windows the tmux and shell defaults are tmux and pwsh, resolved through PATH;
// on every other GOOS they are tmux and bash.
func ConfigTemplate() string {
	return configTemplate
}
