// template.go embeds the default fabric.yaml template.

package fabricengine

import _ "embed"

//go:embed template.yaml
var configTemplate string

// ConfigTemplate returns the default fabric configuration, which uses ${env:VAR:-default} for environment overrides.
func ConfigTemplate() string {
	return configTemplate
}
