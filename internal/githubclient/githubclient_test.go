// githubclient_test.go is the hermetic, table-driven test suite for the package:
// the token chain, the on-disk cache, the authenticating RoundTripper, and the client's route inside a tent.
// Every case redirects the cache, which lives in the credential directory, to a t.TempDir() through t.Setenv.
// Every case reaches `gh` only through its injected seam.
// The Windows-only permissions test lives in githubclient_windows_test.go.
// No test here calls t.Parallel, since t.Setenv edits the process-global environment.
// Both files share the helpers declared below:
// setCacheDir, seedCacheFile, withFakeGHAuthToken, capturedRequest, and newScriptedServer.

package githubclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// setCacheDir redirects the token cache to dir.
// It sets both variables cacheDir consults, LOCALAPPDATA and XDG_CONFIG_HOME, on every platform.
// cacheDir reads only the one its own platform branch consults, so the redirect holds everywhere.
// Every test in this file calls it, directly or through seedCacheFile, before touching anything else,
// so the operator's credential file is never read or written.
func setCacheDir(t *testing.T, dir string) {
	t.Helper()
	t.Setenv("LOCALAPPDATA", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_STATE_HOME", dir)
}

// seedCacheFile writes a cache file with the given token and resolved-at time directly.
// Tests use it to set an age, such as one past the freshness TTL, that the cache writer cannot produce.
// The writer always stamps the current time.
func seedCacheFile(t *testing.T, token string, resolvedAt time.Time) {
	t.Helper()

	dir, ok := cacheDir()
	if !ok {
		t.Fatal("cacheDir() ok = false; call setCacheDir before seedCacheFile")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatalf("MkdirAll(%s): %v", dir, err)
	}

	creds := cachedCredentials{Token: token, ResolvedAt: resolvedAt.UTC().Format(time.RFC3339)}
	data, err := json.Marshal(&creds)
	if err != nil {
		t.Fatalf("marshal seed cache: %v", err)
	}

	path := filepath.Join(dir, credentialFileName)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("WriteFile(%s): %v", path, err)
	}
}

// withFakeGHAuthToken replaces the package-level runGHAuthToken seam with fn for the test's duration.
// It restores the original when the test ends.
// Tests reach the `gh auth token` shell-out through this seam, so no test spawns a real gh process.
func withFakeGHAuthToken(t *testing.T, fn func(ctx context.Context) (string, error)) {
	t.Helper()
	orig := runGHAuthToken
	runGHAuthToken = fn
	t.Cleanup(func() { runGHAuthToken = orig })
}

// capturedRequest records the parts of an incoming request a transport test
// cares about: the Authorization header it was sent with and its body.
type capturedRequest struct {
	authHeader string
	body       []byte
}

// newScriptedServer returns an httptest server that replies with the status codes in statuses, one per request in order.
// A request beyond len(statuses) gets the last entry again.
// Every request it receives is appended to captured as a capturedRequest.
func newScriptedServer(t *testing.T, statuses []int, captured *[]capturedRequest) *httptest.Server {
	t.Helper()

	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)

		mu.Lock()
		idx := len(*captured)
		*captured = append(*captured, capturedRequest{authHeader: r.Header.Get("Authorization"), body: body})
		mu.Unlock()

		status := statuses[len(statuses)-1]
		if idx < len(statuses) {
			status = statuses[idx]
		}
		w.WriteHeader(status)
	}))
	t.Cleanup(server.Close)
	return server
}

// TestResolveToken_Chain covers the full resolution order end to end.
// Env vars always win over the cache, and GH_TOKEN comes before GITHUB_TOKEN.
// A fresh cache entry is used when both env vars are empty, and a stale one is not.
// An unresolvable token surfaces as ErrTokenUnresolvable with an empty token.
// With an area token file installed that file is the only source.
func TestResolveToken_Chain(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name           string
		ghTokenEnv     string
		githubTokenEnv string
		seedToken      string // empty means no cache file is seeded
		cacheAge       time.Duration
		ghCLIToken     string
		ghCLIErr       error
		wantToken      string
		wantSource     tokenSource
		wantErr        bool
	}{
		{
			name:           "GH_TOKEN wins over GITHUB_TOKEN and a fresh cache",
			ghTokenEnv:     "gh-token-value",
			githubTokenEnv: "github-token-value",
			seedToken:      "cached-token",
			cacheAge:       time.Minute,
			wantToken:      "gh-token-value",
			wantSource:     sourceGHTokenEnv,
		},
		{
			name:           "GITHUB_TOKEN used when GH_TOKEN is empty",
			githubTokenEnv: "github-token-value",
			seedToken:      "cached-token",
			cacheAge:       time.Minute,
			wantToken:      "github-token-value",
			wantSource:     sourceGitHubTokenEnv,
		},
		{
			name:       "fresh cache used when both env vars are empty",
			seedToken:  "cached-token",
			cacheAge:   time.Minute,
			wantToken:  "cached-token",
			wantSource: sourceCache,
		},
		{
			name:       "cache past its TTL falls through to gh CLI",
			seedToken:  "stale-cached-token",
			cacheAge:   13 * time.Hour,
			ghCLIToken: "gh-cli-token",
			wantToken:  "gh-cli-token",
			wantSource: sourceGHCLI,
		},
		{
			name:       "no cache falls through to gh CLI",
			ghCLIToken: "gh-cli-token",
			wantToken:  "gh-cli-token",
			wantSource: sourceGHCLI,
		},
		{
			name:     "gh CLI failure is unresolvable",
			ghCLIErr: errors.New("gh: not logged in to any GitHub hosts"),
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setCacheDir(t, t.TempDir())
			t.Setenv("GH_TOKEN", tt.ghTokenEnv)
			t.Setenv("GITHUB_TOKEN", tt.githubTokenEnv)

			if tt.seedToken != "" {
				seedCacheFile(t, tt.seedToken, time.Now().Add(-tt.cacheAge))
			}

			withFakeGHAuthToken(t, func(ctx context.Context) (string, error) {
				return tt.ghCLIToken, tt.ghCLIErr
			})

			gotToken, gotSource, err := resolveToken()

			if tt.wantErr {
				if !errors.Is(err, ErrTokenUnresolvable) {
					t.Fatalf("resolveToken() error = %v; want ErrTokenUnresolvable", err)
				}
				if gotToken != "" || gotSource != sourceUnknown {
					t.Errorf("resolveToken() = (%q, %v); want (\"\", sourceUnknown) alongside the error", gotToken, gotSource)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolveToken() error = %v; want nil", err)
			}
			if gotToken != tt.wantToken {
				t.Errorf("resolveToken() token = %q; want %q", gotToken, tt.wantToken)
			}
			if gotSource != tt.wantSource {
				t.Errorf("resolveToken() source = %v; want %v", gotSource, tt.wantSource)
			}
		})
	}

	// installAreaFile installs path as the area token file, with an environment token and a gh seam that must go unused.
	installAreaFile := func(t *testing.T, path string) {
		t.Helper()
		setCacheDir(t, t.TempDir())
		t.Setenv("GH_TOKEN", "gh-token-value")
		t.Setenv("GITHUB_TOKEN", "")
		withFakeGHAuthToken(t, func(context.Context) (string, error) {
			t.Error("resolveToken() ran gh with an area token file installed")
			return "gh-cli-token", nil
		})
		InstallAreaToken(path)
		t.Cleanup(func() { InstallAreaToken("") })
	}

	t.Run("an area token file is the token", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "token")
		if err := os.WriteFile(path, []byte("area-token\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		installAreaFile(t, path)

		gotToken, gotSource, err := resolveToken()
		if err != nil || gotToken != "area-token" || gotSource != sourceAreaFile {
			t.Errorf("resolveToken() = (%q, %v, %v); want (%q, sourceAreaFile, nil)", gotToken, gotSource, err, "area-token")
		}
	})

	t.Run("a missing area token file is unresolvable", func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "token")
		installAreaFile(t, path)

		gotToken, gotSource, err := resolveToken()
		if !errors.Is(err, ErrTokenUnresolvable) || !strings.Contains(err.Error(), path) {
			t.Fatalf("resolveToken() error = %v; want ErrTokenUnresolvable naming %s", err, path)
		}
		if gotToken != "" || gotSource != sourceUnknown {
			t.Errorf("resolveToken() = (%q, %v); want (\"\", sourceUnknown) alongside the error", gotToken, gotSource)
		}
	})
}

// TestCacheDirRedirection_HonoursOverride asserts that the redirection works rather than assuming it.
// Pointing the environment at an empty temp dir must resolve cacheDir to the credential directory under that temp dir.
// That is the directory CredentialDir returns, and the cache misses there.
// It must never silently fall back to a real user path.
// A relative XDG_STATE_HOME is ignored in favour of the credential directory under HOME.
//
//testtiming:keep pins that the cache redirection resolves under the temp dir rather than a real user path, which no other test asserts directly
func TestCacheDirRedirection_HonoursOverride(t *testing.T) {
	tiergate.Require(t, 0)
	dir := t.TempDir()
	setCacheDir(t, dir)

	gotDir, ok := cacheDir()
	if !ok {
		t.Fatal("cacheDir() ok = false; want true once LOCALAPPDATA is set")
	}
	if !isUnder(dir, gotDir) {
		t.Fatalf("cacheDir() = %q; want a path under the redirected temp dir %q -- resolution must never silently fall back to a real user path", gotDir, dir)
	}

	if tok, ok := readCachedToken(); ok {
		t.Errorf("readCachedToken() = (%q, true) for an empty redirected cache dir; want a miss", tok)
	}

	credDir, err := CredentialDir()
	if err != nil || credDir != gotDir {
		t.Errorf("CredentialDir() = (%q, %v); want the cache directory (%q, nil)", credDir, err, gotDir)
	}
	if want := filepath.Join(dir, "lym", "lym-credentials"); gotDir != want {
		t.Errorf("cacheDir() = %q; want %q", gotDir, want)
	}

	if runtime.GOOS == "windows" {
		t.Skip("Windows resolves the credential directory from LOCALAPPDATA alone")
	}
	// A relative XDG_STATE_HOME is ignored, as the XDG Base Directory specification requires.
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "relative-state")
	credDir, err = CredentialDir()
	if want := filepath.Join(home, ".local", "state", "lym", "lym-credentials"); err != nil || credDir != want {
		t.Errorf("CredentialDir() under a relative XDG_STATE_HOME = (%q, %v); want (%q, nil)", credDir, err, want)
	}
}

// isUnder reports whether candidate is base itself or a path beneath it.
func isUnder(base, candidate string) bool {
	rel, err := filepath.Rel(base, candidate)
	if err != nil {
		return false
	}
	return rel == "." || !strings.HasPrefix(rel, "..")
}

// TestNew_InsideATentUsesThePolicyRoute pins the client's route inside a tent.
// Requests go to the base URL LYM_GITHUB_API_URL names with no Authorization header and with no gh run.
// That holds whatever token variable is set.
// With that variable unset every call fails with ErrNoTentRoute and sends nothing.
func TestNew_InsideATentUsesThePolicyRoute(t *testing.T) {
	tiergate.Require(t, 0)
	setCacheDir(t, t.TempDir())
	t.Setenv(tenting.InsideEnv, "1")
	t.Setenv("GH_TOKEN", "env-token")
	t.Setenv("GITHUB_TOKEN", "")
	withFakeGHAuthToken(t, func(context.Context) (string, error) {
		t.Error("gh ran inside a tent")
		return "gh-cli-token", nil
	})

	var mu sync.Mutex
	var paths, authHeaders []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		authHeaders = append(authHeaders, r.Header.Get("Authorization"))
		mu.Unlock()
		_, _ = io.WriteString(w, `{"login":"octo"}`)
	}))
	t.Cleanup(server.Close)

	t.Setenv(APIURLEnv, server.URL+"/route/")
	client, err := New()
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	login, err := Login(t.Context(), client)
	if err != nil || login != "octo" {
		t.Fatalf("Login() = (%q, %v); want (%q, nil)", login, err, "octo")
	}
	mu.Lock()
	if len(paths) != 1 || paths[0] != "/route/user" || authHeaders[0] != "" {
		t.Errorf("server saw paths %q with Authorization %q; want one request to /route/user with no Authorization", paths, authHeaders)
	}
	mu.Unlock()

	t.Setenv(APIURLEnv, "")
	client, err = New()
	if err != nil {
		t.Fatalf("New() with %s unset: error = %v", APIURLEnv, err)
	}
	if login, err := Login(t.Context(), client); !errors.Is(err, ErrNoTentRoute) {
		t.Errorf("Login() with %s unset = (%q, %v); want an error matching ErrNoTentRoute", APIURLEnv, login, err)
	}
	mu.Lock()
	if len(paths) != 1 {
		t.Errorf("server saw %d requests in all; want the one before %s was unset", len(paths), APIURLEnv)
	}
	mu.Unlock()
}

// TestReadCachedToken_MalformedFileIsMiss covers every way the on-disk file can break the two-field schema.
// Each such file is a cache miss, never a fatal error.
// A foreign or worn-out file therefore never blocks resolution.
func TestReadCachedToken_MalformedFileIsMiss(t *testing.T) {
	tiergate.Require(t, 0)
	freshTimestamp := time.Now().UTC().Format(time.RFC3339)

	tests := []struct {
		name    string
		content string
	}{
		{"not JSON at all", "definitely not json"},
		{"empty file", ""},
		{"missing resolved_at", `{"token":"abc"}`},
		{"missing token", `{"resolved_at":"` + freshTimestamp + `"}`},
		{"extra unexpected field", `{"token":"abc","resolved_at":"` + freshTimestamp + `","extra":"nope"}`},
		{"unparseable timestamp", `{"token":"abc","resolved_at":"not-a-timestamp"}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			setCacheDir(t, dir)

			resolvedDir, ok := cacheDir()
			if !ok {
				t.Fatal("cacheDir() ok = false")
			}
			if err := os.MkdirAll(resolvedDir, 0o700); err != nil {
				t.Fatalf("MkdirAll(%s): %v", resolvedDir, err)
			}
			path := filepath.Join(resolvedDir, credentialFileName)
			if err := os.WriteFile(path, []byte(tt.content), 0o600); err != nil {
				t.Fatalf("WriteFile(%s): %v", path, err)
			}

			if tok, ok := readCachedToken(); ok {
				t.Errorf("readCachedToken() = (%q, true); want a miss for content %q", tok, tt.content)
			}
		})
	}
}

// TestWriteCachedToken_UnwritableDirDegradesToInProcessResolution covers a cache directory that cannot be created.
// The command must degrade to in-process resolution rather than fail.
// writeCachedToken must neither panic nor error out loud,
// and a subsequent resolveToken must still succeed through the faked gh CLI fallback.
func TestWriteCachedToken_UnwritableDirDegradesToInProcessResolution(t *testing.T) {
	tiergate.Require(t, 0)
	root := t.TempDir()
	blockingFile := filepath.Join(root, "blocks-mkdir")
	if err := os.WriteFile(blockingFile, []byte("not a directory"), 0o600); err != nil {
		t.Fatalf("seed blocking file: %v", err)
	}

	// LOCALAPPDATA points at a regular file, so the credential directory can never be created underneath it.
	setCacheDir(t, blockingFile)
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")

	writeCachedToken("some-token")

	withFakeGHAuthToken(t, func(ctx context.Context) (string, error) {
		return "in-process-token", nil
	})

	tok, source, err := resolveToken()
	if err != nil {
		t.Fatalf("resolveToken() error = %v; want a degrade to in-process resolution, not a failure", err)
	}
	if tok != "in-process-token" || source != sourceGHCLI {
		t.Errorf("resolveToken() = (%q, %v); want (%q, sourceGHCLI)", tok, source, "in-process-token")
	}
}

// TestCache_ConcurrentWriters drives many goroutines through writeCachedToken and readCachedToken at once.
// No particular write has to win.
// The file must always be either absent or fully parseable, never left half-written by a torn concurrent write.
//
//testtiming:keep pins that concurrent writers never leave a torn cache file, which the sequential cache tests do not exercise
func TestCache_ConcurrentWriters(t *testing.T) {
	tiergate.Require(t, 0)
	dir := t.TempDir()
	setCacheDir(t, dir)

	const writers = 25
	var wg sync.WaitGroup
	wg.Add(writers)
	for i := 0; i < writers; i++ {
		i := i
		go func() {
			defer wg.Done()
			writeCachedToken(fmt.Sprintf("token-%d", i))
			readCachedToken()
		}()
	}
	wg.Wait()

	resolvedDir, ok := cacheDir()
	if !ok {
		t.Fatal("cacheDir() ok = false")
	}
	path := filepath.Join(resolvedDir, credentialFileName)

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// Absent is an acceptable final state.
			// Every writer races the others,
			// and the only guarantee is that no writer leaves a half-written file behind.
			return
		}
		t.Fatalf("ReadFile(%s): %v", path, err)
	}

	var creds cachedCredentials
	if err := json.Unmarshal(data, &creds); err != nil {
		t.Fatalf("final cache file is not valid JSON (a torn write): %v\ncontents: %q", err, data)
	}
	if creds.Token == "" || creds.ResolvedAt == "" {
		t.Fatalf("final cache file is missing a field (a torn write): %+v", creds)
	}
}

// TestAuthRT_401Handling covers the transport's 401 contract.
// A 401 on a cache-sourced token invalidates it and resolves a fresh one exactly once.
// The request is then replayed with that token, never in a loop.
// The replay rewinds the request body byte-identical through req.GetBody, which a drained replay would silently skip.
// A second consecutive 401 goes back to the caller unchanged.
// An environment-sourced token is never replayed, since replaying it reproduces the identical value.
// The 401 surfaces instead as an error naming the rejected variable and wrapping ErrTokenRejected.
func TestAuthRT_401Handling(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name       string
		ghTokenEnv string
		statuses   []int
		body       []byte
		wantStatus int
		wantErr    string
		wantAuth   []string
		wantCached string
	}{
		{
			name:       "401 then success replays once with a fresh token and an identical body",
			statuses:   []int{http.StatusUnauthorized, http.StatusCreated},
			body:       []byte(`{"title":"a test issue"}`),
			wantStatus: http.StatusCreated,
			wantAuth:   []string{"Bearer cached-token", "Bearer fresh-token"},
			wantCached: "fresh-token",
		},
		{
			name:       "second consecutive 401 propagates without a further retry",
			statuses:   []int{http.StatusUnauthorized, http.StatusUnauthorized},
			wantStatus: http.StatusUnauthorized,
			wantAuth:   []string{"Bearer cached-token", "Bearer fresh-token"},
		},
		{
			name:       "env-sourced token is never replayed",
			ghTokenEnv: "env-token",
			statuses:   []int{http.StatusUnauthorized},
			wantErr:    "GH_TOKEN",
			wantAuth:   []string{"Bearer env-token"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setCacheDir(t, t.TempDir())
			t.Setenv("GH_TOKEN", tt.ghTokenEnv)
			t.Setenv("GITHUB_TOKEN", "")
			seedCacheFile(t, "cached-token", time.Now())

			withFakeGHAuthToken(t, func(ctx context.Context) (string, error) {
				return "fresh-token", nil
			})

			var captured []capturedRequest
			server := newScriptedServer(t, tt.statuses, &captured)

			method := http.MethodGet
			var body io.Reader
			if tt.body != nil {
				method = http.MethodPost
				body = bytes.NewReader(tt.body)
			}
			req, err := http.NewRequest(method, server.URL, body)
			if err != nil {
				t.Fatalf("http.NewRequest() error = %v", err)
			}

			client := &http.Client{Transport: &authRT{}}
			resp, err := client.Do(req)
			if resp != nil {
				resp.Body.Close()
			}

			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("client.Do() error = %v; want it to name %q as the rejected source", err, tt.wantErr)
				}
				if !errors.Is(err, ErrTokenRejected) {
					t.Errorf("client.Do() error = %v; want it to wrap ErrTokenRejected", err)
				}
			} else {
				if err != nil {
					t.Fatalf("client.Do() error = %v", err)
				}
				if resp.StatusCode != tt.wantStatus {
					t.Errorf("final status = %d; want %d", resp.StatusCode, tt.wantStatus)
				}
			}

			if len(captured) != len(tt.wantAuth) {
				t.Fatalf("server saw %d requests; want exactly %d", len(captured), len(tt.wantAuth))
			}
			for i, c := range captured {
				if c.authHeader != tt.wantAuth[i] {
					t.Errorf("request %d Authorization = %q; want %q", i, c.authHeader, tt.wantAuth[i])
				}
				if tt.body != nil && !bytes.Equal(c.body, tt.body) {
					t.Errorf("request %d body = %q; want byte-identical to the first (%q) -- proves the GetBody rewind happened", i, c.body, tt.body)
				}
			}

			if tt.wantCached != "" {
				if tok, ok := readCachedToken(); !ok || tok != tt.wantCached {
					t.Errorf("readCachedToken() = (%q, %v); want the freshly resolved token %q to have been cached", tok, ok, tt.wantCached)
				}
			}
		})
	}
}

// TestRunGHAuthTokenSeam_HonoursGhAuthTokenTimeout checks the timeout on the seam.
// A fake that hangs like a stuck `gh` process must still let resolveToken return once ghAuthTokenTimeout elapses.
// Without the context deadline, this test would hang forever.
func TestRunGHAuthTokenSeam_HonoursGhAuthTokenTimeout(t *testing.T) {
	tiergate.Require(t, 0)
	dir := t.TempDir()
	setCacheDir(t, dir)
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")

	// Shrink the timeout so the test proves the seam engages without paying the production wait.
	// It uses the same save, override and restore shape as withFakeGHAuthToken does for runGHAuthToken.
	origTimeout := ghAuthTokenTimeout
	ghAuthTokenTimeout = 10 * time.Millisecond
	t.Cleanup(func() { ghAuthTokenTimeout = origTimeout })

	// The fake records the time its context has left at entry.
	// It then respects the deadline instead of running forever, as the real `gh auth token` subprocess does.
	var deadlineSet bool
	var leftAtEntry time.Duration
	withFakeGHAuthToken(t, func(ctx context.Context) (string, error) {
		deadline, ok := ctx.Deadline()
		deadlineSet, leftAtEntry = ok, time.Until(deadline)
		<-ctx.Done()
		return "", ctx.Err()
	})

	start := time.Now()
	_, _, err := resolveToken()
	elapsed := time.Since(start)

	if !errors.Is(err, ErrTokenUnresolvable) {
		t.Fatalf("resolveToken() error = %v; want ErrTokenUnresolvable once the timeout fires", err)
	}
	if elapsed < ghAuthTokenTimeout {
		t.Errorf("resolveToken() returned after %v; want at least ghAuthTokenTimeout (%v) -- an early return here would mean this test is not exercising the timeout at all", elapsed, ghAuthTokenTimeout)
	}
	// The time left at entry only shrinks on a loaded machine,
	// so it tells the shortened timeout from the production one an override that silently fails to apply would leave.
	if !deadlineSet || leftAtEntry > ghAuthTokenTimeout {
		t.Errorf("gh auth token context deadline set = %v with %v left at entry; want a deadline within ghAuthTokenTimeout (%v)", deadlineSet, leftAtEntry, ghAuthTokenTimeout)
	}
}

// TestAuthRT_WaitsWhileAPauseCoversTheProcess pins that a request waits at entry while a live pause covers the process.
// It writes one gate line, and the request goes out once the pause is resumed.
// It is not parallel: the pause network gate is process-wide state.
func TestAuthRT_WaitsWhileAPauseCoversTheProcess(t *testing.T) {
	tiergate.Require(t, 0)
	setCacheDir(t, t.TempDir())
	t.Setenv("GH_TOKEN", "env-token")
	t.Setenv("GITHUB_TOKEN", "")

	recordPath := filepath.Join(t.TempDir(), pauserecord.RecordFileName)
	setLive := func(entries ...pauserecord.Entry) {
		t.Helper()
		if _, err := pauserecord.Update(recordPath, time.Now(), func(r *pauserecord.Record) error {
			r.Live = entries
			return nil
		}); err != nil {
			t.Fatalf("update the pause record: %v", err)
		}
	}
	setLive(pauserecord.Entry{Scope: pauserecord.ScopeHub, PausedAt: time.Now()})

	var mu sync.Mutex
	var lines []string
	wakes := make(chan struct{}, 100)
	t.Cleanup(pauserecord.InstallGate(pauserecord.Gate{
		Geometry: pauserecord.Geometry{RecordPath: recordPath},
		Notify: func(line string) {
			mu.Lock()
			defer mu.Unlock()
			lines = append(lines, line)
		},
		Sleep: func(ctx context.Context, d time.Duration) error {
			wakes <- struct{}{}
			time.Sleep(20 * time.Millisecond)
			return nil
		},
	}))

	var captured []capturedRequest
	server := newScriptedServer(t, []int{http.StatusOK}, &captured)
	do := func() error {
		req, err := http.NewRequest(http.MethodGet, server.URL, nil)
		if err != nil {
			return err
		}
		resp, err := (&http.Client{Transport: &authRT{}}).Do(req)
		if resp != nil {
			resp.Body.Close()
		}
		return err
	}

	finished := make(chan error, 1)
	go func() { finished <- do() }()

	select {
	case <-wakes:
	case <-time.After(10 * time.Second):
		t.Fatal("the held request never woke its wait")
	}
	if len(captured) != 0 {
		t.Fatalf("server hits after the first wake = %d; want 0 while the pause covers the process", len(captured))
	}
	mu.Lock()
	if len(lines) != 1 || !strings.Contains(lines[0], `"lym tender resume"`) {
		t.Fatalf("gate lines = %q; want exactly one naming lym tender resume", lines)
	}
	mu.Unlock()

	setLive()
	select {
	case err := <-finished:
		if err != nil {
			t.Fatalf("held request error = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the request did not complete after the pause was resumed")
	}
	if len(captured) != 1 {
		t.Fatalf("server hits after the resume = %d; want 1", len(captured))
	}

	for len(wakes) > 0 {
		<-wakes
	}
	if err := do(); err != nil {
		t.Fatalf("request with no pause: %v", err)
	}
	if len(wakes) != 0 || len(captured) != 2 {
		t.Fatalf("with no pause: wakes = %d, hits = %d; want no wake and a second hit", len(wakes), len(captured))
	}
}

// roundTripFunc is an http.RoundTripper that answers through a function.
type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

// TestAuthRT_HeldCallGetsItsFullDeadlineAfterRelease pins the deadline a request goes out under around a pause hold.
// A held call goes out with its caller deadline moved later by the held time.
// The move applies even when that deadline passed during the hold.
// A held call whose own deadline passed during the hold is ended only by the moved deadline.
// A held call's client timeout runs from the release.
// An unheld call and a call admitted before the pause keep their deadlines.
// A cancellation ends a held call, both during the hold and after the release.
// Where a request reaches a server, the gate's clock reports every hold as a minute and the client timeout is an hour,
// so a held request has a minute after the release to get there however loaded the machine is.
// The subtest that waits out a moved deadline runs on a fake clock and reaches no server.
// It is not parallel: the pause network gate is process-wide state.
func TestAuthRT_HeldCallGetsItsFullDeadlineAfterRelease(t *testing.T) {
	tiergate.Require(t, 0)
	setCacheDir(t, t.TempDir())
	t.Setenv("GH_TOKEN", "test-token")
	t.Setenv("GITHUB_TOKEN", "")

	const (
		heldFor          = time.Minute
		transportTimeout = time.Hour
	)

	type env struct {
		caller  context.Context
		cancel  context.CancelFunc
		setLive func(live bool)
		// release ends the hold: it records the release time, moves the gate's clock heldFor on and lifts the pause.
		release  func()
		released time.Time
	}
	type result struct {
		err    error
		sleeps int32
		hits   int32
		// callerDeadline is the caller context's deadline, and sent the deadline the request went out under.
		callerDeadline time.Time
		sent           time.Time
		released       time.Time
		returned       time.Time
	}
	// writeRecord makes the record at recordPath hold one live hub entry, or none.
	writeRecord := func(t *testing.T, recordPath string, live bool) {
		t.Helper()
		if _, err := pauserecord.Update(recordPath, time.Now(), func(r *pauserecord.Record) error {
			r.Live = nil
			if live {
				r.Live = []pauserecord.Entry{{Scope: pauserecord.ScopeHub, PausedAt: time.Now()}}
			}
			return nil
		}); err != nil {
			t.Fatalf("update the pause record: %v", err)
		}
	}
	// run sends one request through an authRT with an hour's timeout, under a caller deadline of callerTimeout;
	// a zero callerTimeout gives the caller no deadline.
	// A live hub entry exists from the start when live is set;
	// sleep is the gate's wait seam, and handler serves the request.
	run := func(t *testing.T, callerTimeout time.Duration, live bool, sleep func(*env), handler func(*env, http.ResponseWriter, *http.Request)) result {
		t.Helper()
		recordPath := filepath.Join(t.TempDir(), pauserecord.RecordFileName)
		e := &env{}
		e.setLive = func(live bool) {
			t.Helper()
			writeRecord(t, recordPath, live)
		}
		e.setLive(live)

		clockStart := time.Now()
		var clockMoved atomic.Bool
		e.release = func() {
			e.released = time.Now()
			clockMoved.Store(true)
			e.setLive(false)
		}

		var sleeps, hits atomic.Int32
		t.Cleanup(pauserecord.InstallGate(pauserecord.Gate{
			Geometry: pauserecord.Geometry{RecordPath: recordPath},
			Notify:   func(string) {},
			Sleep: func(ctx context.Context, d time.Duration) error {
				sleeps.Add(1)
				sleep(e)
				return nil
			},
			Now: func() time.Time {
				if clockMoved.Load() {
					return clockStart.Add(heldFor)
				}
				return clockStart
			},
		}))
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			handler(e, w, r)
		}))
		t.Cleanup(server.Close)

		var sent time.Time
		recordDeadline := roundTripFunc(func(req *http.Request) (*http.Response, error) {
			sent, _ = req.Context().Deadline()
			return http.DefaultTransport.RoundTrip(req)
		})

		ctx, cancel := context.WithCancel(t.Context())
		if callerTimeout > 0 {
			ctx, cancel = context.WithTimeout(t.Context(), callerTimeout)
		}
		defer cancel()
		e.caller, e.cancel = ctx, cancel
		callerDeadline, _ := ctx.Deadline()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := (&http.Client{Transport: &authRT{transport: recordDeadline, timeout: transportTimeout}}).Do(req)
		returned := time.Now()
		if resp != nil {
			resp.Body.Close()
		}
		return result{
			err:            err,
			sleeps:         sleeps.Load(),
			hits:           hits.Load(),
			callerDeadline: callerDeadline,
			sent:           sent,
			released:       e.released,
			returned:       returned,
		}
	}
	answerAtOnce := func(*env, http.ResponseWriter, *http.Request) {}
	neverSleeps := func(*env) {}

	t.Run("a call whose deadline passed during the hold goes out with it moved by the hold", func(t *testing.T) {
		got := run(t, time.Millisecond, true, func(e *env) {
			<-e.caller.Done()
			e.release()
		}, answerAtOnce)
		if got.err != nil || got.sleeps == 0 || got.hits != 1 {
			t.Fatalf("err = %v, sleeps = %d, hits = %d; want success after a hold and one hit", got.err, got.sleeps, got.hits)
		}
		if want := got.callerDeadline.Add(heldFor); !got.sent.Equal(want) {
			t.Errorf("request deadline = %v; want the caller's %v moved by the %v hold, %v", got.sent, got.callerDeadline, heldFor, want)
		}
	})

	t.Run("a held call whose caller deadline passed during the hold is ended only by the moved deadline", func(t *testing.T) {
		// The fake clock moves only once every goroutine is blocked.
		// Anything the passed deadline sets off to end the call therefore runs before the moved deadline is reached.
		synctest.Test(t, func(t *testing.T) {
			recordPath := filepath.Join(t.TempDir(), pauserecord.RecordFileName)
			writeRecord(t, recordPath, true)
			caller, cancel := context.WithTimeout(t.Context(), time.Millisecond)
			defer cancel()

			held := false
			t.Cleanup(pauserecord.InstallGate(pauserecord.Gate{
				Geometry: pauserecord.Geometry{RecordPath: recordPath},
				Notify:   func(string) {},
				Sleep: func(context.Context, time.Duration) error {
					held = true
					<-caller.Done()
					writeRecord(t, recordPath, false)
					return nil
				},
			}))
			waitForEnd := roundTripFunc(func(req *http.Request) (*http.Response, error) {
				<-req.Context().Done()
				return nil, req.Context().Err()
			})

			req, err := http.NewRequestWithContext(caller, http.MethodGet, "http://github.invalid", nil)
			if err != nil {
				t.Fatal(err)
			}
			resp, err := (&authRT{transport: waitForEnd, timeout: transportTimeout}).RoundTrip(req)
			ended := time.Now()
			if resp != nil {
				resp.Body.Close()
			}
			if !held || !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("held = %v, err = %v; want a held call ended by context.DeadlineExceeded", held, err)
			}
			// The hold lasts the millisecond up to the caller's deadline, so the moved deadline is one millisecond past it.
			callerDeadline, _ := caller.Deadline()
			if want := callerDeadline.Add(time.Millisecond); !ended.Equal(want) {
				t.Errorf("call ended at %v; want the moved deadline, %v", ended, want)
			}
		})
	})

	t.Run("a held call's client timeout runs from the release", func(t *testing.T) {
		got := run(t, 0, true, func(e *env) { e.release() }, answerAtOnce)
		if got.err != nil || got.sleeps == 0 {
			t.Fatalf("err = %v, sleeps = %d; want success after a hold", got.err, got.sleeps)
		}
		if earliest := got.released.Add(transportTimeout); got.sent.Before(earliest) {
			t.Errorf("request deadline = %v; want no earlier than the release plus the client timeout, %v", got.sent, earliest)
		}
		if latest := got.returned.Add(transportTimeout); got.sent.After(latest) {
			t.Errorf("request deadline = %v; want no later than the call's return plus the client timeout, %v", got.sent, latest)
		}
	})

	t.Run("an unheld call keeps its deadline", func(t *testing.T) {
		got := run(t, time.Minute, false, neverSleeps, answerAtOnce)
		if got.err != nil || got.sleeps != 0 {
			t.Fatalf("err = %v, sleeps = %d; want success and no hold", got.err, got.sleeps)
		}
		if !got.sent.Equal(got.callerDeadline) {
			t.Errorf("request deadline = %v; want the caller's %v", got.sent, got.callerDeadline)
		}
	})

	t.Run("a call admitted before the pause is neither held nor extended", func(t *testing.T) {
		got := run(t, time.Minute, false, neverSleeps, func(e *env, w http.ResponseWriter, r *http.Request) {
			e.setLive(true)
		})
		if got.err != nil || got.sleeps != 0 {
			t.Fatalf("err = %v, sleeps = %d; want success and no hold", got.err, got.sleeps)
		}
		if !got.sent.Equal(got.callerDeadline) {
			t.Errorf("request deadline = %v; want the caller's %v", got.sent, got.callerDeadline)
		}
	})

	t.Run("cancelled during the hold sends nothing", func(t *testing.T) {
		got := run(t, time.Minute, true, func(e *env) {
			e.cancel()
			e.release()
		}, answerAtOnce)
		if !errors.Is(got.err, context.Canceled) || got.hits != 0 {
			t.Fatalf("err = %v, hits = %d; want context.Canceled and nothing sent", got.err, got.hits)
		}
	})

	t.Run("cancelled after release ends the call", func(t *testing.T) {
		// A call that waited out its deadline would end with context.DeadlineExceeded instead.
		got := run(t, time.Minute, true, func(e *env) { e.release() }, func(e *env, w http.ResponseWriter, r *http.Request) {
			e.cancel()
			<-r.Context().Done()
		})
		if !errors.Is(got.err, context.Canceled) {
			t.Fatalf("err = %v; want context.Canceled, not the deadline", got.err)
		}
	})
}
