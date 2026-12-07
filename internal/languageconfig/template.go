// template.go — language.yaml template accessor.
//
// The file embeds template.yaml at build time and serves it as the default language.yaml template.

package languageconfig

import _ "embed"

//go:embed template.yaml
var configTemplate string

// ConfigTemplate returns the default language.yaml template:
// empty language.skills, language.rename_tools and language.rename_checks lists.
func ConfigTemplate() string {
	return configTemplate
}
