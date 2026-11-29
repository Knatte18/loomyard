// remoteteardown_namespace_integration_test.go covers the hand push of an archive tag that the engine fills.
// It runs against stores whose origin layout is read from real git config.

package fabricengine

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestArchiveTagPushOf_NamesTheStoresDestination(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "pair"
	weftTip := strings.Repeat("a", 40)
	tag := fabriclayout.ArchiveTagName(slug, weftTip)

	for _, tt := range []struct {
		name            string
		namespaced      bool
		wantDestination string
	}{
		{"OneRepositoryStoreSendsTheTagToItsNamespace", true, "refs/lym/tags/" + tag},
		{"TwoRepositoryStoreSendsTheTagToItsOwnName", false, "refs/tags/" + tag},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			bare := t.TempDir()
			gitkit.Git(t, bare, "init", "--bare", "-b", "main")
			weftRoot := filepath.Join(t.TempDir(), "records")
			newLayoutStore(t, weftRoot, bare, tt.namespaced)

			got := archiveTagPushOf(weftRoot, slug, weftTip)

			want := fabriccore.ArchiveTagPush{Dir: weftRoot, Tag: tag, Destination: tt.wantDestination, Remote: originRemoteName}
			if got == nil || *got != want {
				t.Errorf("archiveTagPushOf() = %+v; want %+v", got, want)
			}
		})
	}
}
