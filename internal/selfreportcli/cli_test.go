// cli_test.go contains white-box unit tests for the selfreport CLI.
//
// Tests live in package selfreportcli so the local stdin seam can be replaced without exporting it.
// The GitHub transport is swapped via the exported selfreportengine.NewGitHubClient seam.
// Each test injects a real go-github client pointed at an httptest server.
// That server lets the tests assert on the request shape: method, path and JSON body.
// All tests drive the full cobra->flag->CreateIssue->go-github pipeline through clihelp.Execute.
// No test calls t.Parallel: each swaps the package-level NewGitHubClient seam, the stdin rows swap the stdin seam,
// and the body-file rows change the working directory.

package selfreportcli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/google/go-github/v75/github"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/githubclient"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/selfreportengine"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/testkit/boardkit"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// requestCapture describes one HTTP request received by a test's issue server:
// its method, path and decoded JSON body.
type requestCapture struct {
	method string
	path   string
	body   map[string]any
}

// newIssueServer returns an httptest server that responds to every request with status and respBody.
// It appends a requestCapture for each request it receives to captured.
// Tests that expect no request, such as a cobra arg-count rejection, assert len(*captured) == 0.
// They install no server.
func newIssueServer(t *testing.T, status int, respBody string, captured *[]requestCapture) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var decoded map[string]any
		// A decode failure here indicates a test bug:
		// every request this server receives in these tests carries a JSON body.
		_ = json.Unmarshal(raw, &decoded)
		*captured = append(*captured, requestCapture{method: r.Method, path: r.URL.Path, body: decoded})
		w.WriteHeader(status)
		if respBody != "" {
			_, _ = w.Write([]byte(respBody))
		}
	}))
	t.Cleanup(server.Close)
	return server
}

// installGitHubClient makes selfreportengine.NewGitHubClient return, until the test ends,
// a real go-github client that points at baseURL and carries a fixed placeholder token.
// Injecting the whole client, not just a base URL, keeps this suite off token resolution:
// it never reads GH_TOKEN or GITHUB_TOKEN, never runs `gh auth token`;
// it never touches the operator's real credential cache,
// so it runs on a machine with no gh installed and no GitHub credentials.
func installGitHubClient(t *testing.T, baseURL string) {
	t.Helper()
	client := github.NewClient(nil).WithAuthToken("test-token")
	parsed, err := url.Parse(baseURL + "/")
	if err != nil {
		t.Fatalf("url.Parse(%s): %v", baseURL, err)
	}
	client.BaseURL = parsed

	orig := selfreportengine.NewGitHubClient
	selfreportengine.NewGitHubClient = func() (*github.Client, error) { return client, nil }
	t.Cleanup(func() { selfreportengine.NewGitHubClient = orig })
}

// installGitHubClientPointedAtDeadAddress installs a client pointed at an address nothing listens on.
// The request fails with a deterministic connection refusal.
// That failure is distinct from an API rejection.
func installGitHubClientPointedAtDeadAddress(t *testing.T) {
	t.Helper()
	// A closed server's address has nothing listening on it.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := server.URL
	server.Close()
	installGitHubClient(t, deadURL)
}

// installFailingGitHubClientFactory replaces selfreportengine.NewGitHubClient with a closure.
// The closure returns err and no client, simulating a token that cannot be resolved.
func installFailingGitHubClientFactory(t *testing.T, err error) {
	t.Helper()
	orig := selfreportengine.NewGitHubClient
	selfreportengine.NewGitHubClient = func() (*github.Client, error) { return nil, err }
	t.Cleanup(func() { selfreportengine.NewGitHubClient = orig })
}

// runCLI runs the command with args and returns the exit code and output text.
// No args are passed as an empty slice, not nil:
// cobra reads os.Args when handed nil and would then parse the test binary's own -test.* flags.
func runCLI(t *testing.T, args ...string) (int, string) {
	t.Helper()
	if args == nil {
		args = []string{}
	}
	var buf bytes.Buffer
	code := clihelp.Execute(Command(), &buf, args)
	return code, buf.String()
}

// reportFileName is the relative path of the report file.
const reportFileName = "report.md"

// reportFileContent is the content of reportFileName.
const reportFileContent = "## What happened\n\nThe report held in a file.\n"

// fencedFileName is the file holding a code fence of its own.
const fencedFileName = "fenced.md"

// fencedFileContent is the content of fencedFileName.
const fencedFileContent = "```go\nx\n```\n"

// oversizedFileName is the file one character longer than GitHub's issue body limit.
const oversizedFileName = "huge.log"

// invalidUTF8FileName is the file holding bytes that are not valid UTF-8.
const invalidUTF8FileName = "binary.bin"

// infixBacktickFileName and edgeBacktickFileName are files whose names hold backticks.
const (
	infixBacktickFileName = "a`b.txt"
	edgeBacktickFileName  = "`c`"
)

// namedFileContent is the content of the backtick-named files.
const namedFileContent = "named\n"

// limitBody is a multibyte --body whose attachments, with it, fill the issue body limit in characters but not in bytes.
const limitBody = "ééé"

// fitFileName and overFileName are the files that hit the issue body limit with limitBody.
// Filed after limitBody, the first makes the body exactly maxIssueBodyRunes characters and the second one more.
const (
	fitFileName  = "fit.log"
	overFileName = "over.log"
)

// limitFillerContent returns multibyte content for the attachment called name.
// Filed after limitBody, it makes the body maxIssueBodyRunes plus extraRunes characters.
func limitFillerContent(name string, extraRunes int) string {
	overhead := utf8.RuneCountInString(limitBody + "\n\n## Attached `" + name + "`\n\n```\n\n```")
	return strings.Repeat("é", maxIssueBodyRunes+extraRunes-overhead)
}

// chdirToReportFile changes the working directory to a fresh temp directory.
// The directory holds every file the constants above name.
func chdirToReportFile(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	files := map[string]string{
		reportFileName:        reportFileContent,
		fencedFileName:        fencedFileContent,
		oversizedFileName:     strings.Repeat("x", maxIssueBodyRunes+1),
		invalidUTF8FileName:   "ok\xff\xfe",
		infixBacktickFileName: namedFileContent,
		edgeBacktickFileName:  namedFileContent,
		fitFileName:           limitFillerContent(fitFileName, 0),
		overFileName:          limitFillerContent(overFileName, 1),
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("os.WriteFile(%s): %v", name, err)
		}
	}
	t.Chdir(dir)
}

// labelsFromBody extracts the "labels" array from a decoded request body as a []string.
// It preserves order.
func labelsFromBody(body map[string]any) []string {
	raw, ok := body["labels"].([]any)
	if !ok {
		return nil
	}
	labels := make([]string, len(raw))
	for i, v := range raw {
		labels[i], _ = v.(string)
	}
	return labels
}

func TestRunCreate_Success(t *testing.T) {
	tiergate.Require(t, 0)
	const issueURL = "https://github.com/Knatte18/loomyard/issues/123"
	const markdownBody = "# Bug Report\n\nThis is a *markdown* body.\nSecond paragraph.\n"
	withNumber := `{"html_url":"` + issueURL + `","number":123}`
	withoutNumber := `{"html_url":"` + issueURL + `"}`

	tests := []struct {
		name       string
		args       []string
		stdin      string
		response   string
		wantTitle  string
		wantLabels []string
		// wantBody is the request's "body" field; nil means the field must be absent.
		wantBody *string
		// wantNumber is the envelope's number; nil means the field must be absent.
		wantNumber *float64
	}{
		{"defaults", []string{"create", "My bug title"}, "", withNumber, "My bug title", []string{"bug"}, nil, new(123.0)},
		// Explicit labels replace the default "bug" and keep the order given.
		{"custom labels replace default", []string{"create", "T", "--label", "enhancement", "--label", "p1"}, "", withNumber, "T", []string{"enhancement", "p1"}, nil, new(123.0)},
		{"body via flag", []string{"create", "T", "-b", "details"}, "", withNumber, "T", []string{"bug"}, new("details"), new(123.0)},
		{"body via stdin", []string{"create", "T", "-b", "-"}, markdownBody, withNumber, "T", []string{"bug"}, new(markdownBody), new(123.0)},
		{"body via file", []string{"create", "T", "--body-file", reportFileName}, "", withNumber, "T", []string{"bug"}, new(reportFileContent), new(123.0)},
		{"body file via stdin", []string{"create", "T", "--body-file", "-"}, markdownBody, withNumber, "T", []string{"bug"}, new(markdownBody), new(123.0)},
		// Body text that names a file only as part of a longer line is filed as text.
		{"body text mentioning a file", []string{"create", "T", "-b", "see " + reportFileName}, "", withNumber, "T", []string{"bug"}, new("see " + reportFileName), new(123.0)},
		// A directory is not a file to refuse, and an empty body is filed as empty rather than omitted.
		{"body text naming a directory", []string{"create", "T", "-b", "."}, "", withNumber, "T", []string{"bug"}, new("."), new(123.0)},
		{"empty body via flag", []string{"create", "T", "-b", ""}, "", withNumber, "T", []string{"bug"}, new(""), new(123.0)},
		// Attachments follow the body in order, each under its base name in a fence longer than any backtick run it holds.
		{"attachments follow the body", []string{"create", "T", "-b", "details\n", "--attach", "./" + reportFileName, "--attach", fencedFileName}, "", withNumber, "T", []string{"bug"},
			new("details\n\n## Attached `" + reportFileName + "`\n\n```\n## What happened\n\nThe report held in a file.\n```" +
				"\n\n## Attached `" + fencedFileName + "`\n\n````\n```go\nx\n```\n````"), new(123.0)},
		{"attachment alone is the body", []string{"create", "T", "--attach", reportFileName}, "", withNumber, "T", []string{"bug"},
			new("## Attached `" + reportFileName + "`\n\n```\n## What happened\n\nThe report held in a file.\n```"), new(123.0)},
		// An empty body adds no blank lines before the first section.
		{"empty body with an attachment", []string{"create", "T", "-b", "", "--attach", reportFileName}, "", withNumber, "T", []string{"bug"},
			new("## Attached `" + reportFileName + "`\n\n```\n## What happened\n\nThe report held in a file.\n```"), new(123.0)},
		// A file name with a backtick is a code span delimited by a longer backtick run, padded at an edge backtick.
		{"attachment names with backticks", []string{"create", "T", "--attach", infixBacktickFileName, "--attach", edgeBacktickFileName}, "", withNumber, "T", []string{"bug"},
			new("## Attached ``a`b.txt``\n\n```\nnamed\n```\n\n## Attached `` `c` ``\n\n```\nnamed\n```"), new(123.0)},
		// A body whose characters total the limit is filed, though its bytes exceed it.
		{"body at the limit in characters", []string{"create", "T", "-b", limitBody, "--attach", fitFileName}, "", withNumber, "T", []string{"bug"},
			new(limitBody + "\n\n## Attached `" + fitFileName + "`\n\n```\n" + limitFillerContent(fitFileName, 0) + "\n```"), new(123.0)},
		// A response that carries no number leaves the envelope's number field absent.
		{"number omitted when response has none", []string{"create", "T"}, "", withoutNumber, "T", []string{"bug"}, nil, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chdirToReportFile(t)
			var captured []requestCapture
			server := newIssueServer(t, http.StatusCreated, tt.response, &captured)
			installGitHubClient(t, server.URL)
			if tt.stdin != "" {
				origStdin := stdin
				stdin = strings.NewReader(tt.stdin)
				t.Cleanup(func() { stdin = origStdin })
			}

			code, stdout := runCLI(t, tt.args...)
			env := envelope.Decode(t, stdout)

			if code != 0 {
				t.Errorf("Execute() exit = %d; want 0\nstdout: %s", code, stdout)
			}
			if !env.OK {
				t.Errorf("envelope ok = %v; want true", env.OK)
			}
			if url, _ := env.Raw["url"].(string); url != issueURL {
				t.Errorf("envelope url = %q; want %q", url, issueURL)
			}
			// JSON numbers decode to float64 in a map[string]any.
			num, hasNumber := env.Raw["number"]
			switch {
			case tt.wantNumber == nil && hasNumber:
				t.Errorf("envelope has number = %v but the response carried none; want number absent", num)
			case tt.wantNumber != nil && num != *tt.wantNumber:
				t.Errorf("envelope number = %v (%T); want %v", num, num, *tt.wantNumber)
			}

			if len(captured) != 1 {
				t.Fatalf("request count = %d; want 1", len(captured))
			}
			got := captured[0]
			if got.method != http.MethodPost {
				t.Errorf("request method = %q; want %q", got.method, http.MethodPost)
			}
			if got.path != "/repos/Knatte18/loomyard/issues" {
				t.Errorf("request path = %q; want %q", got.path, "/repos/Knatte18/loomyard/issues")
			}
			if title, _ := got.body["title"].(string); title != tt.wantTitle {
				t.Errorf("request body title = %q; want %q", title, tt.wantTitle)
			}
			if labels := labelsFromBody(got.body); !slices.Equal(labels, tt.wantLabels) {
				t.Errorf("request body labels = %v; want %v", labels, tt.wantLabels)
			}
			gotBody, hasBody := got.body["body"]
			switch {
			case tt.wantBody == nil && hasBody:
				t.Errorf("request has \"body\" field %v but none was provided", gotBody)
			case tt.wantBody != nil && gotBody != *tt.wantBody:
				t.Errorf("request body \"body\" field = %q; want %q", gotBody, *tt.wantBody)
			}
		})
	}
}

func TestRunCreate_Failure(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name    string
		install func(t *testing.T)
		// wantError is a substring of the envelope error; empty means any non-empty error.
		wantError string
	}{
		{"token not resolvable", func(t *testing.T) { installFailingGitHubClientFactory(t, githubclient.ErrTokenUnresolvable) }, "token"},
		{"non-success response", func(t *testing.T) {
			var captured []requestCapture
			server := newIssueServer(t, http.StatusUnprocessableEntity, `{"message":"Validation Failed"}`, &captured)
			installGitHubClient(t, server.URL)
		}, "Validation Failed"},
		{"network failure", installGitHubClientPointedAtDeadAddress, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Outside every hub, so the check of the report reads no real one.
			t.Chdir(t.TempDir())
			tt.install(t)

			code, stdout := runCLI(t, "create", "T")
			env := envelope.Decode(t, stdout)

			if code != 1 {
				t.Errorf("Execute() exit = %d; want 1\nstdout: %s", code, stdout)
			}
			if env.OK {
				t.Errorf("envelope ok = true; want false")
			}
			if env.Error == "" || !strings.Contains(env.Error, tt.wantError) {
				t.Errorf("error %q does not contain %q", env.Error, tt.wantError)
			}
		})
	}
}

// recordHub makes a hub with the shortname, a board and, unless it is empty, the selfreport.yaml text setting.
// The board holds entries, each one entry's JSON object, and the hub works on the repository quillworks/ledgerfox.
// It records the hub on a machine record of the test's own and returns the hub's path.
func recordHub(t *testing.T, shortname, setting string, entries ...string) string {
	t.Helper()
	t.Setenv(standalonestate.StateHomeEnv, t.TempDir())
	t.Setenv("BOARD_SKIP_GIT", "1")
	hub := boardkit.HubWithBoardConfig(t)
	boardkit.WriteBoard(t, fabriclayout.BoardDir(hub), entries...)
	bolt := fabriclayout.BoltDir(hub)
	hubforge.RecordRepoURL(t, bolt, "https://github.com/quillworks/ledgerfox.git")
	if err := fabricengine.WriteShortname(bolt, shortname); err != nil {
		t.Fatalf("WriteShortname(%q) = %v; want nil", shortname, err)
	}
	if setting != "" {
		if err := os.WriteFile(configengine.ConfigFile(bolt, "selfreport"), []byte(setting), 0o644); err != nil {
			t.Fatalf("write selfreport.yaml = %v; want nil", err)
		}
	}
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		t.Fatalf("UserStateDir() = %v; want nil", err)
	}
	records, err := hubregistry.Open(stateDir)
	if err != nil {
		t.Fatalf("hubregistry.Open() = %v; want nil", err)
	}
	if err := records.Record(hubregistry.Entry{HubPath: hub, Shortname: shortname}); err != nil {
		t.Fatalf("Record(%s) = %v; want nil", shortname, err)
	}
	return hub
}

func TestAgentSession_FilesOnlyWhatItsHubAllows(t *testing.T) {
	tiergate.Require(t, 0)
	const (
		create = "create"
		// proposedCommand holds the exact title and text of the report every row makes.
		proposedCommand = "lym selfreport create --label 'bug' --body-file - -- 'It'\\''s stuck' <<'LYM_ISSUE_END'\n" +
			"It printed:\n```\nLYM_ISSUE\n```\nLYM_ISSUE_END\n"
	)
	tests := []struct {
		name string
		// setting is the hub's selfreport.yaml, empty for none.
		setting string
		strand  string
		verb    string
		// wantError is a part of the refusal; empty wants none.
		wantError string
		// wantIssues is how many issues reach GitHub, and wantNote whether the board gets the note.
		wantIssues int
		wantNote   bool
		// wantFiledBy is the run the note names as its filer, empty for none.
		wantFiledBy string
	}{
		{name: "create with no setting", strand: "ab:friction", verb: create, wantError: `selfreport.agent_issues of its hub is "off"; way forward: give the report to the operator`},
		{name: "create under ask", setting: "agent_issues: ask\n", strand: "ab:some-task:darn", verb: create, wantError: "way forward: run `lym selfreport propose` with the same arguments"},
		{name: "create under send", setting: "agent_issues: send\n", strand: "ab:orch", verb: create, wantIssues: 1},
		{name: "create from a hub the machine does not know", setting: "agent_issues: send\n", strand: "zz:orch", verb: create, wantError: "cannot be read, so nothing is filed"},
		{name: "create under a setting that does not load", setting: "agent_issues: always\n", strand: "ab:orch", verb: create, wantError: "cannot be read, so nothing is filed"},
		{name: "propose under ask", setting: "agent_issues: ask\n", strand: "ab:friction", verb: "propose", wantNote: true},
		{name: "propose from a run", setting: "agent_issues: ask\n", strand: "ab:some-task:darn", verb: "propose", wantNote: true, wantFiledBy: "some-task"},
		{name: "propose from the intake agent", setting: "agent_issues: ask\n", strand: "ab:intake", verb: "propose", wantError: "the intake strand ab:intake's write cannot be judged"},
		{name: "propose with no setting", strand: "ab:friction", verb: "propose", wantError: "way forward: give the report to the operator"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hub := recordHub(t, "ab", tt.setting)
			t.Setenv(agentname.StrandNameEnv, tt.strand)
			var captured []requestCapture
			server := newIssueServer(t, http.StatusCreated, `{"html_url":"https://example.invalid/1","number":1}`, &captured)
			installGitHubClient(t, server.URL)
			args := []string{tt.verb, "It's stuck", "-b", "It printed:\n```\nLYM_ISSUE\n```\n"}

			code, stdout := runCLI(t, args...)

			env := envelope.Decode(t, stdout)
			if env.OK != (tt.wantError == "") || (code == 0) != env.OK || !strings.Contains(env.Error, tt.wantError) {
				t.Errorf("Execute(%v) = %d, %s; want an error containing %q", args, code, stdout, tt.wantError)
			}
			if len(captured) != tt.wantIssues {
				t.Errorf("requests to GitHub = %d; want %d", len(captured), tt.wantIssues)
			}
			board, err := boardengine.OpenHub(hub)
			if err != nil {
				t.Fatalf("OpenHub() = %v; want nil", err)
			}
			if tt.wantNote {
				if again, out := runCLI(t, args...); again != 0 {
					t.Errorf("the second Execute(%v) = %d, %s; want 0", args, again, out)
				}
			}
			notes, err := board.ListTasksFull()
			if err != nil {
				t.Fatalf("ListTasksFull() = %v; want nil", err)
			}
			if !tt.wantNote {
				if len(notes) != 0 {
					t.Errorf("board entries = %d; want none", len(notes))
				}
				return
			}
			if len(notes) != 1 {
				t.Fatalf("board entries = %d; want the one note", len(notes))
			}
			note := notes[0]
			if note.Kind != boardengine.KindNote || !slices.Equal(note.Labels, []string{"user"}) || env.Raw["note"] != note.Slug {
				t.Errorf("entry = %s %q with labels %v; want the user note %v", note.Kind, note.Slug, note.Labels, env.Raw["note"])
			}
			if note.FiledBy != tt.wantFiledBy {
				t.Errorf("note filed by %q; want %q", note.FiledBy, tt.wantFiledBy)
			}
			if !strings.Contains(note.Body, proposedCommand) {
				t.Errorf("note body = %q; want it to hold %q", note.Body, proposedCommand)
			}
		})
	}
}

func TestReport_PrivateContentStaysOutOfThePublicIssue(t *testing.T) {
	tiergate.Require(t, 0)
	const token = "ghp_" + "aB3dE5fG7hJ9kL1mN2pQ4rS6tU8vW0xY1zA2"
	home := filepath.Join(t.TempDir(), "zorblatt")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	private := []struct {
		text string
		kind string
	}{
		{"it printed " + token, "a secret, GitHub token"},
		{"it read " + home + "/notes.md", "a path in a home directory"},
		{"it read /home/somebody/notes.md", "a path in a home directory"},
		{`it read C:\Users\somebody\notes.md`, "a path in a home directory"},
		{"it greeted Zorblatt", "the user's login name"},
		{"it opened ledgerfox-LYMHUB", "the name of the hub's repository"},
		{"it cloned quillworks/other", "the owner of the hub's repository"},
		{"the run invoice-importer hung", "the slug of an entry on the hub's board"},
		{"it wrote " + fabriclayout.RecordsBranchName("invoice-importer") + "/_lym/status.json", "the slug of an entry on the hub's board"},
		{"the package invoice_importer hung", "the slug of an entry on the hub's board"},
		{"InvoiceImporter crashed", "the slug of an entry on the hub's board"},
		{"the invoice importer hung", "the slug of an entry on the hub's board"},
		{"the run invoice-\nimporter hung", "the slug of an entry on the hub's board"},
		{"LedgerfoxClient crashed", "the name of the hub's repository"},
		{"ledgerfox_api crashed", "the name of the hub's repository"},
	}
	// The board's second slug is a word lym's own texts use, and its third one is two of their words with a dash.
	entries := []string{
		`{"id":1,"slug":"invoice-importer","title":"A","kind":"note","labels":["bug"]}`,
		`{"id":2,"slug":"gate","title":"B","kind":"note","labels":["bug"]}`,
		`{"id":3,"slug":"gate-test","title":"C","kind":"note","labels":["bug"]}`,
	}
	attached := filepath.Join(t.TempDir(), "capture.txt")
	// reportWith returns the arguments of a report that holds text in the part called place.
	reportWith := func(t *testing.T, verb, place, text string) []string {
		t.Helper()
		title, body, capture := "Crash", "It crashed.", "a trace"
		switch place {
		case "title":
			title = text
		case "body line 2":
			body = "It crashed.\n" + text
		case "attachment 1 line 2":
			capture = "a trace\n" + text
		}
		if err := os.WriteFile(attached, []byte(capture), 0o600); err != nil {
			t.Fatalf("os.WriteFile(%s): %v", attached, err)
		}
		return []string{verb, title, "-b", body, "--attach", attached}
	}
	places := []string{"title", "body line 2", "attachment 1 line 2"}

	for verb, setting := range map[string]string{"create": "agent_issues: send\n", "propose": "agent_issues: ask\n"} {
		t.Run("an agent's "+verb, func(t *testing.T) {
			hub := recordHub(t, "ab", setting, entries...)
			t.Setenv(agentname.StrandNameEnv, "ab:friction")
			var captured []requestCapture
			server := newIssueServer(t, http.StatusCreated, `{"html_url":"https://example.invalid/1","number":1}`, &captured)
			installGitHubClient(t, server.URL)

			for _, held := range private {
				for _, place := range places {
					_, stdout := runCLI(t, reportWith(t, verb, place, held.text)...)
					env := envelope.Decode(t, stdout)
					wantPlace := place
					if place == "title" && strings.Contains(held.text, "\n") {
						wantPlace = "title line 1"
					}
					if env.OK || !strings.Contains(env.Error, wantPlace+": "+held.kind+" (") || strings.Contains(stdout, token) {
						t.Errorf("%s with %q in the %s = %s; want a refusal naming %s there, without a secret", verb, held.text, place, stdout, held.kind)
					}
				}
			}
			board, err := boardengine.OpenHub(hub)
			if err != nil {
				t.Fatalf("OpenHub() = %v; want nil", err)
			}
			notes, err := board.ListTasksFull()
			if err != nil || len(notes) != len(entries) || len(captured) != 0 {
				t.Errorf("after the refusals: %d board entries, %d requests, error %v; want %d, 0 and nil", len(notes), len(captured), err, len(entries))
			}

			ordinary := "`lym gate test` hung in internal/gatecli/cli.go of Knatte18/loomyard:\n" +
				"error: read /home/<user>/notes.md, src/home/page.go: no such file"
			if code, stdout := runCLI(t, reportWith(t, verb, "body line 2", ordinary)...); code != 0 {
				t.Errorf("%s of an ordinary report = %d, %s; want 0", verb, code, stdout)
			}
		})
	}

	t.Run("the operator's create", func(t *testing.T) {
		t.Setenv(agentname.StrandNameEnv, "")
		t.Chdir(t.TempDir())
		var captured []requestCapture
		server := newIssueServer(t, http.StatusCreated, `{"html_url":"https://example.invalid/1","number":1}`, &captured)
		installGitHubClient(t, server.URL)

		_, stdout := runCLI(t, reportWith(t, "create", "title", private[0].text)...)
		if env := envelope.Decode(t, stdout); env.OK || len(captured) != 0 || strings.Contains(stdout, token) {
			t.Errorf("create with a secret = %s after %d requests; want a refusal without the secret and no request", stdout, len(captured))
		}
		_, stdout = runCLI(t, reportWith(t, "create", "title", "it read /home/somebody/notes.md")...)
		env := envelope.Decode(t, stdout)
		if warnings, _ := env.Raw["warnings"].([]any); !env.OK || len(captured) != 1 || len(warnings) != 1 {
			t.Errorf("create with a home path = %s after %d requests; want one warning and one request", stdout, len(captured))
		}
	})
}

func TestCommand_RefusedBeforeTransport(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name       string
		args       []string
		wantExit   int
		wantOutput string
	}{
		{"bare lists create", nil, 0, "create"},
		{"unknown subcommand", []string{"bogus"}, 1, "unknown subcommand"},
		{"too few args", []string{"create"}, 1, "accepts 1 arg"},
		{"too many args", []string{"create", "a", "b"}, 1, "accepts 1 arg"},
		{"body text naming an existing file", []string{"create", "T", "-b", reportFileName}, 1, `pass --body-file \"` + reportFileName + `\"`},
		{"body text naming an existing file with padding", []string{"create", "T", "-b", " " + reportFileName + "\n"}, 1, `pass --body-file \"` + reportFileName + `\"`},
		{"body and body file together", []string{"create", "T", "-b", "x", "--body-file", reportFileName}, 1, "[body body-file]"},
		{"missing body file", []string{"create", "T", "--body-file", "missing.md"}, 1, "failed to read --body-file"},
		{"missing attachment", []string{"create", "T", "--attach", "missing.txt"}, 1, "failed to read --attach"},
		{"attachment over the body limit", []string{"create", "T", "--attach", oversizedFileName}, 1, "over GitHub's limit of " + strconv.Itoa(maxIssueBodyRunes)},
		{"body and attachment one character over the limit", []string{"create", "T", "-b", limitBody, "--attach", overFileName}, 1,
			"is " + strconv.Itoa(maxIssueBodyRunes+1) + " characters, over GitHub's limit"},
		{"attachment not valid UTF-8", []string{"create", "T", "--attach", invalidUTF8FileName}, 1, "is not valid UTF-8"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chdirToReportFile(t)
			var captured []requestCapture
			server := newIssueServer(t, http.StatusCreated, `{"html_url":"https://example.invalid/1","number":1}`, &captured)
			installGitHubClient(t, server.URL)

			code, stdout := runCLI(t, tt.args...)

			if code != tt.wantExit {
				t.Errorf("Execute(%v) exit = %d; want %d\nstdout: %s", tt.args, code, tt.wantExit, stdout)
			}
			if !strings.Contains(stdout, tt.wantOutput) {
				t.Errorf("output does not contain %q; stdout: %q", tt.wantOutput, stdout)
			}
			if len(captured) != 0 {
				t.Errorf("request count = %d; want 0", len(captured))
			}
		})
	}
}
