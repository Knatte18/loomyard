// configtemplate.go declares ConfigTemplate, which returns the landing.yaml template kept in template.yaml.

package landingshed

import _ "embed"

//go:embed template.yaml
var configTemplate string

// ConfigTemplate returns the default landing.yaml template.
func ConfigTemplate() string {
	return configTemplate
}
