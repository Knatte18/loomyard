// runaction.go runs an action's verb as a child process and keeps its state under the action's key.
// It also serves the routes that start and end it.

package hubview

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
)

// actionChildWaitBound is how long a request waits on its action's child before it answers that the child still runs.
const actionChildWaitBound = 10 * time.Second

// flight is the state of one item's latest action.
// The server's lock guards the fields that change after the flight is published.
type flight struct {
	action string
	owner  string
	// pid is 0 until the child started, and for a flight restored from the state record.
	pid   int
	start time.Time
	// settled reports that refusal and finished hold the outcome.
	settled bool
	// done reports that the outcome is recorded and the item takes its next action.
	done    bool
	refusal string
	// finished is when the child ended.
	finished time.Time
	// ended is closed once done is set.
	ended chan struct{}
}

// runAction starts request's verb as a child and returns its flight.
// The request's own wait on the child cuts no write of the verb.
func (s *Server) runAction(hub Hub, request actionRequest) (*flight, error) {
	key := hub.Shortname + "/" + request.key
	run := &flight{action: request.name, owner: request.owner, ended: make(chan struct{})}
	end, err := s.life.begin(key, func() string {
		s.mu.Lock()
		defer s.mu.Unlock()
		return fmt.Sprintf("%s of %s (pid %d)", run.action, run.owner, run.pid)
	})
	if err != nil {
		return nil, err
	}

	args := request.args
	findingsFile := ""
	if len(request.findings) > 0 {
		if findingsFile, err = writeFindings(request.findings); err != nil {
			end()
			return nil, err
		}
		args = append(slices.Clone(args), "--findings-file", findingsFile)
	}
	removeFindings := func() {
		if findingsFile == "" {
			return
		}
		if err := os.Remove(findingsFile); err != nil {
			logger.Warn("view: a findings file stays behind", "path", findingsFile, "error", err)
		}
	}

	var stdout bytes.Buffer
	cmd, err := s.startChild(request.dir, args, &stdout)
	if err != nil {
		removeFindings()
		end()
		return nil, err
	}
	pid := cmd.Process.Pid
	s.mu.Lock()
	run.pid, run.start = pid, s.cfg.Now()
	s.flights[key] = run
	s.mu.Unlock()
	// The action's note now names the child's pid.
	s.life.noted()

	dir := fabriclayout.RunProcDir(hub.Path)
	record := runproc.ChildRecord(pid, runproc.RoleViewAction, cmd.Args)
	registerErr := runproc.Register(dir, request.owner, record)
	if registerErr != nil {
		// A child no record names is one neither the end action nor the run's end could reach.
		logger.Warn("view: an action's child could not be registered, so it is killed", "pid", pid, "error", registerErr)
		_ = cmd.Process.Kill()
	}

	go func() {
		// The output is complete only once the wait returned.
		waitErr := cmd.Wait()
		refusal := verbRefusal(stdout.Bytes(), waitErr)
		if registerErr != nil {
			refusal = "the action's process could not be registered, so it was ended: " + registerErr.Error()
		}
		if err := runproc.Remove(dir, request.owner, record); err != nil {
			logger.Warn("view: an ended action's process record stays behind", "pid", pid, "error", err)
		}
		removeFindings()
		s.finish(run, refusal, end)
	}()
	return run, nil
}

// startChild starts the lym verb args in the worktree at dir, in its own process group.
// The verb's envelope goes to stdout,
// and its log lines go to the server's own error output.
func (s *Server) startChild(dir string, args []string, stdout *bytes.Buffer) (*exec.Cmd, error) {
	binary, err := s.cfg.LymBinary()
	if err != nil {
		return nil, fmt.Errorf("resolve the lym binary: %w", err)
	}
	cmd := exec.Command(binary, args...)
	cmd.Dir = dir
	cmd.Env = childEnv(os.Environ())
	cmd.Stdout = stdout
	cmd.Stderr = os.Stderr
	// A process the verb leaves behind may hold the output pipe, which must not hold the wait.
	cmd.WaitDelay = gaterun.DefaultPipeWaitDelay
	proc.Detach(cmd)
	logger.Info("view: start an action's child", "binary", binary, "dir", dir, "verb", strings.Join(args[:2], " "))
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("start %s in %s: %w", binary, dir, err)
	}
	return cmd, nil
}

// writeFindings writes findings as the findings file of an answer, readable by its owner alone, and returns its path.
func writeFindings(findings []actionFinding) (string, error) {
	file, err := lymtemp.CreateTemp("view-findings-*.yaml")
	if err != nil {
		return "", fmt.Errorf("create the findings file: %w", err)
	}
	encoder := yaml.NewEncoder(file)
	err = encoder.Encode(struct {
		Findings []actionFinding `yaml:"findings"`
	}{findings})
	if err = errors.Join(err, encoder.Close(), file.Close()); err != nil {
		_ = os.Remove(file.Name())
		return "", fmt.Errorf("write the findings file: %w", err)
	}
	return file.Name(), nil
}

// verbRefusal returns the refusal of an ended verb from its output and its wait's error,
// empty for one that succeeded.
func verbRefusal(stdout []byte, waitErr error) string {
	lines := bytes.Split(bytes.TrimSpace(stdout), []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		var envelope struct {
			OK    *bool  `json:"ok"`
			Error string `json:"error"`
		}
		if json.Unmarshal(lines[i], &envelope) != nil || envelope.OK == nil {
			continue
		}
		if *envelope.OK {
			return ""
		}
		return envelope.Error
	}
	if waitErr == nil {
		return ""
	}
	return fmt.Sprintf("the verb ended with %v and gave no refusal; the server log holds its output", waitErr)
}

// flight returns a copy of the flight of key, which is the hub's shortname and the item's key.
func (s *Server) flight(key string) (flight, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	run, found := s.flights[key]
	if !found {
		return flight{}, false
	}
	return *run, true
}

// finish persists the outcome of run, whose refusal is empty for a success, and marks run done.
// end ends the lifecycle entry of run.
func (s *Server) finish(run *flight, refusal string, end func()) {
	s.mu.Lock()
	run.settled, run.refusal, run.finished = true, refusal, s.cfg.Now()
	s.mu.Unlock()
	s.recordOutcomes()
	// An exit that the entry's end lets through must not run ahead of the outcome's write.
	// A page that shows the action as ended must not have its next one refused, so the entry ends before run is done.
	end()
	s.mu.Lock()
	run.done = true
	s.mu.Unlock()
	close(run.ended)
}

// recordOutcomes persists the outcome of every settled flight.
func (s *Server) recordOutcomes() {
	// Held across the write, so that each persisted list holds the outcomes of the ones before it.
	s.recording.Lock()
	defer s.recording.Unlock()
	var outcomes []ActionOutcome
	s.mu.Lock()
	for key, run := range s.flights {
		if !run.settled {
			continue
		}
		hub, item, _ := strings.Cut(key, "/")
		outcomes = append(outcomes, ActionOutcome{
			Hub: hub, Key: item, Action: run.action, Ended: run.finished, Refusal: run.refusal,
		})
	}
	s.mu.Unlock()
	slices.SortFunc(outcomes, func(a, b ActionOutcome) int { return strings.Compare(a.Hub+"/"+a.Key, b.Hub+"/"+b.Key) })
	if err := s.cfg.OutcomesChanged(outcomes); err != nil {
		logger.Warn("view: the outcome of an action is not kept across a restart", "error", err)
	}
}

// actionStatus is what an item's status line shows of its latest action.
type actionStatus struct {
	Running bool
	Action  string
	Age     string
	Done    bool
	Refusal string
	// Key and EndURL are what the end action of a running child posts.
	Key    string
	EndURL string
}

// statusOf returns the status line of the item of key in the hub of shortname, whose latest action is run.
func statusOf(run flight, now time.Time, shortname, key string) actionStatus {
	if !run.done {
		return actionStatus{
			Running: true, Action: run.action, Age: formatSpan(now.Sub(run.start)), Key: key, EndURL: hubURL(shortname) + "/end",
		}
	}
	return actionStatus{Action: run.action, Done: true, Refusal: run.refusal}
}

// writeStatus answers status with the item's status line, as a fragment of the page.
func writeStatus(w http.ResponseWriter, status int, line actionStatus) {
	writeFragment(w, status, inboxTemplate(), "status", line)
}

// writeFragment answers status with the markup that the template name of templates renders from data.
func writeFragment(w http.ResponseWriter, status int, templates *template.Template, name string, data any) {
	var markup bytes.Buffer
	if err := templates.ExecuteTemplate(&markup, name, data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeHTML(w, status, markup.Bytes())
}

// refusalStatus returns the status that answers an action turned down with err.
func refusalStatus(err error) int {
	var refusal *actionRefusal
	if errors.As(err, &refusal) {
		return refusal.status
	}
	return http.StatusUnprocessableEntity
}

// serveAction runs one action of the table over the posted form.
// It waits on the child at most the action wait, and then answers that the child still runs.
func (s *Server) serveAction(w http.ResponseWriter, r *http.Request) {
	hub, _, ok := s.lookupHub(w, r)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.Error(w, fmt.Sprintf("read the form: %v", err), http.StatusBadRequest)
		return
	}
	request, err := checkAction(r.PathValue("action"), hub, r.PostForm)
	if err != nil {
		writeStatus(w, http.StatusUnprocessableEntity, actionStatus{Refusal: err.Error()})
		return
	}
	run, err := s.runAction(hub, request)
	if err != nil {
		writeStatus(w, refusalStatus(err), actionStatus{Refusal: err.Error()})
		return
	}
	select {
	case <-run.ended:
	case <-time.After(s.cfg.ActionWait):
	}
	s.mu.Lock()
	current := *run
	s.mu.Unlock()
	status := http.StatusOK
	if current.done && current.refusal != "" {
		status = http.StatusUnprocessableEntity
	}
	writeStatus(w, status, statusOf(current, s.cfg.Now(), hub.Shortname, request.key))
}

// serveEnd ends the running child of one key, and starts none.
func (s *Server) serveEnd(w http.ResponseWriter, r *http.Request) {
	hub, _, ok := s.lookupHub(w, r)
	if !ok {
		return
	}
	run, found := s.flight(hub.Shortname + "/" + r.PostFormValue("key"))
	if !found || run.settled {
		writeStatus(w, http.StatusUnprocessableEntity,
			actionStatus{Refusal: "the action already ended; its outcome shows at the next refresh"})
		return
	}
	if run.owner == "" {
		writeStatus(w, http.StatusUnprocessableEntity,
			actionStatus{Refusal: fmt.Sprintf("the %s write has no end action; end its process, pid %d", run.action, run.pid)})
		return
	}
	// lym cannot end a process on Windows, so the operator ends it by hand.
	if runtime.GOOS == "windows" {
		writeStatus(w, http.StatusUnprocessableEntity, actionStatus{Refusal: fmt.Sprintf(
			"lym cannot end pid %d on Windows; way forward: run `taskkill /PID %d /T /F`", run.pid, run.pid)})
		return
	}
	ended, err := runproc.EndRecord(fabriclayout.RunProcDir(hub.Path), run.owner, run.pid, os.Getpid())
	if err != nil {
		writeStatus(w, http.StatusUnprocessableEntity, actionStatus{Refusal: fmt.Sprintf("end pid %d: %v", run.pid, err)})
		return
	}
	// An action shows as running before its child's record is registered, so an end can find no record to end.
	if len(ended) == 0 {
		writeStatus(w, http.StatusUnprocessableEntity, actionStatus{Refusal: fmt.Sprintf(
			"nothing was ended for pid %d; way forward: take the end again after the next refresh", run.pid)})
		return
	}
	writeStatus(w, http.StatusOK, actionStatus{Action: "end of " + run.action, Done: true})
}
