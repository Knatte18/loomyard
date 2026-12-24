// configtemplate.go holds the default gate.yaml template.

package gateslot

import _ "embed"

//go:embed template.yaml
var configTemplate string

// ConfigTemplate returns the default gate.yaml template.
func ConfigTemplate() string {
	return configTemplate
}
