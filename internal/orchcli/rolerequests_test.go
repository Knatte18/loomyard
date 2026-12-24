// rolerequests_test.go pins which request mails can reach the orch:
// every request reads a registered config key,
// and a released task's run settings turn a mail on.

package orchcli

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configreg"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/runprofile"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRoleRequestKeys_NameARegisteredKeyForEveryRequest(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, request := range orchengine.RoleRequests() {
		key, ok := roleRequestKeys[request]
		if !ok {
			t.Errorf("roleRequestKeys lacks the request %s", request)
			continue
		}
		if err := configreg.CheckSettingKey(key.module, key.path); err != nil {
			t.Errorf("request %s names %s.%s: %v", request, key.module, key.path, err)
		}
	}
	if len(roleRequestKeys) != len(orchengine.RoleRequests()) {
		t.Errorf("roleRequestKeys holds %d requests; want one per request of orchengine.RoleRequests()", len(roleRequestKeys))
	}
}

func TestReleasedRunSettings_TurnARequestOnOnlyForAReleasedTaskOfTheOrchsBeam(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	status := func(s string) *string { return &s }
	codeReviewOn := map[string]any{"loom": map[string]any{"code": map[string]any{"review_ask_parent": true}}}
	codeReviewOff := map[string]any{"loom": map[string]any{"code": map[string]any{"review_ask_parent": false}}}
	rowsNamed := map[string]any{"loom": map[string]any{"notify_parent_on": []any{"Drift-Verify"}}}
	rowsNone := map[string]any{"loom": map[string]any{"notify_parent_on": []any{}}}
	profiles := runprofile.Profiles{
		ByName: map[string]runprofile.Profile{
			"reviewed": {"darn": {"loom": map[string]any{"code": map[string]any{"review_ask_parent": true}}}},
			"light": {
				"motif": {"loom": map[string]any{"code": map[string]any{"review_ask_parent": false}}},
				"arras": {"loom": map[string]any{"code": map[string]any{"review_ask_parent": false}}},
			},
			"heavy": {
				"motif": {"loom": map[string]any{"code": map[string]any{"review_ask_parent": true}}},
				"arras": {"loom": map[string]any{"code": map[string]any{"review_ask_parent": true}}},
			},
		},
		Defaults: map[string]string{"darn": "reviewed", "motif": "heavy", "arras": "heavy"},
	}
	beamProject := boardengine.Task{Slug: "payments", Kind: boardengine.KindProject, Beam: true}
	codeReview := roleRequestKeys[orchengine.RequestCodeReview]
	rowReached := roleRequestKeys[orchengine.RequestRowReached]

	tests := []struct {
		name          string
		tasks         []boardengine.Task
		beam          string
		defaultRecipe string
		key           requestKey
		want          bool
		wantErr       bool
	}{
		{name: "QueuedTaskSetsTheKey", tasks: []boardengine.Task{{Slug: "a", Kind: boardengine.KindTask, Recipe: "tapestry", RunSettings: codeReviewOn}}, key: codeReview, want: true},
		{name: "RunningTaskSetsTheKey", tasks: []boardengine.Task{{Slug: "a", Kind: boardengine.KindTask, Recipe: "tapestry", Status: status("running · Darn-Write"), RunSettings: codeReviewOn}}, key: codeReview, want: true},
		{name: "ListNamingARow", tasks: []boardengine.Task{{Slug: "a", Kind: boardengine.KindTask, Recipe: "tapestry", RunSettings: rowsNamed}}, key: rowReached, want: true},
		{name: "EmptyList", tasks: []boardengine.Task{{Slug: "a", Kind: boardengine.KindTask, Recipe: "tapestry", RunSettings: rowsNone}}, key: rowReached},
		{name: "OtherKeySet", tasks: []boardengine.Task{{Slug: "a", Kind: boardengine.KindTask, Recipe: "tapestry", RunSettings: rowsNamed}}, key: codeReview},
		{name: "DraftTask", tasks: []boardengine.Task{{Slug: "a", Kind: boardengine.KindTask, Recipe: "tapestry", Status: status(boardengine.StatusDraft), RunSettings: codeReviewOn}}, key: codeReview},
		{name: "DoneTask", tasks: []boardengine.Task{{Slug: "a", Kind: boardengine.KindTask, Recipe: "tapestry", Status: status(boardengine.StatusDone), RunSettings: codeReviewOn}}, key: codeReview},
		{name: "AbandonedTask", tasks: []boardengine.Task{{Slug: "a", Kind: boardengine.KindTask, Recipe: "tapestry", Status: status(boardengine.StatusAbandoned), RunSettings: codeReviewOn}}, key: codeReview},
		{name: "Note", tasks: []boardengine.Task{{Slug: "a", Kind: boardengine.KindNote, RunSettings: codeReviewOn}}, key: codeReview},
		{name: "TaskOfABeamSeenByThePrime", tasks: []boardengine.Task{beamProject, {Slug: "a", Kind: boardengine.KindTask, Recipe: "tapestry", Project: "payments", RunSettings: codeReviewOn}}, key: codeReview},
		{name: "TaskOfABeamSeenByThatBeam", tasks: []boardengine.Task{beamProject, {Slug: "a", Kind: boardengine.KindTask, Recipe: "tapestry", Project: "payments", RunSettings: codeReviewOn}}, beam: "payments", key: codeReview, want: true},
		{name: "NamedProfileSetsTheKey", tasks: []boardengine.Task{{Slug: "a", Kind: boardengine.KindTask, Recipe: "darn", Profile: "reviewed"}}, key: codeReview, want: true},
		{name: "DefaultProfileOfTheDefaultRecipe", tasks: []boardengine.Task{{Slug: "a", Kind: boardengine.KindTask}}, defaultRecipe: "darn", key: codeReview, want: true},
		{name: "OwnSettingOverTheProfile", tasks: []boardengine.Task{{Slug: "a", Kind: boardengine.KindTask, Recipe: "darn", RunSettings: codeReviewOff}}, key: codeReview},
		{name: "RunningDiscussedMotifTaskKeepsItsSeededDefault", tasks: []boardengine.Task{{Slug: "a", Kind: boardengine.KindTask, Recipe: "motif", Status: status("running · Darn-Write"), Discussed: true}}, key: codeReview, want: true},
		{name: "DiscussedArrasTaskTakesLight", tasks: []boardengine.Task{{Slug: "a", Kind: boardengine.KindTask, Recipe: "arras", Status: status("running · Darn-Write"), Discussed: true}}, key: codeReview},
		{name: "UnknownProfile", tasks: []boardengine.Task{{Slug: "a", Kind: boardengine.KindTask, Recipe: "darn", Profile: "missing"}}, key: codeReview, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			parentOf := func(slug string) (string, error) { return boardengine.ParentBeam(tt.tasks, slug), nil }
			released, err := releasedRunSettings(tt.tasks, tt.beam, tt.defaultRecipe, profiles, parentOf)
			if (err != nil) != tt.wantErr {
				t.Fatalf("releasedRunSettings() error = %v; want error %v", err, tt.wantErr)
			}
			if got := releasedRunTurnsOn(released, tt.key); got != tt.want {
				t.Errorf("releasedRunTurnsOn(%s.%s) = %v; want %v", tt.key.module, tt.key.path, got, tt.want)
			}
		})
	}
}
