//go:build !windows

// listingbound_integration_test.go covers that the listings a gate call makes before its first tier end with its context.
// The programs that list are shell scripts whose child outlives them and holds their output.

package gatecli

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/rustimpact"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// Not parallel: it sets PATH.
func TestListingsEndWithTheirContextWhenTheProgramsChildHoldsTheOutput(t *testing.T) {
	tiergate.Require(t, 1)

	bin := t.TempDir()
	pidFile := filepath.Join(bin, "child-pids")
	children := func() []string {
		content, _ := os.ReadFile(pidFile)
		return strings.Fields(string(content))
	}
	t.Cleanup(func() {
		for _, child := range children() {
			if pid, err := strconv.Atoi(child); err == nil {
				_ = proc.KillPID(pid)
			}
		}
	})
	wrapper := fmt.Sprintf("#!/bin/sh\nsh -c 'echo $$ >> \"%s\"; exec sleep 60'\nexit 0\n", pidFile)
	// The exiting program ends at once, so the kill of its process group never reaches the child it leaves.
	exiting := fmt.Sprintf("#!/bin/sh\nsh -c 'echo $$ >> \"%s\"; exec sleep 60' &\nexit 0\n", pidFile)
	for program, script := range map[string]string{"go": wrapper, "cargo": wrapper, "exiting-go": exiting} {
		if err := os.WriteFile(filepath.Join(bin, program), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	root := t.TempDir()
	plankit.WriteTree(t, root, map[string]string{"go.mod": "module example.com/m\n\ngo 1.22\n"})

	listings := map[string]struct {
		wantErr bool
		list    func(ctx context.Context) error
	}{
		"go list": {true, func(ctx context.Context) error {
			_, err := scanGuards(ctx, scope{form: scopeComputed, whole: true, guardDir: "."}, root)
			return err
		}},
		"go list of the main packages": {true, func(ctx context.Context) error {
			_, err := impactset.ModuleMainPackages(ctx, root)
			return err
		}},
		"cargo metadata": {true, func(ctx context.Context) error {
			_, err := rustimpact.ReadMembers(ctx, nil, root, ".")
			return err
		}},
		"go list of a pattern whose go has exited": {false, func(context.Context) error {
			_, err := expandPackages(context.Background(), filepath.Join(bin, "exiting-go"), root, gateslot.Tier{}, []string{"./..."}, nil)
			return err
		}},
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	ended := make(chan string, len(listings))
	for name, listing := range listings {
		go func() {
			if err := listing.list(ctx); (err != nil) != listing.wantErr {
				t.Errorf("%s: error = %v; want an error %t", name, err, listing.wantErr)
			}
			ended <- name
		}()
	}
	pollkit.WaitFor(t, time.Minute, 20*time.Millisecond, "every program to start its child", func() bool {
		return len(children()) == len(listings)
	})

	cancel()

	if !pollkit.Until(30*time.Second, 20*time.Millisecond, func() bool { return len(ended) == len(listings) }) {
		t.Errorf("%d of %d listings ended within 30s of their context; want all of them, before their program's child ends", len(ended), len(listings))
		// The listings use t, so the test outlives them; they end once nothing holds their output.
		for _, child := range children() {
			if pid, err := strconv.Atoi(child); err == nil {
				_ = proc.KillPID(pid)
			}
		}
		for range listings {
			<-ended
		}
	}
}
