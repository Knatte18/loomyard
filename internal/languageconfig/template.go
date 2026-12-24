// template.go serves template.yaml as the default language.yaml template.

package languageconfig

import _ "embed"

//go:embed template.yaml
var configTemplate string

// ConfigTemplate returns the default language.yaml template:
// empty language.skills, language.rename_tools and language.rename_checks lists.
func ConfigTemplate() string {
	return configTemplate
}
