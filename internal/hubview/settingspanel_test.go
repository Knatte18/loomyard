// settingspanel_test.go covers the settings panel and the checks of its writes, over the real config modules.

package hubview

import (
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/formkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// settingsTestHub returns a hub whose files set one beam key for the hub and one for this machine.
// Its model registry changes one shipped alias and adds an alias of the operator's own.
// Its slack file does not parse.
func settingsTestHub(t *testing.T) Hub {
	t.Helper()
	dirs := configengine.Dirs{Anchor: t.TempDir(), Board: t.TempDir(), Prime: true}
	for path, content := range map[string]string{
		configengine.ConfigFile(dirs.Board, "beam"):  "max_runs: 7\n",
		configengine.MachineFile(dirs.Board, "beam"): "hub_max_runs: 4\n",
		configengine.ConfigFile(dirs.Board, "models"): "opus: {engine: claude, model: older, defaults: {effort: medium}}\n" +
			"mine: {engine: claude, model: opus}\n",
		configengine.ConfigFile(dirs.Board, "slack"): "remind_after_min: [\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return Hub{Shortname: "aa", Path: "/hubs/aa", Prime: "/hubs/aa/prime", ConfigDirs: dirs}
}

func TestSettingsPanel_OffersAFormForEachWritableKeyOfItsView(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	hub := settingsTestHub(t)
	tests := []struct {
		name  string
		query url.Values
		// offered are keys the page has a form for, and withheld keys it has none for.
		offered, withheld []string
		holds             []string
	}{
		{
			"CommonKeysOfSeveralModules", nil,
			[]string{"beam.max_runs", "beam.gate_host", "beam.account", "orch.model"},
			[]string{"beam.run_watch", "gate.slots"}, nil,
		},
		{
			"OneModuleWithItsShownOnlyKeys", url.Values{settingsModuleParam: {"beam"}},
			[]string{"beam.max_runs", "beam.run_watch"},
			[]string{"beam.autonomy", "beam.autonomy_cells", "orch.model"},
			[]string{"lym config beam --set &#39;autonomy=&lt;value&gt;&#39;"},
		},
		{
			"ASearchSpansTheModules", url.Values{settingsModuleParam: {"orch"}, settingsSearchParam: {"Gate_Host"}},
			[]string{"beam.gate_host"}, []string{"orch.model", "beam.board_tidy_every"}, nil,
		},
		{
			"TheChangedKeysSpanTheModules", url.Values{settingsChangedParam: {"1"}},
			[]string{"beam.max_runs", "beam.hub_max_runs", "models.opus.model"},
			[]string{"beam.gate_host", "models.opus.engine", "models.mine.model"},
			[]string{"models.mine.model", "back to shipped", "drop this machine&#39;s value"},
		},
		{
			"AModuleThatDoesNotReadShowsWhy", url.Values{settingsModuleParam: {"slack"}},
			nil, []string{"slack.remind_after_min"}, []string{"slack.yaml"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var page strings.Builder
			err := settingsPanel{}.Render(&page, PanelRequest{
				Hub: hub, Hubs: []Hub{hub}, Layout: "settings", Size: Size{Width: 12, Height: 11}, Query: tt.query, Now: inboxTestNow,
			})
			if err != nil {
				t.Fatalf("Render() error = %v", err)
			}
			var forms []string
			for _, form := range formkit.Parse(page.String()) {
				if form.Action == "/h/aa/a/"+actionSettingSet {
					forms = append(forms, form.Values.Get("module")+"."+form.Values.Get("key"))
				}
			}
			for _, key := range tt.offered {
				if !slices.Contains(forms, key) {
					t.Errorf("Render() has forms for %v; want one for %s", forms, key)
				}
			}
			for _, key := range tt.withheld {
				if slices.Contains(forms, key) {
					t.Errorf("Render() has a form for %s; want none", key)
				}
			}
			for _, text := range tt.holds {
				if !strings.Contains(page.String(), text) {
					t.Errorf("Render() = %s; want it to hold %q", page.String(), text)
				}
			}
		})
	}
}

func TestCheckSettingAction(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	hub := settingsTestHub(t)
	tests := []struct {
		name                       string
		action, module, key, value string
		wantArgs                   []string
		wantErr                    string
	}{
		{
			"SetsTheHubsValue", actionSettingSet, "beam", "gate_host", "farm-first",
			[]string{"config", "beam", "--set", "gate_host=farm-first", "--why", ViewWhy}, "",
		},
		{
			"SetsAMachinesValueWhereItStands", actionSettingSet, "beam", "hub_max_runs", "6",
			[]string{"config", "beam", "--layer", "machine", "--set", "hub_max_runs=6", "--why", ViewWhy}, "",
		},
		{
			"ResetTakesTheHubsValueAway", actionSettingReset, "beam", "max_runs", "",
			[]string{"config", "beam", "--unset", "max_runs", "--why", ViewWhy}, "",
		},
		{
			"ResetWritesTheShippedValueInARegistry", actionSettingReset, "models", "opus.model", "",
			[]string{"config", "models", "--set", "opus.model=opus", "--why", ViewWhy}, "",
		},
		{"AShownOnlyKey", actionSettingSet, "beam", "autonomy", "on", nil, "lym config beam --set 'autonomy=<value>'"},
		{"AGuardKey", actionSettingSet, "gate", "farm.enabled", "false", nil, "is only shown here"},
		{"AKeyNothingMarks", actionSettingSet, "models", "mine.model", "sonnet", nil, "is only shown here"},
		{"AKeyTheModuleLacks", actionSettingSet, "beam", "nope", "1", nil, `has no key "nope"`},
		{"AModuleThereIsNot", actionSettingSet, "nope", "max_runs", "1", nil, `no config module "nope"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			form := url.Values{"module": {tt.module}, "key": {tt.key}, "value": {tt.value}}
			request, err := checkAction(tt.action, hub, form)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("checkAction(%s) error = %v; want one holding %q", tt.action, err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("checkAction(%s) error = %v", tt.action, err)
			}
			wantKey := "setting/" + tt.module + "." + tt.key
			if request.dir != "/hubs/aa/prime" || request.key != wantKey || !slices.Equal(request.args, tt.wantArgs) {
				t.Errorf("checkAction(%s) = dir %q, key %q, args %q; want the prime, %q, %q",
					tt.action, request.dir, request.key, request.args, wantKey, tt.wantArgs)
			}
		})
	}
}
