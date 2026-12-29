// broadsigning_test.go drives commits on a hub whose user signs commits with a program that waits for an answer.

package fabricengine_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// Not parallel: it sets the process's global git config.
func TestCommitSigning_OnlyACodeCommitRunsTheUsersSigningProgram(t *testing.T) {
	tiergate.Require(t, 1)

	h := newBroadHub(t)
	f, err := fabricengine.Open(h.Location)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	dir := t.TempDir()
	asked, answer := filepath.Join(dir, "asked"), filepath.Join(dir, "answer")
	program, config := filepath.Join(dir, "signer"), filepath.Join(dir, "gitconfig")
	// The program also ends once the test's directory is gone, so a failing test leaves none running.
	script := "#!/bin/sh\n: > '" + asked + "'\nwhile [ -e '" + program + "' ] && [ ! -e '" + answer + "' ]; do sleep 0.05; done\nexit 1\n"
	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		t.Fatalf("write the signing program: %v", err)
	}
	settings := "[include]\n\tpath = " + os.Getenv("GIT_CONFIG_GLOBAL") + "\n[commit]\n\tgpgsign = true\n[gpg]\n\tprogram = " + program + "\n"
	syncWrite(t, config, settings)
	t.Setenv("GIT_CONFIG_GLOBAL", config)

	boardFile, recordsFile := filepath.Join(h.BoardDir(), "first.txt"), filepath.Join(h.PrimeRecords(), "_lym", "first.md")
	unsigned := make(chan error, 2)
	go func() {
		_, _, err := fabricengine.NewBolt(h.BoardDir()).CommitWritten("first", func() ([]string, error) {
			return []string{"first.txt"}, os.WriteFile(boardFile, []byte("first\n"), 0o644)
		}, fabricengine.SyncOptions{})
		unsigned <- err
	}()
	syncWrite(t, recordsFile, "first\n")
	go func() {
		_, err := f.Commit([]string{"_lym/first.md"}, "first", nil, fabricengine.SyncOptions{})
		unsigned <- err
	}()
	// The deadline only bounds a failing test, whose commits wait in the signing program.
	deadline := time.After(20 * time.Second)
	for range cap(unsigned) {
		select {
		case err := <-unsigned:
			if err != nil {
				t.Errorf("a board or records commit error = %v; want it made with no signature", err)
			}
		case <-deadline:
			syncWrite(t, answer, "")
			t.Fatal("a board or records commit still waits for the user's signing program; want it to end without one")
		}
	}
	if _, err := os.Stat(asked); err == nil {
		t.Error("a board or records commit ran the user's signing program; want none run")
	}

	syncWrite(t, answer, "")
	syncWrite(t, filepath.Join(h.PrimeWorktree(), "code.txt"), "code\n")
	_, err = f.Commit([]string{"code.txt"}, "code", nil, fabricengine.SyncOptions{})
	if _, statErr := os.Stat(asked); err == nil || statErr != nil {
		t.Errorf("a code commit error = %v and the signing program's mark = %v; want the program run and its refusal to fail the commit", err, statErr)
	}
}
