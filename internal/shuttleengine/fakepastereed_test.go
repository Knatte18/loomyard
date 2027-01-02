// fakepastereed_test.go implements the fakeReed wrappers whose pane or events file answers a pasted line.

package shuttleengine

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// idleReed is a fakeReed whose pane reads busyFrame until idleAt on its clock.
// After that it reads "IDLE" followed by the last text pasted.
// A zero idleAt reads idle at once, and a zero failAt never fails a capture.
// From failAt on, every capture fails.
type idleReed struct {
	*fakeReed

	clock     Clock
	idleAt    time.Time
	busyFrame string
	failAt    time.Time
	// typedAt is the clock time of the first paste; zero while nothing was pasted.
	typedAt time.Time
}

func (r *idleReed) PasteSubmit(guid, text string, submit bool) error {
	if r.typedAt.IsZero() {
		r.typedAt = r.clock.Now()
	}
	return r.fakeReed.PasteSubmit(guid, text, submit)
}

func (r *idleReed) CapturePane(guid string) (string, error) {
	r.fakeReed.mu.Lock()
	r.CallLog = append(r.CallLog, "CapturePane")
	typed := ""
	if n := len(r.PasteSubmitCalls); n > 0 {
		typed = r.PasteSubmitCalls[n-1].Text
	}
	r.fakeReed.mu.Unlock()

	now := r.clock.Now()
	if !r.failAt.IsZero() && !now.Before(r.failAt) {
		return "", fmt.Errorf("pane gone")
	}
	if now.Before(r.idleAt) {
		return r.busyFrame, nil
	}
	return "IDLE\n" + typed, nil
}

var _ ReedOps = (*idleReed)(nil)

// reactingReed is a fake reed that runs react after each line pasted into its pane, as the agent's answer to it.
// Its first failSends sends fail before any line is pasted.
type reactingReed struct {
	*echoReed

	react     func()
	failSends int
}

func (r *reactingReed) PasteSubmit(guid, text string, submit bool) error {
	if r.failSends > 0 {
		r.failSends--
		return errors.New("pane busy")
	}
	if err := r.echoReed.PasteSubmit(guid, text, submit); err != nil {
		return err
	}
	r.react()
	return nil
}

// echoReed is a fakeReed whose pane shows every text pasted into it after the input prompt.
type echoReed struct {
	*fakeReed

	pane  string
	typed []string
	// sendFailures is how many leading pastes fail before the rest succeed.
	sendFailures int
}

func (r *echoReed) CapturePane(string) (string, error) { return r.pane, nil }

func (r *echoReed) PasteSubmit(guid, text string, submit bool) error {
	if r.sendFailures > 0 {
		r.sendFailures--
		return errors.New("pane gone")
	}
	if err := r.fakeReed.PasteSubmit(guid, text, submit); err != nil {
		return err
	}
	r.pane += " " + text
	r.typed = append(r.typed, text)
	return nil
}

// turnStartReed records a turn start carrying each pasted text as its instruction, as a provider's hook does on submit.
type turnStartReed struct {
	*echoReed
	eventsPath string
}

func (r *turnStartReed) PasteSubmit(guid, text string, submit bool) error {
	if err := r.echoReed.PasteSubmit(guid, text, submit); err != nil {
		return err
	}
	f, err := os.OpenFile(r.eventsPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.WriteString("START:" + text + "\n")
	return err
}

// activityReed is an echoReed whose operator-activity reading is scripted: a send is held while active answers true.
type activityReed struct {
	*echoReed
	active func() bool
}

func (r *activityReed) OperatorActive(guid string) (bool, time.Duration, error) {
	if r.active() {
		return true, 5 * time.Second, nil
	}
	return r.echoReed.OperatorActive(guid)
}

// typedPaneReed is a fakeReed whose pane shows every line pasted into it.
// It records the elapsed run time and the text of each deadline line pasted.
type typedPaneReed struct {
	*fakeReed
	elapsed func() time.Duration
	pane    string
	typedAt []time.Duration
	typed   []string
}

func (r *typedPaneReed) PasteSubmit(guid, text string, submit bool) error {
	r.pane += "\n" + text
	if strings.HasPrefix(text, "[lym] This session is stopped ") {
		r.typedAt = append(r.typedAt, r.elapsed())
		r.typed = append(r.typed, text)
	}
	return r.fakeReed.PasteSubmit(guid, text, submit)
}

func (r *typedPaneReed) CapturePane(string) (string, error) { return r.pane, nil }

// busyPaneReed is a fakeReed whose pane reads mid-turn while busy is set.
// Otherwise the pane reads idle and shows the last text pasted into it.
type busyPaneReed struct {
	*fakeReed
	busy atomic.Bool
}

func (r *busyPaneReed) CapturePane(string) (string, error) {
	if r.busy.Load() {
		return "RUNNING", nil
	}
	r.fakeReed.mu.Lock()
	defer r.fakeReed.mu.Unlock()
	typed := ""
	if n := len(r.fakeReed.PasteSubmitCalls); n > 0 {
		typed = r.fakeReed.PasteSubmitCalls[n-1].Text
	}
	return "IDLE\n" + typed, nil
}

var _ ReedOps = (*busyPaneReed)(nil)

// paneReed is a fakeReed whose pane holds each pasted text in its input box until an Enter submits it.
// Every call yields the processor first, so an unordered pair of sends would interleave.
// onFirstPaste, when set, runs once, as the first text is pasted.
type paneReed struct {
	*fakeReed
	onFirstPaste func()
	firstPaste   sync.Once
	box          string
}

func (p *paneReed) SendKey(guid, key string) error {
	runtime.Gosched()
	if key == "Enter" {
		p.mu.Lock()
		p.box = ""
		p.mu.Unlock()
	}
	return p.fakeReed.SendKey(guid, key)
}

func (p *paneReed) PasteSubmit(guid, text string, submit bool) error {
	if p.onFirstPaste != nil {
		p.firstPaste.Do(p.onFirstPaste)
	}
	runtime.Gosched()
	p.mu.Lock()
	p.box += text
	p.mu.Unlock()
	return p.fakeReed.PasteSubmit(guid, text, submit)
}

func (p *paneReed) CapturePane(guid string) (string, error) {
	runtime.Gosched()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.CallLog = append(p.CallLog, "CapturePane")
	return "IDLE\n❯ " + p.box, nil
}

// typedCalls returns the pane-writing calls in the reed's call log, in order.
func (p *paneReed) typedCalls() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var typed []string
	for _, call := range p.CallLog {
		if strings.HasPrefix(call, "SendKey:") || strings.HasPrefix(call, "paste:") {
			typed = append(typed, call)
		}
	}
	return typed
}

// pasteLineReed is a fakeReed that appends line to the events file after every paste.
// The provider's hook appends such a line when a pasted command restarts the session.
// An empty line appends nothing.
// A non-nil onPaste runs after every paste, before the line is appended.
type pasteLineReed struct {
	*fakeReed

	eventsPath string
	line       string
	onPaste    func()
}

func (r *pasteLineReed) PasteSubmit(guid, text string, submit bool) error {
	err := r.fakeReed.PasteSubmit(guid, text, submit)
	if r.onPaste != nil {
		r.onPaste()
	}
	if r.line == "" {
		return err
	}
	file, openErr := os.OpenFile(r.eventsPath, os.O_APPEND|os.O_WRONLY, 0o644)
	if openErr != nil {
		return openErr
	}
	defer file.Close()
	if _, writeErr := file.WriteString(r.line + "\n"); writeErr != nil {
		return writeErr
	}
	return err
}
