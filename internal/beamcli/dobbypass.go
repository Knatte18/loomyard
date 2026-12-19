// dobbypass.go runs the dobby's batten passes, each inside the dobby's own process on a goroutine of its own.
// It also reads the error text a pass leaves.

package beamcli

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

const (
	// passErrorTailBytes bounds how much of a pass's output dobby keeps to read its error text from.
	passErrorTailBytes = 16 << 10
	// passErrorTextRunes bounds the error text of a pass that printed no envelope.
	passErrorTextRunes = 500
)

// passArgs returns the arguments of a `lym batten run <slug>` pass with the hidden flags asked for.
// resumeParked marks the dobby's resume pass of a parked run, which sets the park aside.
func passArgs(slug string, continuePass, noReopen, resumeParked bool) []string {
	args := []string{"batten", "run", slug}
	if continuePass {
		args = append(args, "--continue-pass")
	}
	if noReopen {
		args = append(args, "--no-reopen")
	}
	if resumeParked {
		args = append(args, "--"+shedrun.ResumeParkedFlag)
	}
	return args
}

// spawnPass runs the batten pass whose arguments passArgs built for geom, inside this process on a goroutine of its own.
// The pass runs as `lym <args>` would in the prime's anchor, and its own children are started as before.
// It delivers the pass's exit once: its exit code, and the error text its output carries.
// The pass registers its in-process record in the run-process registry, so dobby registers nothing.
// A panic of the pass, or of a goroutine it started, ends that pass alone with dobbyengine.PassExitPanicked.
// In a test binary it runs no pass and returns dobbyengine.ErrSpawnUnderTest, so no test's dobby drives a real run.
func spawnPass(geom dobbyengine.Geometry, args []string) (<-chan dobbyengine.PassExit, error) {
	if testing.Testing() {
		return nil, dobbyengine.ErrSpawnUnderTest
	}
	logger.Info("beamcli: started batten pass in process", "args", args, "dir", geom.PrimeAnchor)
	exit := make(chan dobbyengine.PassExit, 1)
	go func() {
		output := &tailBuffer{limit: passErrorTailBytes}
		// passArgs leads with the batten group, which is the root of the command tree the pass runs.
		code := battencli.RunPassInProcess(context.Background(), geom.PrimeAnchor, args[1:], output)
		exit <- dobbyengine.PassExit{Code: code, Error: passErrorText(output.Bytes(), code)}
	}()
	return exit, nil
}

// tailBuffer keeps the last limit bytes written to it.
type tailBuffer struct {
	mu    sync.Mutex
	limit int
	data  []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data = append(b.data, p...)
	if extra := len(b.data) - b.limit; extra > 0 {
		b.data = b.data[extra:]
	}
	return len(p), nil
}

// Bytes returns a copy of what the buffer holds.
func (b *tailBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.data)
}

// passErrorText reads the error text of a pass from what it printed:
// the error of the last JSON envelope line, else the tail of the output, else a line naming a non-zero exit code.
func passErrorText(printed []byte, code int) string {
	lines := strings.Split(strings.TrimSpace(string(printed)), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var envelope struct {
			Error string `json:"error"`
		}
		if json.Unmarshal([]byte(line), &envelope) == nil && envelope.Error != "" {
			return envelope.Error
		}
	}
	if text := strings.TrimSpace(string(printed)); text != "" {
		runes := []rune(text)
		if len(runes) > passErrorTextRunes {
			runes = runes[len(runes)-passErrorTextRunes:]
		}
		return string(runes)
	}
	if code != 0 {
		return fmt.Sprintf("the pass exited %d with no error text", code)
	}
	return ""
}
