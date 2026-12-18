//go:build !windows

// naming_integration_test.go drives the reed verbs on a real hub.
// It proves that a strand's full name and parent reach its process, and that they survive a server kill and `resume`.
// It proves that `remove` addresses the right strand.
// It also proves that `lym reed list` from the prime lists the prime's and a task worktree's strands together.
// It also proves that the listing flags a hand-retitled pane as drift.

package reedcli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// runVerb runs one reed verb in worktree and returns the decoded envelope; it fails the test on a non-zero exit.
func runVerb(t *testing.T, worktree string, args ...string) map[string]any {
	t.Helper()
	var out bytes.Buffer
	if code := clihelp.ExecuteIn(Command(), worktree, &out, args); code != 0 {
		t.Fatalf("lym reed %v = %d, output: %s", args, code, out.String())
	}
	var env map[string]any
	if err := json.Unmarshal([]byte(strings.TrimSpace(out.String())), &env); err != nil {
		t.Fatalf("lym reed %v output is not valid JSON: %v; got: %q", args, err, out.String())
	}
	return env
}

// statusNames returns every strand name `lym reed status` lists in worktree.
func statusNames(t *testing.T, worktree string) []string {
	t.Helper()
	env := runVerb(t, worktree, "status")
	var names []string
	strands, _ := env["strands"].([]any)
	for _, s := range strands {
		strand, _ := s.(map[string]any)
		name, _ := strand["name"].(string)
		names = append(names, name)
	}
	return names
}

// envProbeCmd returns a --cmd that records "$LYM_STRAND_NAME|$LYM_PARENT" into file, then stays alive.
func envProbeCmd(file string) string {
	return "printf '%s|%s' \"$LYM_STRAND_NAME\" \"$LYM_PARENT\" > '" + file + "'; sleep 300"
}

// waitForProbe polls file until it holds content and returns it.
func waitForProbe(t *testing.T, file string) string {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if b, err := os.ReadFile(file); err == nil && len(b) > 0 {
			return string(b)
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("strand process never wrote %s", file)
	return ""
}

// listRows returns `lym reed list` run in worktree, keyed by strand name.
func listRows(t *testing.T, worktree string) map[string]map[string]any {
	t.Helper()
	env := runVerb(t, worktree, "list")
	rows := map[string]map[string]any{}
	strands, _ := env["strands"].([]any)
	for _, s := range strands {
		row, _ := s.(map[string]any)
		name, _ := row["name"].(string)
		rows[name] = row
	}
	return rows
}

// TestStrandNamingAndList runs the naming and listing claims against one hub with one task worktree.
// The steps run serially in a fixed order.
// The prime strand step adds the prime's worker strand.
// The task step adds the task's two workers, which the listing step then reads from the prime.
// The resume step kills the hub's tmux server and resumes only the task worktree.
// The scenario calls t.Parallel but no step does, because every step shares the one hub and its tmux server.
func TestStrandNamingAndList(t *testing.T) {
	tiergate.Require(t, 2)
	t.Parallel()
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	skipWithoutMultiplexer(t, h)

	const taskSlug = "naming-task"
	hubforge.AddPair(t, h, taskSlug)
	prime := h.PrimeWorktree()
	task := h.PairCodeWorktree(taskSlug)
	for _, wt := range []string{prime, task} {
		t.Cleanup(func() {
			var buf bytes.Buffer
			clihelp.ExecuteIn(Command(), wt, &buf, []string{"down"})
		})
	}

	cfg, err := reedengine.LoadConfig(configengine.Dirs{Anchor: h.Location.AnchorPath()}, "reed")
	if err != nil {
		t.Fatalf("LoadConfig: %v", err)
	}
	primeName := hubforge.TestShortname + ":worker"
	fullFirst := hubforge.TestShortname + ":" + taskSlug + ":worker"
	fullSecond := hubforge.TestShortname + ":" + taskSlug + ":worker-2"
	// The pair is created from the prime, so its parent is the prime's orch strand.
	parent, err := agentname.Format(hubforge.TestShortname, "", agentname.RoleOrch)
	if err != nil {
		t.Fatalf("agentname.Format: %v", err)
	}
	work := t.TempDir()
	first, second := filepath.Join(work, "first.txt"), filepath.Join(work, "second.txt")

	if !t.Run("PrimeStrandHasShortnameAndRoleAndNoParent", func(t *testing.T) {
		probe := filepath.Join(work, "prime.txt")
		env := runVerb(t, prime, "add", "--role", "worker", "--cmd", envProbeCmd(probe))

		if name, _ := env["name"].(string); name != primeName {
			t.Errorf("prime strand name = %q, want %q", name, primeName)
		}
		if got := waitForProbe(t, probe); got != primeName+"|" {
			t.Errorf("prime strand env = %q, want %q (no LYM_PARENT)", got, primeName+"|")
		}
	}) {
		return
	}

	// TaskStrandsGetTheTaskRoleAndTheParent adds the task's two workers and reads them back through status and the process.
	// The second worker is numbered, and the process of the first sees the full name and the prime's orch as parent.
	if !t.Run("TaskStrandsGetTheTaskRoleAndTheParent", func(t *testing.T) {
		runVerb(t, task, "add", "--role", "worker", "--cmd", envProbeCmd(first))
		runVerb(t, task, "add", "--role", "worker", "--cmd", envProbeCmd(second))

		names := statusNames(t, task)
		if !slices.Contains(names, fullFirst) || !slices.Contains(names, fullSecond) {
			t.Fatalf("status names = %v, want %q and %q", names, fullFirst, fullSecond)
		}
		if got, want := waitForProbe(t, first), fullFirst+"|"+parent; got != want {
			t.Errorf("first strand env = %q, want %q", got, want)
		}
	}) {
		return
	}

	// HubWideDirectoryAndDrift relies on the previous steps' strands:
	// the listing from the prime shows its own strand and the task's first worker.
	if !t.Run("HubWideDirectoryAndDrift", func(t *testing.T) {
		rows := listRows(t, prime)
		for _, name := range []string{primeName, fullFirst} {
			row, ok := rows[name]
			if !ok {
				t.Fatalf("list from the prime has no row %q; got %v", name, rows)
			}
			if live, _ := row["live"].(bool); !live {
				t.Errorf("row %q live = false, want true", name)
			}
			if title, _ := row["title"].(string); title != name {
				t.Errorf("row %q title = %q, want its name", name, title)
			}
			if drift, _ := row["drift"].(bool); drift {
				t.Errorf("row %q drift = true before any retitle", name)
			}
			if paneID, _ := row["pane_id"].(string); paneID == "" {
				t.Errorf("row %q has no pane id", name)
			}
		}
		if wt, _ := rows[fullFirst]["worktree"].(string); wt == "" || wt == rows[primeName]["worktree"] {
			t.Errorf("task row worktree = %q, prime row worktree = %v; want each its own", wt, rows[primeName]["worktree"])
		}

		paneID, _ := rows[fullFirst]["pane_id"].(string)
		if err := execkit.Command(cfg.Tmux, "-L", reedengine.ServerName(h.Path), "select-pane", "-t", paneID, "-T", "hand-set").Run(); err != nil {
			t.Fatalf("tmux select-pane: %v", err)
		}

		rows = listRows(t, prime)
		if drift, _ := rows[fullFirst]["drift"].(bool); !drift {
			t.Errorf("retitled row %q drift = false, want true", fullFirst)
		}
		if title, _ := rows[fullFirst]["title"].(string); title != "hand-set" {
			t.Errorf("retitled row title = %q, want %q", title, "hand-set")
		}
		if drift, _ := rows[primeName]["drift"].(bool); drift {
			t.Errorf("untouched row %q drift = true", primeName)
		}
	}) {
		return
	}

	t.Run("ResumeRemoveAndOwnWindowAnchors", func(t *testing.T) {
		// Kill the server, then resume: the replayed process must see the same name and parent.
		if err := execkit.Command(cfg.Tmux, "-L", reedengine.ServerName(h.Path), "kill-server").Run(); err != nil {
			t.Fatalf("tmux kill-server: %v", err)
		}
		if err := os.Remove(first); err != nil {
			t.Fatalf("remove probe: %v", err)
		}
		runVerb(t, task, "resume")
		if got, want := waitForProbe(t, first), fullFirst+"|"+parent; got != want {
			t.Errorf("resumed strand env = %q, want %q", got, want)
		}

		// A role segment and a full name each remove the right strand.
		runVerb(t, task, "remove", "--name", "worker-2")
		names := statusNames(t, task)
		if slices.Contains(names, fullSecond) || !slices.Contains(names, fullFirst) {
			t.Errorf("names after removing worker-2 = %v, want only %q", names, fullFirst)
		}
		runVerb(t, task, "remove", "--name", fullFirst)
		if names = statusNames(t, task); slices.Contains(names, fullFirst) {
			t.Errorf("names after removing the full name = %v, want %q gone", names, fullFirst)
		}

		// An own-window strand is named like any other.
		runVerb(t, task, "add", "--role", "explorer", "--anchor", "own-window", "--cmd", "sleep 300")
		fullExplorer := hubforge.TestShortname + ":" + taskSlug + ":explorer"
		if names = statusNames(t, task); !slices.Contains(names, fullExplorer) {
			t.Errorf("names after adding the own-window strand = %v, want %q", names, fullExplorer)
		}

		// An add with no --anchor opens its strand in a window of its own, with or without a --parent;
		// removing the parent recursively removes both.
		tmuxOut := func(args ...string) string {
			t.Helper()
			out, err := execkit.Command(cfg.Tmux, append([]string{"-L", reedengine.ServerName(h.Path)}, args...)...).Output()
			if err != nil {
				t.Fatalf("tmux %v: %v", args, err)
			}
			return strings.TrimSpace(string(out))
		}
		selvage := selvagePaneID(t, task)
		parentGUID, _ := runVerb(t, task, "add", "--role", "plain", "--cmd", "sleep 300")["guid"].(string)
		childGUID, _ := runVerb(t, task, "add", "--role", "plain-child", "--parent", parentGUID, "--cmd", "sleep 300")["guid"].(string)
		for _, guid := range []string{parentGUID, childGUID} {
			paneID := paneIDForStrandIn(t, task, guid)
			if own := tmuxOut("display-message", "-p", "-t", paneID, "#{@lym_own}"); own != "1" {
				t.Errorf("strand %s window @lym_own = %q, want 1", guid, own)
			}
		}
		if shellPanes := strings.Fields(tmuxOut("list-panes", "-t", selvage, "-F", "#{pane_id}")); !slices.Equal(shellPanes, []string{selvage}) {
			t.Errorf("shell window panes = %v, want only the Selvage pane %s", shellPanes, selvage)
		}
		runVerb(t, task, "remove", "--recursive", parentGUID)
		if names = statusNames(t, task); slices.Contains(names, hubforge.TestShortname+":"+taskSlug+":plain") || slices.Contains(names, hubforge.TestShortname+":"+taskSlug+":plain-child") {
			t.Errorf("names after the recursive remove = %v, want both default-anchor strands gone", names)
		}
	})
}
