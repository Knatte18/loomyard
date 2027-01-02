// engineversions_test.go pins the prime dobby's watch over the engine versions: a change posts one line, once.

package dobbyengine

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestWatchEngineVersionsPostsEachChangeOnce(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	now := time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)
	statePath := filepath.Join(t.TempDir(), StateFileName)
	steps := []struct {
		name     string
		versions map[string]string
		postErr  error
		// wantPost is what the one posted line holds, none when empty.
		wantPost []string
	}{
		{name: "no session has ended yet"},
		{name: "a first sight is silent", versions: map[string]string{"claude": "2.1.296"}},
		{name: "a failed post", versions: map[string]string{"claude": "2.1.358"}, postErr: errors.New("creel down"), wantPost: []string{"claude", "2.1.296", "2.1.358"}},
		{name: "the failed post is tried again", versions: map[string]string{"claude": "2.1.358"}, wantPost: []string{"claude", "2.1.296", "2.1.358"}},
		{name: "a told change is not posted again", versions: map[string]string{"claude": "2.1.358", "codex": "0.164.0"}},
		{name: "another engine's change", versions: map[string]string{"claude": "2.1.358", "codex": "0.165.0"}, wantPost: []string{"codex", "0.164.0", "0.165.0"}},
	}
	for i, step := range steps {
		var posted []string
		// Each step is a dobby of its own, so only the state record carries what was told.
		d := &daemon{
			geom: Geometry{WorktreeName: "prime", StatePath: statePath},
			deps: Deps{
				EngineVersions: func() (map[string]string, error) { return step.versions, nil },
				Notice: func(_ context.Context, line string) error {
					posted = append(posted, line)
					return step.postErr
				},
			},
		}
		if err := d.watchEngineVersions(context.Background(), now.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatalf("%s: watchEngineVersions() = %v; want nil", step.name, err)
		}
		if step.wantPost == nil {
			if len(posted) != 0 {
				t.Errorf("%s: posted = %q; want nothing", step.name, posted)
			}
			continue
		}
		if len(posted) != 1 {
			t.Errorf("%s: posted = %q; want one line", step.name, posted)
			continue
		}
		for _, part := range step.wantPost {
			if !strings.Contains(posted[0], part) {
				t.Errorf("%s: posted = %q; want it to hold %q", step.name, posted[0], part)
			}
		}
	}
}
