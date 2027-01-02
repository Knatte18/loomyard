// Package githublive gives a test its client for real GitHub.
// It keeps a used-up quota or a fault at GitHub from reading as a verdict on the code.
//
// The client reads with the machine's GitHub login where one is found and GitHub accepts it, and anonymously elsewhere.
// Every process behind one public address shares GitHub's small quota for anonymous reads.
// A login has a far larger quota of its own.
// A test that meets a used-up quota waits for its reset when its time allows.
// Otherwise it fails with a notice that it gives no verdict, and is never skipped.
// A test that fails after GitHub answered it with a server error, or did not answer, prints such a notice too.
// A test that had already failed by then prints none for that fault.
//
// Finding the login may start the `gh` program, for a bounded time.
// Bound: a login `gh` keeps under a configuration directory that XDG_CONFIG_HOME names is not found.
package githublive

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/go-github/v75/github"

	"github.com/Knatte18/loomyard/internal/githubclient"
	"github.com/Knatte18/loomyard/internal/noverdict"
)

const (
	// requestsNeeded is the number of requests a quota must have left for a test to start.
	requestsNeeded = 20
	// quotaReadTimeout bounds the read of the quotas.
	quotaReadTimeout = 30 * time.Second
	// testTime is the time a test keeps for itself after a wait.
	testTime = time.Minute
	// quotaPath is the path of GitHub's own report of the quotas, which counts against none.
	quotaPath = "/rate_limit"
)

// Client returns a client for real GitHub, and whether it reads with a login.
// A login GitHub refuses counts as none.
// It first waits for the reset of a quota with too few requests left, and fails t when t has no time for that wait.
// t is a top-level test that is not parallel.
func Client(t *testing.T) (client *github.Client, loggedIn bool) {
	t.Helper()
	nameLoginDirectory(t)
	watch := &answerWatch{failed: t.Failed}
	client, loggedIn = clientOver(t, watch)
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		if fault := watch.lastFault(); fault != "" {
			t.Log(noverdict.Line(noverdict.ServiceDown, t.Name(), fault))
		} else if reset, spent := watch.spentUntil(); spent {
			t.Log(noverdict.Line(noverdict.QuotaUsedUp, t.Name(), describeQuota(loggedIn, reset)))
		}
	})
	awaitQuota(t, client, loggedIn)
	// A fault the setup got past cannot be why the test fails later.
	watch.forgetFault()
	return client, loggedIn
}

// nameLoginDirectory points `gh` at the user's own configuration directory.
// The test main moves XDG_CONFIG_HOME, which would hide a login `gh` keeps in a file there.
func nameLoginDirectory(t *testing.T) {
	t.Helper()
	const variable = "GH_CONFIG_DIR"
	if os.Getenv(variable) != "" {
		return
	}
	if appData := os.Getenv("AppData"); appData != "" {
		t.Setenv(variable, filepath.Join(appData, "GitHub CLI"))
	} else if home, err := os.UserHomeDir(); err == nil {
		t.Setenv(variable, filepath.Join(home, ".config", "gh"))
	}
}

// clientOver returns a client whose requests go through watch, and whether it reads with a login.
// A login GitHub refuses counts as none.
func clientOver(t *testing.T, watch *answerWatch) (client *github.Client, loggedIn bool) {
	t.Helper()
	over := &http.Client{Transport: watch}
	err := githubclient.CheckToken()
	if errors.Is(err, githubclient.ErrTokenUnresolvable) {
		return github.NewClient(over), false
	}
	if err == nil {
		client, err = githubclient.NewWithBaseURL("", over)
	}
	if err != nil {
		t.Fatalf("githublive: open a client with the machine's GitHub login: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), quotaReadTimeout)
	defer cancel()
	// A token that resolves may still be revoked. Any other failure shows again when the quotas are awaited.
	_, _, err = client.RateLimit.Get(ctx)
	if errors.Is(err, githubclient.ErrTokenRejected) || githubclient.StatusCode(err) == http.StatusUnauthorized {
		t.Logf("githublive: GitHub refused the machine's login, so the test reads anonymously: %v", err)
		return github.NewClient(over), false
	}
	return client, true
}

// awaitQuota waits until each quota the client reads under has enough requests left.
// It fails t with the notice when the wait would outlast t's deadline.
func awaitQuota(t *testing.T, client *github.Client, loggedIn bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), quotaReadTimeout)
	defer cancel()
	limits, _, err := client.RateLimit.Get(ctx)
	if err != nil {
		t.Fatalf("githublive: read GitHub's quotas: %v", err)
	}
	rates := []*github.Rate{limits.GetCore()}
	// GitHub gives anonymous callers no GraphQL quota at all.
	if loggedIn {
		rates = append(rates, limits.GetGraphQL())
	}
	var reset time.Time
	for _, rate := range rates {
		if rate != nil && rate.Remaining < requestsNeeded && rate.Reset.After(reset) {
			reset = rate.Reset.Time
		}
	}
	wait := time.Until(reset) + time.Second
	if reset.IsZero() || wait <= 0 {
		return
	}
	if deadline, bounded := t.Deadline(); bounded && wait+testTime > time.Until(deadline) {
		t.Fatal(noverdict.Line(noverdict.QuotaUsedUp, t.Name(), describeQuota(loggedIn, reset)))
	}
	t.Logf("githublive: %s; waiting %s for the reset", describeQuota(loggedIn, reset), wait.Round(time.Second))
	time.Sleep(wait)
}

// describeQuota says which quota is used up and when it resets, a zero reset being an unknown one.
func describeQuota(loggedIn bool, reset time.Time) string {
	reader := "anonymous reads from this address"
	if loggedIn {
		reader = "this machine's GitHub login"
	}
	when := "at a time GitHub did not name"
	if !reset.IsZero() {
		when = "at " + reset.UTC().Format(time.RFC3339)
	}
	return fmt.Sprintf("GitHub's quota for %s resets %s", reader, when)
}

// answerWatch passes each request on and notes a used-up quota, a server error and a request with no whole answer.
// It is safe for concurrent use when failed is.
type answerWatch struct {
	// failed reports whether the test has failed.
	failed func() bool

	mu    sync.Mutex
	spent bool
	// reset is when the quota resets, zero when the answer did not say.
	reset time.Time
	// fault describes the last fault noted, empty when there is none.
	fault string
}

// RoundTrip implements http.RoundTripper.
func (w *answerWatch) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := w.passOn(req)
	if err != nil {
		w.noteNoAnswer(req, err)
		return nil, err
	}
	if githubclient.IsTransient(&github.ErrorResponse{Response: resp}) {
		w.noteFault(fmt.Sprintf("GitHub answered %d to %s %s", resp.StatusCode, req.Method, req.URL.Path))
	}
	resp.Body = &watchedBody{ReadCloser: resp.Body, watch: w, req: req}
	return resp, nil
}

// watchedBody is an answer's body that notes on watch a read that breaks off.
type watchedBody struct {
	io.ReadCloser
	watch *answerWatch
	req   *http.Request
}

// Read implements io.Reader.
func (b *watchedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && !errors.Is(err, io.EOF) {
		b.watch.noteNoAnswer(b.req, err)
	}
	return n, err
}

// noteNoAnswer notes that req got no whole answer for err.
// An err that a later try would meet again, such as a refused certificate, is none of GitHub's faults and is not noted.
func (w *answerWatch) noteNoAnswer(req *http.Request, err error) {
	if githubclient.IsTransient(&url.Error{Op: req.Method, URL: req.URL.String(), Err: err}) {
		w.noteFault(fmt.Sprintf("GitHub gave no whole answer to %s %s: %v", req.Method, req.URL.Path, err))
	}
}

// noteFault notes fault, unless the test has already failed for another reason.
func (w *answerWatch) noteFault(fault string) {
	if w.failed() {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.fault = strings.Join(strings.Fields(fault), " ")
}

// lastFault returns the last fault noted, on one line, and "" when there is none.
func (w *answerWatch) lastFault() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.fault
}

// forgetFault drops the fault noted so far.
func (w *answerWatch) forgetFault() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.fault = ""
}

// passOn sends req and returns its answer, and notes one that says a quota is used up.
func (w *answerWatch) passOn(req *http.Request) (*http.Response, error) {
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	retryAfter := resp.Header.Get("Retry-After")
	refused := resp.StatusCode == http.StatusForbidden || resp.StatusCode == http.StatusTooManyRequests
	// The client library refuses the next request itself once an answer leaves none, so such an answer counts too.
	usedUp := resp.Header.Get("X-Ratelimit-Remaining") == "0" && !strings.HasSuffix(req.URL.Path, quotaPath)
	secondary := false
	if refused && !usedUp && retryAfter == "" {
		if secondary, err = namesSecondaryLimit(resp); err != nil {
			return nil, err
		}
	}
	if !usedUp && !secondary && !(refused && retryAfter != "") {
		return resp, nil
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.spent = true
	if secondary {
		// The answer's reset header is the primary quota's, which is not the one used up.
		w.reset = time.Time{}
	} else if seconds, err := strconv.Atoi(retryAfter); err == nil {
		w.reset = time.Now().Add(time.Duration(seconds) * time.Second)
	} else if epoch, err := strconv.ParseInt(resp.Header.Get("X-Ratelimit-Reset"), 10, 64); err == nil {
		w.reset = time.Unix(epoch, 0)
	}
	return resp, nil
}

// namesSecondaryLimit reports whether the body of resp links to GitHub's documentation of its secondary rate limits.
// It leaves resp with a body that reads the same.
func namesSecondaryLimit(resp *http.Response) (bool, error) {
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		return false, fmt.Errorf("githublive: read GitHub's refusal: %w", err)
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return bytes.Contains(body, []byte("secondary-rate-limits")) || bytes.Contains(body, []byte("#abuse-rate-limits")), nil
}

// spentUntil reports whether an answer said a quota was used up, and when that quota resets.
func (w *answerWatch) spentUntil() (reset time.Time, spent bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.reset, w.spent
}
