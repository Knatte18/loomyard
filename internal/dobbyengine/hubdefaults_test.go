// hubdefaults_test.go pins the move of the per-task beam settings the hub's default beam.yaml holds.
// They move into the prime's own beam.yaml and leave the default file, except a value its key does not take.

package dobbyengine

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// readBeamValues returns the top-level values of beam.yaml under baseDir, empty when the file is absent or empty.
func readBeamValues(t *testing.T, baseDir string) map[string]any {
	t.Helper()
	values := map[string]any{}
	data, err := os.ReadFile(configengine.ConfigFile(baseDir, "beam"))
	if errors.Is(err, os.ErrNotExist) {
		return values
	}
	if err != nil {
		t.Fatalf("ReadFile(beam.yaml) = %v; want nil", err)
	}
	if err := yaml.Unmarshal(data, &values); err != nil {
		t.Fatalf("yaml.Unmarshal(%q) = %v; want nil", data, err)
	}
	return values
}

func TestMoveHubDefaultsToPrime(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		// hub, prime and primeLocal are the hub's default file, the prime's worktree file and its local file.
		// An empty primeLocal writes no local file.
		hub, prime, primeLocal string
		wantSettings           []HubDefaultSetting
		// wantPrime and wantHub are the two files' values after the move and the drop.
		wantPrime, wantHub map[string]any
		// wantLines are texts the settings' move lines must hold.
		wantLines []string
	}{
		{
			name: "a key the prime leaves unset moves into its worktree file and leaves the hub file",
			hub:  "autonomy: true\nrun_watch: \"rows\"\nmax_runs: 5\n",
			wantSettings: []HubDefaultSetting{
				{Key: AutonomyKey, Value: true}, {Key: RunWatchKey, Value: RunWatchRows},
			},
			wantPrime: map[string]any{AutonomyKey: true, RunWatchKey: RunWatchRows},
			wantHub:   map[string]any{MaxRunsKey: 5},
			wantLines: []string{"beam.autonomy: true moved", "beam.run_watch: rows moved"},
		},
		{
			name:         "the text full moves as full",
			hub:          "autonomy: full\n",
			wantSettings: []HubDefaultSetting{{Key: AutonomyKey, Value: "full"}},
			wantPrime:    map[string]any{AutonomyKey: "full"},
			wantHub:      map[string]any{},
		},
		{
			name:         "an empty window_placement moves as an empty string",
			hub:          "window_placement: \"\"\n",
			wantSettings: []HubDefaultSetting{{Key: WindowPlacementKey, Value: ""}},
			wantPrime:    map[string]any{WindowPlacementKey: ""},
			wantHub:      map[string]any{},
		},
		{
			name:         "a quoted boolean is refused and stays in the hub file",
			hub:          "autonomy: \"true\"\n",
			wantSettings: []HubDefaultSetting{{Key: AutonomyKey, Value: "true", Refused: true}},
			wantPrime:    map[string]any{},
			wantHub:      map[string]any{AutonomyKey: "true"},
			wantLines:    []string{"beam.autonomy: true is not a value the key takes", "--layer default --unset autonomy"},
		},
		{
			name:         "a number is refused and stays in the hub file",
			hub:          "autonomy: 1\n",
			wantSettings: []HubDefaultSetting{{Key: AutonomyKey, Value: 1, Refused: true}},
			wantPrime:    map[string]any{},
			wantHub:      map[string]any{AutonomyKey: 1},
		},
		{
			name:         "an envsource marker stays in the hub file, unexpanded",
			hub:          "run_watch: \"${WATCH}\"\n",
			wantSettings: []HubDefaultSetting{{Key: RunWatchKey, Value: "${WATCH}", Refused: true}},
			wantPrime:    map[string]any{},
			wantHub:      map[string]any{RunWatchKey: "${WATCH}"},
			wantLines:    []string{"beam.run_watch: ${WATCH} holds an envsource marker"},
		},
		{
			name:         "a key the prime's worktree file sets is only dropped from the hub file",
			hub:          "pull_request: \"trail\"\n",
			prime:        "pull_request: \"off\"\n",
			wantSettings: []HubDefaultSetting{{Key: PullRequestKey, Value: PullRequestTrail, PrimeSets: true}},
			wantPrime:    map[string]any{PullRequestKey: PullRequestOff},
			wantHub:      map[string]any{},
			wantLines:    []string{"beam.pull_request: trail is dropped"},
		},
		{
			name:         "a key only the prime's local file sets still moves, since that file is one machine's",
			hub:          "land_notice: \"on\"\n",
			primeLocal:   "land_notice: \"off\"\n",
			wantSettings: []HubDefaultSetting{{Key: LandNoticeKey, Value: LandNoticeOn}},
			wantPrime:    map[string]any{LandNoticeKey: LandNoticeOn},
			wantHub:      map[string]any{},
		},
		{
			name:         "a key that holds no value moves nothing and is dropped",
			hub:          "window_placement:\nmax_runs: 2\n",
			wantSettings: []HubDefaultSetting{{Key: WindowPlacementKey}},
			wantPrime:    map[string]any{},
			wantHub:      map[string]any{MaxRunsKey: 2},
			wantLines:    []string{"beam.window_placement held no value"},
		},
		{
			name:      "a hub file with no per-task key moves nothing",
			hub:       "max_runs: 2\n",
			wantPrime: map[string]any{},
			wantHub:   map[string]any{MaxRunsKey: 2},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			board, prime := t.TempDir(), t.TempDir()
			writeBeamLayer(t, board, tt.hub)
			writeBeamLayer(t, prime, tt.prime)
			if tt.primeLocal != "" {
				writeBeamLocalLayer(t, prime, tt.primeLocal)
			}

			settings, err := HubDefaultSettings(board, prime)
			if err != nil || !reflect.DeepEqual(settings, tt.wantSettings) {
				t.Fatalf("HubDefaultSettings() = %+v, %v; want %+v", settings, err, tt.wantSettings)
			}
			if _, err := MoveHubDefaultsToPrime(board, prime, settings); err != nil {
				t.Fatalf("MoveHubDefaultsToPrime() = %v; want nil", err)
			}
			if err := DropHubDefaults(board, settings); err != nil {
				t.Fatalf("DropHubDefaults() = %v; want nil", err)
			}

			if got := readBeamValues(t, prime); !reflect.DeepEqual(got, tt.wantPrime) {
				t.Errorf("prime beam.yaml = %v; want %v", got, tt.wantPrime)
			}
			if got := readBeamValues(t, board); !reflect.DeepEqual(got, tt.wantHub) {
				t.Errorf("hub default beam.yaml = %v; want %v", got, tt.wantHub)
			}
			var lines []string
			for _, setting := range settings {
				lines = append(lines, setting.MoveLine())
			}
			for _, want := range tt.wantLines {
				if !strings.Contains(strings.Join(lines, "\n"), want) {
					t.Errorf("move lines = %q; want one holding %q", lines, want)
				}
			}
		})
	}
}

func TestHubDefaultSettings_RefusesAFileThatDoesNotParse(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name       string
		hub, prime string
	}{
		{name: "the hub's default file", hub: "autonomy: [\n"},
		{name: "the prime's worktree file", hub: "autonomy: true\n", prime: "autonomy: [\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			board, prime := t.TempDir(), t.TempDir()
			writeBeamLayer(t, board, tt.hub)
			writeBeamLayer(t, prime, tt.prime)

			if _, err := HubDefaultSettings(board, prime); !errors.Is(err, configengine.ErrInvalid) {
				t.Errorf("HubDefaultSettings() error = %v; want one matching configengine.ErrInvalid", err)
			}
		})
	}
}
