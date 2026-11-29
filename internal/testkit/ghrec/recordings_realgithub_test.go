// recordings_realgithub_test.go compares or rewrites each recording against a real pull request on GitHub.

package ghrec_test

import (
	"flag"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/githubclient"
	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/testkit/ghrec"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The flags that name the pull request the real-GitHub test drives, and where it writes recordings.
var (
	repoFlag = flag.String("ghrec.repo", "", "the owner/repo of the pull request the real-GitHub test drives")
	prFlag   = flag.Int("ghrec.pr", 0, "the number of the open pull request the real-GitHub test drives; its title and body, each six bytes or longer, are set and then restored")
	baseFlag = flag.String("ghrec.base", "", "the base branch of the pull request the real-GitHub test drives")
	writeDir = flag.String("ghrec.write", "", "write the recordings again from GitHub into this directory")
)

// recordCommand is the command a recording names as its source.
const recordCommand = "lym gate test --tier 3 ./internal/testkit/ghrec -- -run TestRecordings_RealGitHub " +
	"-ghrec.repo <owner>/<repo> -ghrec.pr <number> -ghrec.base <base> -ghrec.write <dir>"

// comparedReading is what the real-GitHub test compares of a reading, which leaves out GitHub's error text.
type comparedReading struct {
	Step   string
	Failed bool
	Value  any
}

func comparedReadings(readings []ghrec.Reading) []comparedReading {
	compared := make([]comparedReading, len(readings))
	for i, reading := range readings {
		compared[i] = comparedReading{Step: reading.Step, Failed: reading.Err != "", Value: reading.Value}
	}
	return compared
}

// TestRecordings_RealGitHub drives every scenario against the pull request its flags name.
// It compares each step, whether it failed and its value, with the scenario's recording.
// With -ghrec.write it writes each recording again instead.
// It writes none for a run with a failed step or for a recording that does not replay.
// Its scenarios run one after another, since each sets and restores the same pull request's text.
func TestRecordings_RealGitHub(t *testing.T) {
	tiergate.Require(t, 3)
	t.Parallel()
	if *repoFlag == "" || *prFlag == 0 || *baseFlag == "" {
		t.Skip("ghrec: no pull request named; -ghrec.repo, -ghrec.pr and -ghrec.base name an open pull request whose title and body, each six bytes or longer, the test may set and restore")
	}
	owner, repo, ok := strings.Cut(*repoFlag, "/")
	if !ok {
		t.Fatalf("-ghrec.repo %q names no owner/repo", *repoFlag)
	}
	for name, scenario := range scenarios {
		t.Run(name, func(t *testing.T) {
			recorder := ghrec.NewRecorder(http.DefaultTransport)
			gh, err := githubclient.NewWithBaseURL("", &http.Client{Transport: recorder})
			if err != nil {
				t.Fatalf("githubclient.NewWithBaseURL() error = %v", err)
			}

			got, read := scenario.run(t.Context(), pullrequest.NewWithClient(gh, owner, repo), *prFlag, *baseFlag)

			title, body := read["{pr-title}"], read["{pr-body}"]
			for _, reading := range got {
				if reading.Step == "restore" && reading.Err != "" {
					t.Errorf("pull request %d of %s still holds the scenario's text: %s\nits title was %q\nits body was %q",
						*prFlag, *repoFlag, reading.Err, title, body)
				}
			}
			if *writeDir != "" {
				for _, reading := range got {
					if reading.Err != "" {
						t.Fatalf("step %s failed, so no recording is written: %s", reading.Step, reading.Err)
					}
				}
			}
			// A shorter text stays literal in a recording, which then agrees with no other pull request.
			if _, ok := read["{pr-title}"]; ok && (len(title) < ghrec.MinSubstringBinding || len(body) < ghrec.MinSubstringBinding) {
				t.Fatalf("pull request %d needs a title and a body of at least %d bytes each", *prFlag, ghrec.MinSubstringBinding)
			}
			if title == scenarioTitle || body == scenarioBody {
				t.Fatalf("pull request %d already held the scenario's text; set its own title and body first", *prFlag)
			}

			bindings := scenarioBindings(owner, repo, *prFlag, *baseFlag)
			maps.Copy(bindings, read)
			rec := recorder.Recording(recordCommand, time.Now(), bindings, got)
			if *writeDir != "" {
				// A title or body that GitHub's own keys or values contain is replaced inside them too.
				replayScenario(t, name, scenario, rec)
				if t.Failed() {
					t.Fatalf("the recording does not replay, so none is written; the pull request's title or body may occur in GitHub's answers")
				}
				if err := ghrec.Save(ghrec.Path(*writeDir, name), rec); err != nil {
					t.Fatalf("Save() error = %v", err)
				}
				return
			}
			want, err := ghrec.Embedded(name)
			if err != nil {
				t.Fatalf("Embedded(%q) error = %v", name, err)
			}
			if diff := cmp.Diff(comparedReadings(want.Readings), comparedReadings(rec.Readings)); diff != "" {
				t.Errorf("readings over GitHub mismatch (-recorded +got):\n%s", diff)
			}
		})
	}
}
