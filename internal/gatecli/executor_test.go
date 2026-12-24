// `executor_test.go` covers that a tier attempt runs through the executor an execution holds.

package gatecli

import (
	"bytes"
	"context"
	"io"
	"os"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// recordingExecutor keeps every tier run it is handed and answers each with result.
type recordingExecutor struct {
	runs   []tierRun
	result tierResult
}

func (r *recordingExecutor) attempt(_ context.Context, _ io.Writer, run tierRun, _ []string, _ testRequest, _ map[string]bool, _ bool) tierResult {
	r.runs = append(r.runs, run)
	return r.result
}

func TestExecutionRunsTheAttemptThroughTheExecutor(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	recorder := &recordingExecutor{result: tierResult{record: gateslot.RunRecord{Tier: 1, ExitCode: 3, Outcome: "failed"}}}
	var out, stderr bytes.Buffer
	exe := &execution{
		ctx:       context.Background(),
		out:       &out,
		request:   testRequest{root: t.TempDir(), stderr: &stderr},
		runLogDir: t.TempDir(),
		callID:    "executor",
		executor:  recorder,
	}
	// A run with no invocation takes no listing of untracked files, so nothing is spawned.
	run := tierRun{number: 1, tier: gateslot.Tier{Command: "go test ./...", Counter: counterGoJSON}}

	end := exe.runGreenAware(run)

	if len(recorder.runs) != 1 || !reflect.DeepEqual(recorder.runs[0], run) {
		t.Errorf("executor attempts = %+v; want one, of %+v", recorder.runs, run)
	}
	if end.code != 3 || end.halt || !end.ran {
		t.Errorf("runGreenAware() = %+v; want a run that ran with exit 3 and no halt", end)
	}
	if _, err := os.Stat(end.log); err != nil {
		t.Errorf("run log %q: %v; want the record written", end.log, err)
	}
}
