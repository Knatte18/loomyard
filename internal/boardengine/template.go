// template.go provides the default board.yaml template for board configuration.

package boardengine

import _ "embed"

//go:embed template.yaml
var configTemplate string

// ConfigTemplate returns the default YAML template for board configuration.
// The template uses ${env:VAR:-default} syntax for overrides.
func ConfigTemplate() string {
	return configTemplate
}
