// template_test.go checks that the template from ConfigTemplate resolves to its defaults with an empty environment.

package boardengine

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
	"gopkg.in/yaml.v3"
)

func TestConfigTemplate_ResolvesToDefaults(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	got := ConfigTemplate()
	resolved, err := yamlengine.Resolve([]byte(got), nil)
	if err != nil {
		t.Fatalf("Resolve() failed: %v", err)
	}

	var result map[string]any
	if err := yaml.Unmarshal(resolved, &result); err != nil {
		t.Fatalf("resolved YAML is not valid: %v", err)
	}

	tests := []struct {
		key     string
		wantVal any
	}{
		{"readme", "README.md"},
		{"design_prefix", "design-"},
		{"bundled_fixes_project", ""},
		{"intake_trusted_logins", []any{}},
		{"types", map[string]any{
			"bug":         "Something is broken or behaves wrongly",
			"enhancement": "Something the tool already does gets cheaper, clearer or sturdier, with no new capability",
			"feature":     "The tool gains something it cannot do today",
			"research":    "A measurement, bench or study",
		}},
		{"labels", map[string]any{}},
	}

	for _, tt := range tests {
		got, ok := result[tt.key]
		if !ok {
			t.Errorf("resolved template missing key %q", tt.key)
			continue
		}
		if !reflect.DeepEqual(got, tt.wantVal) {
			t.Errorf("resolved[%q] = %v; want %v", tt.key, got, tt.wantVal)
		}
	}
}
