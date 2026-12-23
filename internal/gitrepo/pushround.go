// pushround.go gathers the pushes of one repository into push rounds.
// A round carries plain pushes, tag pushes, remote-branch deletes and leased updates.
// A push queues its refspec in the repository's common git dir and takes the round lock;
// the holder pushes every refspec queued for one URL, and it answers each queued push its own outcome.
// One git push carries at most maxRefsPerPush refs.
// One caller may queue several pushes before it takes the lock.

package gitrepo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

const (
	// pushRoundLockFileName names the lock file, in a repository's common git dir, whose holder runs the push round.
	pushRoundLockFileName = "lym-push-round.lock"
	// pushRoundDirName names the directory, in a repository's common git dir, that holds queued pushes and their outcomes.
	pushRoundDirName = "lym-push-round"
	// roundRequestSuffix ends the name of a queued push's file.
	roundRequestSuffix = ".push"
	// roundOutcomeSuffix ends the name of the file a round answers a queued push with.
	roundOutcomeSuffix = ".outcome"
	// roundTempSuffix ends the name of a round file while it is written, before its rename.
	roundTempSuffix = ".tmp"
	// staleRoundFileAge is the age past which a round drops an outcome or a temp file whose process never came back for it.
	staleRoundFileAge = time.Hour
	// pushRoundGateOp names the pause-gate operation a process marks while it waits for or runs a push round.
	pushRoundGateOp = "push-round"
	// maxRefsPerPush caps the refs one git push of a round sends.
	// It keeps one push's command line within Windows' command-line limit:
	// the lease argument and refspec of a namespaced archive tag run to a few hundred characters.
	maxRefsPerPush = 64
)

// shownRefPrefixes are the ref prefixes git leaves out when it shows a pushed ref in its per-ref lines.
var shownRefPrefixes = []string{localHeadsPrefix, localTagsPrefix, "refs/remotes/"}

// pushRoundWindow holds, in nanoseconds, how long this process waits for more pushes to queue once it holds a round lock.
var pushRoundWindow atomic.Int64

// roundSequence numbers the pushes this process queues, so two queued in one clock tick get distinct names.
var roundSequence atomic.Uint64

// SetPushRoundWindow sets how long this process, once it holds a repository's round lock, waits before it pushes.
// Pushes other processes queue in that time go out in the same git push.
// A process that pushes on a schedule other processes share sets it, so their pushes on that schedule join one round.
// At the zero value, which every other process keeps, a round pushes at once, carrying the pushes already queued.
func SetPushRoundWindow(window time.Duration) {
	pushRoundWindow.Store(int64(window))
}

// roundRequest is one queued push: the refspec it sends and the URL or remote name it sends it to.
type roundRequest struct {
	URL     string `json:"url"`
	Refspec string `json:"refspec"`
	// Lease is the `--force-with-lease=<ref>:<sha>` argument the push carries, empty for a push with no lease.
	Lease string `json:"lease,omitempty"`
}

// roundOutcome is how a round answers one queued push; neither field set means the push landed or was up to date.
type roundOutcome struct {
	// Failure is the message of a failure that carries no git error.
	Failure string `json:"failure,omitempty"`
	// Git is the git error the push failed with.
	Git *roundGitError `json:"git,omitempty"`
}

// roundGitError carries a *gitexec.GitError across processes.
type roundGitError struct {
	Args     []string      `json:"args"`
	Dir      string        `json:"dir"`
	ExitCode int           `json:"exit_code"`
	Stderr   string        `json:"stderr"`
	Timeout  time.Duration `json:"timeout,omitempty"`
	Stalled  bool          `json:"stalled,omitempty"`
}

// queuedPush is a queued push a round reads, with the file that holds it.
type queuedPush struct {
	path    string
	request roundRequest
}

// pushInRound pushes refspec to url in this repository's push round and returns the push's own outcome.
// A non-empty lease is the `--force-with-lease=<ref>:<sha>` argument the push carries.
func (r *Repo) pushInRound(url, refspec, lease string) error {
	return r.pushManyInRound([]roundRequest{{URL: url, Refspec: refspec, Lease: lease}})[0]
}

// pushManyInRound pushes every request in this repository's push round and returns each request's own outcome, in order.
// It passes the pause gate once, queues every request and then takes the round lock.
// It waits while another process holds the lock.
// An outcome a round wrote while it waited is that request's answer.
// Otherwise it runs rounds itself, the first after this process's round window, until every request is answered.
// A request a round dropped without answering fails with that fact.
// A failure of the round itself fails every request not yet answered.
// So does the end of the handle's context, which ends the wait for the lock, the round window and a push that runs.
// The requests of other processes then stay queued for the rounds those processes run.
// A relative url naming a local path is queued as an absolute path, since another checkout may make the push.
func (r *Repo) pushManyInRound(requests []roundRequest) []error {
	outcomes := make([]error, len(requests))
	failAll := func(err error) []error {
		for i := range outcomes {
			outcomes[i] = err
		}
		return outcomes
	}
	commonDir, err := r.CommonDir()
	if err != nil {
		return failAll(err)
	}
	leaveGate, err := pauserecord.AdmitContext(r.callContext(), pushRoundGateOp)
	if err != nil {
		return failAll(fmt.Errorf("gitrepo: push in the push round of %s: %w", r.path, err))
	}
	defer leaveGate()

	dir := filepath.Join(commonDir, pushRoundDirName)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return failAll(fmt.Errorf("gitrepo: create the push round directory of %s: %w", r.path, err))
	}
	requestPaths := make([]string, len(requests))
	outcomePaths := make([]string, len(requests))
	removeRequests := func() {
		for _, path := range requestPaths {
			if path != "" {
				_ = os.Remove(path)
			}
		}
	}
	for i, request := range requests {
		id := fmt.Sprintf("%d-%d-%d", time.Now().UnixNano(), os.Getpid(), roundSequence.Add(1))
		request.URL = absoluteLocalURL(r.path, request.URL)
		path := filepath.Join(dir, id+roundRequestSuffix)
		if err := writeRoundFile(path, request); err != nil {
			removeRequests()
			return failAll(err)
		}
		requestPaths[i] = path
		outcomePaths[i] = filepath.Join(dir, id+roundOutcomeSuffix)
	}

	held, err := lock.AcquireWriteLockContext(r.callContext(), filepath.Join(commonDir, pushRoundLockFileName))
	if err != nil {
		removeRequests()
		return failAll(fmt.Errorf("gitrepo: take the push round lock of %s: %w", r.path, err))
	}
	defer func() { _ = held.Release() }()
	// Removed before the lock is released, so no later round makes a push whose caller has gone.
	defer removeRequests()

	answered := make([]bool, len(requests))
	window := time.Duration(pushRoundWindow.Load())
	for {
		pending := 0
		for i := range requests {
			if answered[i] {
				continue
			}
			// A round writes an outcome before it removes its request, so a request gone before the outcome is read was dropped.
			_, requestErr := os.Stat(requestPaths[i])
			pushErr, taken, err := takeRoundOutcome(outcomePaths[i])
			switch {
			case err != nil:
				outcomes[i], answered[i] = err, true
			case taken:
				outcomes[i], answered[i] = pushErr, true
			case errors.Is(requestErr, os.ErrNotExist):
				outcomes[i] = fmt.Errorf("gitrepo: the queued push %s was dropped unanswered", requestPaths[i])
				answered[i] = true
			default:
				pending++
			}
		}
		if pending == 0 {
			return outcomes
		}
		if window > 0 {
			sleepUnlessEnded(r.callContext(), window)
			window = 0
		}
		if err := r.runPushRound(dir); err != nil {
			for i := range outcomes {
				if !answered[i] {
					outcomes[i] = err
				}
			}
			return outcomes
		}
	}
}

// sleepUnlessEnded waits for delay, or until ctx ends when that comes first.
func sleepUnlessEnded(ctx context.Context, delay time.Duration) {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
	}
}

// absoluteLocalURL returns url as an absolute path when it is a relative path that names an entry under dir.
// Any other url, a remote URL or an absolute path, is returned as it is.
func absoluteLocalURL(dir, url string) string {
	if filepath.IsAbs(url) || strings.Contains(url, "://") {
		return url
	}
	candidate := filepath.Join(dir, url)
	if _, err := os.Stat(candidate); err != nil {
		return url
	}
	return candidate
}

// runPushRound makes one round over the pushes queued in dir: one git push per URL, and each push answered its outcome.
// A URL with more than maxRefsPerPush queued refs gets several git pushes of at most that many refs each.
// A push to a remote ref another push of the round already sends waits for a later round.
// Git takes one update per ref in a push.
// A queued push whose file cannot be read is dropped and logged, since no round could make it.
// A queued push whose source no longer resolves is answered that failure and left out of the batch.
// It holds back no other ref.
// It also drops the outcomes and temp files older than staleRoundFileAge.
// A failed outcome write returns its error, and the pushes left queued go out in a later round.
// A push the end of the handle's context ended stays queued unanswered, and its error ends the round.
func (r *Repo) runPushRound(dir string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("gitrepo: read the push round directory %s: %w", dir, err)
	}
	var urls []string
	batches := map[string][]queuedPush{}
	sending := map[string]map[string]bool{}
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if !strings.HasSuffix(entry.Name(), roundRequestSuffix) {
			dropStaleRoundFile(path, entry)
			continue
		}
		var request roundRequest
		if err := readRoundFile(path, &request); err != nil {
			logger.Warn("gitrepo: a queued push cannot be read and is dropped", "path", path, "error", err)
			_ = os.Remove(path)
			continue
		}
		ref := shownRef(refspecDestination(request.Refspec))
		if sending[request.URL][ref] {
			continue
		}
		if source, _, _ := strings.Cut(request.Refspec, ":"); source != "" {
			if _, err := r.ResolveSHA(source); err != nil {
				if err := answerQueuedPush(path, err); err != nil {
					return err
				}
				continue
			}
		}
		if sending[request.URL] == nil {
			sending[request.URL] = map[string]bool{}
			urls = append(urls, request.URL)
		}
		sending[request.URL][ref] = true
		batches[request.URL] = append(batches[request.URL], queuedPush{path: path, request: request})
	}

	for _, url := range urls {
		for rest := batches[url]; len(rest) > 0; {
			batch := rest[:min(maxRefsPerPush, len(rest))]
			rest = rest[len(batch):]
			requests := make([]roundRequest, len(batch))
			for i, push := range batch {
				requests[i] = push.request
			}
			if len(batch) > 1 {
				logger.Info("gitrepo: a push round sends several refs in one push", "repo", r.path, "url", url, "refs", len(batch))
			}
			var cancelled error
			for i, pushErr := range r.pushBatch(url, requests) {
				// The cancel is this process's own, so it is no answer to a push another process queued.
				if ended := r.callContext().Err(); ended != nil && errors.Is(pushErr, ended) {
					cancelled = pushErr
					continue
				}
				if err := answerQueuedPush(batch[i].path, pushErr); err != nil {
					return err
				}
			}
			if cancelled != nil {
				return cancelled
			}
		}
	}
	return nil
}

// answerQueuedPush writes pushErr as the outcome of the queued push at requestPath, then removes the request.
func answerQueuedPush(requestPath string, pushErr error) error {
	outcomePath := strings.TrimSuffix(requestPath, roundRequestSuffix) + roundOutcomeSuffix
	if err := writeRoundFile(outcomePath, roundOutcomeOf(pushErr)); err != nil {
		return err
	}
	_ = os.Remove(requestPath)
	return nil
}

// pushBatch pushes requests to url in one git push and returns each request's own outcome, in order.
// A push of one request returns git's error unchanged.
// In a push of several, a failure git shows no per-ref line for fails every refspec.
// A push that never reached the remote is such a failure.
// A request git shows no line for was already up to date.
// A request the remote refused is pushed again alone, and that push is its outcome:
// a remote hook that declines one ref declines every ref of its push.
// Any other refused request, a failed lease among them, fails with git's line for it and the push's `remote:` lines.
func (r *Repo) pushBatch(url string, requests []roundRequest) []error {
	outcomes := make([]error, len(requests))
	err := r.pushRequests(url, requests)
	var gitErr *gitexec.GitError
	switch {
	case err == nil:
		return outcomes
	case len(requests) == 1:
		outcomes[0] = err
		return outcomes
	case errors.As(err, &gitErr):
	default:
		for i := range outcomes {
			outcomes[i] = err
		}
		return outcomes
	}

	lines := pushedRefLines(gitErr.Stderr)
	for i, request := range requests {
		line, shown := lines[shownRef(refspecDestination(request.Refspec))]
		switch {
		case len(lines) == 0:
			outcomes[i] = err
		case !shown || !strings.HasPrefix(line, "!"):
		case strings.HasPrefix(line, remoteRejectedPrefix):
			outcomes[i] = r.pushRequests(url, requests[i:i+1])
		default:
			stderr := append(remoteLines(gitErr.Stderr), "To "+url, line, "error: failed to push some refs to '"+url+"'")
			outcomes[i] = &gitexec.GitError{Args: gitErr.Args, Dir: gitErr.Dir, ExitCode: gitErr.ExitCode, Stderr: strings.Join(stderr, "\n")}
		}
	}
	return outcomes
}

// pushRequests runs one git push of the requests' refspecs to url, with each request's lease.
func (r *Repo) pushRequests(url string, requests []roundRequest) error {
	args := []string{"push"}
	for _, request := range requests {
		if request.Lease != "" {
			args = append(args, request.Lease)
		}
	}
	args = append(args, url)
	for _, request := range requests {
		args = append(args, request.Refspec)
	}
	_, err := r.runChecked(args...)
	return err
}

// pushedRefLines returns git's per-ref lines of a push's stderr, trimmed, keyed by the remote ref each shows.
// A line opening with "!" is a refused ref; any other is a ref the push moved.
func pushedRefLines(stderr string) map[string]string {
	lines := map[string]string{}
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "remote:") || strings.HasPrefix(line, "hint:") {
			continue
		}
		_, shown, found := strings.Cut(line, " -> ")
		if !found {
			continue
		}
		ref, _, _ := strings.Cut(shown, " (")
		lines[strings.TrimSpace(ref)] = line
	}
	return lines
}

// refspecDestination returns the remote ref of a refspec "<source>:<destination>".
func refspecDestination(refspec string) string {
	_, destination, _ := strings.Cut(refspec, ":")
	return destination
}

// shownRef returns ref as git shows it in a push's per-ref line, with a branch, tag or remote-tracking prefix left out.
func shownRef(ref string) string {
	for _, prefix := range shownRefPrefixes {
		if short, found := strings.CutPrefix(ref, prefix); found {
			return short
		}
	}
	return ref
}

// roundOutcomeOf returns the outcome a round writes for a push that ended with pushErr.
func roundOutcomeOf(pushErr error) roundOutcome {
	var gitErr *gitexec.GitError
	switch {
	case pushErr == nil:
		return roundOutcome{}
	case errors.As(pushErr, &gitErr):
		return roundOutcome{Git: &roundGitError{
			Args: gitErr.Args, Dir: gitErr.Dir, ExitCode: gitErr.ExitCode, Stderr: gitErr.Stderr, Timeout: gitErr.Timeout, Stalled: gitErr.Stalled,
		}}
	default:
		return roundOutcome{Failure: pushErr.Error()}
	}
}

// takeRoundOutcome reads and removes the outcome at path.
// It reports answered false when no round has written it yet, and returns the push's failure as pushErr.
func takeRoundOutcome(path string) (pushErr error, answered bool, err error) {
	var outcome roundOutcome
	if err := readRoundFile(path, &outcome); errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	} else if err != nil {
		return nil, false, err
	}
	_ = os.Remove(path)
	switch {
	case outcome.Git != nil:
		g := outcome.Git
		return &gitexec.GitError{Args: g.Args, Dir: g.Dir, ExitCode: g.ExitCode, Stderr: g.Stderr, Timeout: g.Timeout, Stalled: g.Stalled}, true, nil
	case outcome.Failure != "":
		return fmt.Errorf("gitrepo: push round: %s", outcome.Failure), true, nil
	}
	return nil, true, nil
}

// writeRoundFile writes value as JSON to path through a temp file and a rename, so a round never reads it half written.
func writeRoundFile(path string, value any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("gitrepo: encode the push round file %s: %w", path, err)
	}
	temp := path + roundTempSuffix
	if err := os.WriteFile(temp, data, 0o644); err != nil {
		return fmt.Errorf("gitrepo: write the push round file %s: %w", path, err)
	}
	if err := os.Rename(temp, path); err != nil {
		_ = os.Remove(temp)
		return fmt.Errorf("gitrepo: write the push round file %s: %w", path, err)
	}
	return nil
}

// readRoundFile decodes the JSON at path into value; an absent file returns an error matching os.ErrNotExist.
func readRoundFile(path string, value any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(data, value); err != nil {
		return fmt.Errorf("gitrepo: decode the push round file %s: %w", path, err)
	}
	return nil
}

// dropStaleRoundFile removes the round file at path when it is older than staleRoundFileAge.
func dropStaleRoundFile(path string, entry os.DirEntry) {
	info, err := entry.Info()
	if err == nil && time.Since(info.ModTime()) > staleRoundFileAge {
		_ = os.Remove(path)
	}
}
