//go:build linux

// actions_linux_integration_test.go drives the header switches and the inbox actions of the built `lym view serve`.
// Both run against one hubforge hub that holds two halted runs.

package viewcli

import (
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubview"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/formkit"
	"github.com/Knatte18/loomyard/internal/testkit/lymbin"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// serverLog collects a server's output, and is safe to read while the server writes it.
type serverLog struct {
	mu   sync.Mutex
	text strings.Builder
}

// Write implements io.Writer.
func (l *serverLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.Write(p)
}

// String returns the output so far.
func (l *serverLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.text.String()
}

// startBuiltServer runs bin's `view serve` with a state home of its own.
// It returns the server's state record once it listens, and its output.
// The server's children push nothing and keep the board out of git, so none leaves a detached process behind.
// The server runs unnamed unless env names it.
// The server is stopped when the test ends.
func startBuiltServer(t *testing.T, bin, stateHome string, env []string, args ...string) (hubview.State, *serverLog) {
	t.Helper()
	cmd := execkit.Command(bin, append([]string{"view", "serve"}, args...)...)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), standalonestate.StateHomeEnv+"="+stateHome, agentname.StrandNameEnv+"=",
		"FABRIC_SKIP_PUSH=1", "BOARD_SKIP_GIT=1")
	cmd.Env = append(cmd.Env, env...)
	log := &serverLog{}
	cmd.Stdout, cmd.Stderr = log, log
	cmd.WaitDelay = 10 * time.Second
	if err := cmd.Start(); err != nil {
		t.Fatalf("start lym view serve: %v", err)
	}
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		_ = cmd.Wait()
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-ended:
		case <-time.After(time.Minute):
			_ = cmd.Process.Kill()
			<-ended
		}
		if t.Failed() {
			t.Logf("lym view serve:\n%s", log.String())
		}
	})

	paths := hubview.Paths(filepath.Join(stateHome, "lym"))
	var st hubview.State
	if !pollkit.Until(time.Minute, 20*time.Millisecond, func() bool {
		var found bool
		var err error
		st, found, err = hubview.ReadState(paths)
		if err != nil {
			t.Fatalf("ReadState: %v", err)
		}
		if found {
			return true
		}
		select {
		case <-ended:
			t.Fatalf("lym view serve ended before it wrote its state:\n%s", log.String())
		default:
		}
		return false
	}) {
		t.Fatal("lym view serve wrote no state within a minute")
	}
	return st, log
}

// postAction posts form to target of the server st describes, or gets target when form is nil.
// It returns the status and the unescaped body.
func postAction(t *testing.T, st hubview.State, target string, form url.Values) (int, string) {
	t.Helper()
	method := http.MethodGet
	if form != nil {
		method = http.MethodPost
	}
	origin := "http://127.0.0.1:" + strconv.Itoa(st.Port)
	request, err := http.NewRequest(method, origin+target, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("build the request: %v", err)
	}
	request.AddCookie(&http.Cookie{Name: hubview.CookieName(st.Port), Value: st.Token})
	request.Header.Set("Origin", origin)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response, err := (&http.Client{Timeout: 2 * time.Minute}).Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", method, target, err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("%s %s: read the body: %v", method, target, err)
	}
	return response.StatusCode, html.UnescapeString(string(body))
}

func TestViewHalts_HeaderSwitchesAndInboxActionsAct(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	if err := fabricengine.WriteShortname(fabriclayout.BoltDir(hub.Path), "halts"); err != nil {
		t.Fatal(err)
	}
	mine := seedHaltedRun(t, hub, "mine", stopclass.ClassOperatorStep)
	held := seedHaltedRun(t, hub, "held", stopclass.ClassRowDefect)

	// The header's switches leave the hub's level and halts as they found them.
	checkHeaderSwitches(t, hub)
	if t.Failed() {
		return
	}
	checkInboxActions(t, hub, mine, held)
}

// checkInboxActions posts actions the server turns down itself to a server of its own, handed hub.
// It also posts one the verb refuses and one the verb carries out.
// hub's shortname is halts, its run of slug mine halts for the operator and its run of slug held for others.
// mine and held are the names those runs show under.
// It records two asks on the run of slug mine and answers the second.
func checkInboxActions(t *testing.T, hub *hubforge.Hub, mine, held string) {
	t.Helper()

	bin := lymbin.Build(t)
	pair, err := lymcwd.NamedWorktree(hub.Path, "mine")
	if err != nil {
		t.Fatal(err)
	}
	files := burlerengine.ParentReviewFilesOf(pair.AnchorPath())
	for round := 1; round <= 2; round++ {
		ask, err := burlerengine.RecordParentAsk(files, burlerengine.ParentAsk{
			Round: round, State: burlerengine.ParentAskPendingPost, AskedAt: time.Now(), Deadline: time.Now().Add(time.Hour),
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := burlerengine.MarkParentAskPosted(files, ask.Number); err != nil {
			t.Fatal(err)
		}
	}

	stateHome := t.TempDir()
	st, _ := startBuiltServer(t, bin, stateHome, nil)
	if status, body := postAction(t, st, hubview.HubsRoute, url.Values{hubview.HubsPathField: {hub.Path}}); status != http.StatusNoContent {
		t.Fatalf("hand the hub = %d, %s", status, body)
	}
	paths := hubview.Paths(filepath.Join(stateHome, "lym"))
	outcomes := func() []hubview.ActionOutcome {
		t.Helper()
		record, _, err := hubview.ReadState(paths)
		if err != nil {
			t.Fatal(err)
		}
		return record.Outcomes
	}
	inbox := func() string {
		t.Helper()
		status, body := postAction(t, st, "/h/halts/p/inbox?l=now&w=8&h=4", nil)
		if status != http.StatusOK {
			t.Fatalf("inbox = %d, %s", status, body)
		}
		return body
	}

	panel := inbox()
	operator, others, found := strings.Cut(panel, "Halts others settle</h4>")
	if !found || !strings.Contains(operator, "<b>"+mine+"</b>") || !strings.Contains(operator, "/h/halts/a/resume") ||
		!strings.Contains(others, "<b>"+held+"</b>") || strings.Contains(others, "<form") {
		t.Errorf("inbox = %s; want %s with its forms among the operator's halts and %s with none among the held", panel, mine, held)
	}

	noAsk := func(number string) string {
		return "the run mine has no open ask " + number + " that takes an answer, which only its latest ask does; refresh the page for it"
	}
	for _, tt := range []struct {
		slug, ask, want string
	}{
		{"no-such-run", "2", "no asks item of the run no-such-run waits now; refresh the page for the items that do"},
		{"mine", "9", noAsk("9")},
		{"mine", "1", noAsk("1")},
	} {
		status, body := postAction(t, st, "/h/halts/a/answer",
			url.Values{"slug": {tt.slug}, "ask": {tt.ask}, "satisfied": {"1"}})
		if want := `<span class="cause">` + tt.want + `</span>`; status != http.StatusUnprocessableEntity || body != want {
			t.Errorf("answer %s ask %s = %d, %q; want 422, %q", tt.slug, tt.ask, status, body, want)
		}
	}
	if got := outcomes(); len(got) != 0 {
		t.Errorf("outcomes after refused arguments = %+v; want none, since no child ran", got)
	}

	status, body := postAction(t, st, "/h/halts/a/decision",
		url.Values{"slug": {"mine"}, "title": {"t"}, "decision": {"d"}, "rationale": {"r"}})
	got := outcomes()
	if status != http.StatusUnprocessableEntity || len(got) != 1 || got[0].Refusal == "" ||
		strings.Contains(got[0].Refusal, "gave no refusal") || !strings.Contains(body, got[0].Refusal) {
		t.Fatalf("decision = %d, %s, outcomes %+v; want 422 with the verb's refusal", status, body, got)
	}
	if panel := inbox(); !strings.Contains(panel, "<b>"+mine+"</b>") || !strings.Contains(panel, got[0].Refusal) {
		t.Errorf("inbox after the refusal = %s; want the halt still listed with %q under it", panel, got[0].Refusal)
	}

	status, body = postAction(t, st, "/h/halts/a/answer", url.Values{
		"slug": {"mine"}, "ask": {"2"},
		"change": {"rename the flag", "drop the blank line"}, "severity": {"BLOCKING", "NIT"},
	})
	if status != http.StatusOK {
		t.Fatalf("answer of ask 2 = %d, %s; want 200", status, body)
	}
	report, err := burlerengine.ReadParentReport(files.ReportPath(2))
	if err != nil {
		t.Fatal(err)
	}
	var findings []string
	for _, finding := range report.Findings {
		findings = append(findings, string(finding.Severity)+" "+finding.Change)
	}
	if want := "BLOCKING rename the flag|NIT drop the blank line"; strings.Join(findings, "|") != want {
		t.Errorf("report findings = %q; want %q", findings, want)
	}
	checkSettingWrites(t, st)
}

// checkSettingWrites sets a config key through the form its page draws, and takes the value away again.
// The server of st holds the hub of shortname halts, which has no value of its own for the key.
func checkSettingWrites(t *testing.T, st hubview.State) {
	t.Helper()

	form := func(action string) (url.Values, bool) {
		t.Helper()
		status, body := postAction(t, st, "/h/halts/p/settings?l=settings&w=12&h=11&settings-module=slack", nil)
		if status != http.StatusOK {
			t.Fatalf("settings = %d, %s", status, body)
		}
		for _, form := range formkit.Parse(body) {
			if form.Action == "/h/halts/a/"+action {
				return form.Values, true
			}
		}
		return nil, false
	}
	send := func(action string, values url.Values) {
		t.Helper()
		if status, body := postAction(t, st, "/h/halts/a/"+action, values); status != http.StatusOK {
			t.Fatalf("%s %v = %d, %s; want 200", action, values, status, body)
		}
	}

	drawn, _ := form("setting-set")
	shipped := drawn.Get("value")
	if _, found := form("setting-reset"); found || shipped == "" || shipped == "47" {
		t.Fatalf("slack form = %v, reset offered %t; want the shipped minutes with no reset", drawn, found)
	}
	drawn.Set("value", "47")
	send("setting-set", drawn)
	drawn, _ = form("setting-set")
	reset, found := form("setting-reset")
	if drawn.Get("value") != "47" || !found {
		t.Fatalf("slack form after the set = %v, reset offered %t; want 47 with a reset", drawn, found)
	}
	send("setting-reset", reset)
	if drawn, _ = form("setting-set"); drawn.Get("value") != shipped {
		t.Errorf("slack form after the reset = %v; want the shipped %s", drawn, shipped)
	}
}
