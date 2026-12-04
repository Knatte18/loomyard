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
		// upstream is the prime's beam.yaml at its upstream branch, read only when hasUpstream is set.
		upstream    string
		hasUpstream bool
		// wantSettings are the settings read, before they are marked published.
		wantSettings []HubDefaultSetting
		// wantPrime and wantHub are the two files' values after the move and the drop.
		wantPrime, wantHub map[string]any
		// wantLines are texts the settings' move lines must hold.
		wantLines []string
		// wantNoLine is a text no move line may hold.
		wantNoLine string
	}{
		{
			name: "a key the prime leaves unset moves into its worktree file and leaves the hub file",
			hub:  "autonomy: halts\nrun_watch: \"rows\"\nmax_runs: 5\n",
			wantSettings: []HubDefaultSetting{
				{Key: AutonomyKey, Value: "halts"}, {Key: RunWatchKey, Value: RunWatchRows},
			},
			wantPrime: map[string]any{AutonomyKey: "halts", RunWatchKey: RunWatchRows},
			wantHub:   map[string]any{MaxRunsKey: 5},
			wantLines: []string{"beam.autonomy: halts moved", "beam.run_watch: rows moved"},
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
			name:         "an unknown text is refused and stays in the hub file",
			hub:          "autonomy: \"maybe\"\n",
			wantSettings: []HubDefaultSetting{{Key: AutonomyKey, Value: "maybe", Refused: true}},
			wantPrime:    map[string]any{},
			wantHub:      map[string]any{AutonomyKey: "maybe"},
			wantLines:    []string{"beam.autonomy: maybe is not a value the key takes", "--layer default --unset autonomy"},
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
			name:         "with an upstream, a moved key stays in the hub file until the upstream sets it",
			hub:          "autonomy: halts\nmax_runs: 5\n",
			hasUpstream:  true,
			wantSettings: []HubDefaultSetting{{Key: AutonomyKey, Value: "halts"}},
			wantPrime:    map[string]any{AutonomyKey: "halts"},
			wantHub:      map[string]any{AutonomyKey: "halts", MaxRunsKey: 5},
			wantLines:    []string{"beam.autonomy: halts moved", "until the prime's upstream branch holds the move"},
		},
		{
			name:         "with an upstream, a key the prime sets stays in the hub file until the upstream sets it",
			hub:          "pull_request: \"trail\"\n",
			prime:        "pull_request: \"off\"\n",
			upstream:     "max_runs: 2\n",
			hasUpstream:  true,
			wantSettings: []HubDefaultSetting{{Key: PullRequestKey, Value: PullRequestTrail, PrimeSets: true}},
			wantPrime:    map[string]any{PullRequestKey: PullRequestOff},
			wantHub:      map[string]any{PullRequestKey: PullRequestTrail},
			wantNoLine:   "beam.pull_request",
		},
		{
			name:         "a key the prime's upstream sets is dropped from the hub file",
			hub:          "pull_request: \"trail\"\n",
			prime:        "pull_request: \"off\"\n",
			upstream:     "pull_request: \"off\"\n",
			hasUpstream:  true,
			wantSettings: []HubDefaultSetting{{Key: PullRequestKey, Value: PullRequestTrail, PrimeSets: true}},
			wantPrime:    map[string]any{PullRequestKey: PullRequestOff},
			wantHub:      map[string]any{},
			wantLines:    []string{"beam.pull_request: trail is dropped"},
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
			settings, err = MarkPublished(settings, []byte(tt.upstream), tt.hasUpstream)
			if err != nil {
				t.Fatalf("MarkPublished() = %v; want nil", err)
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
			primeFile := configengine.ConfigFile(prime, "beam")
			var lines []string
			for _, setting := range settings {
				if !setting.Reported() {
					continue
				}
				line := setting.MoveLine(primeFile)
				if (setting.Refused || setting.Moves()) && !strings.Contains(line, primeFile) {
					t.Errorf("move line %q; want it to name the prime's file %s", line, primeFile)
				}
				lines = append(lines, line)
			}
			for _, want := range tt.wantLines {
				if !strings.Contains(strings.Join(lines, "\n"), want) {
					t.Errorf("move lines = %q; want one holding %q", lines, want)
				}
			}
			if tt.wantNoLine != "" && strings.Contains(strings.Join(lines, "\n"), tt.wantNoLine) {
				t.Errorf("move lines = %q; want none holding %q", lines, tt.wantNoLine)
			}
		})
	}
}

func TestHubDefaultSettings_RefusesAFileThatDoesNotParse(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name                 string
		hub, prime, upstream string
	}{
		{name: "the hub's default file", hub: "autonomy: [\n"},
		{name: "the prime's worktree file", hub: "autonomy: maybe\n", prime: "autonomy: [\n"},
		{name: "the prime's file at its upstream branch", hub: "autonomy: maybe\n", upstream: "autonomy: [\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			board, prime := t.TempDir(), t.TempDir()
			writeBeamLayer(t, board, tt.hub)
			writeBeamLayer(t, prime, tt.prime)

			settings, err := HubDefaultSettings(board, prime)
			if err == nil {
				_, err = MarkPublished(settings, []byte(tt.upstream), true)
			}
			if !errors.Is(err, configengine.ErrInvalid) {
				t.Errorf("HubDefaultSettings() then MarkPublished() error = %v; want one matching configengine.ErrInvalid", err)
			}
		})
	}
}
