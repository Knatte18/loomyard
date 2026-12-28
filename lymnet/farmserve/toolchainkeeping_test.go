// toolchainkeeping_test.go covers which unused toolchain distributions a running server removes.
// It also covers what becomes of the connections whose callers were told of them.

package farmserve

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

func TestARunningServerRemovesAnUnusedToolchainOnlyOnceNoCallerCountsOnIt(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	digested := farmwire.Toolchain{Language: farmwire.LanguageGo, Version: "go1.99.0", Digest: strings.Repeat("a", 64)}
	undigested := farmwire.Toolchain{Language: "dotnet", Version: "8.0.100"}
	const week = 7 * 24 * time.Hour
	tests := []struct {
		name      string
		toolchain farmwire.Toolchain
		// unused is how long ago the distribution was last used.
		unused time.Duration
		// connect readies a connection told of the distribution, before the looks; nil makes no connection.
		connect func(c *connection)
		// between is done on the machine after the looks that leave the distribution in place; nil does nothing.
		between func(m *machine)
		// wantTold says a new connection is told of the distribution before the looks.
		wantTold, wantKept, wantClosed bool
	}{
		{name: "NoCallerIsConnected", toolchain: digested, unused: week + time.Hour},
		{name: "ItHasTheNameOfAnEarlierBuild", toolchain: undigested, unused: week + time.Hour},
		{name: "ItWasUsedWithinTheWeek", toolchain: digested, unused: week - time.Hour, wantTold: true, wantKept: true},
		{name: "AnIdleCallerWasToldOfIt", toolchain: digested, unused: week + time.Hour,
			connect: func(*connection) {}, wantClosed: true},
		{name: "ACallerWithALeaseWasToldOfIt", toolchain: undigested, unused: week + time.Hour,
			connect: func(c *connection) { c.runs[1] = &callerRun{} }, wantKept: true},
		{name: "ACallerWasProvisionedWithIt", toolchain: digested, unused: week + time.Hour,
			connect: func(c *connection) {
				c.toolchains = []farmwire.Toolchain{digested}
				close(c.provisioned)
			}, wantKept: true},
		{name: "ACallerSendsAnotherMeanwhile", toolchain: digested, unused: week + time.Hour,
			connect: func(c *connection) { c.toolchains = []farmwire.Toolchain{undigested} }, wantKept: true},
		{name: "ARunOfItsVersionStartsBetweenTheLooks", toolchain: digested, unused: week + time.Hour,
			between: func(m *machine) { m.markToolchainsUsed([]farmwire.Toolchain{digested.VersionOnly()}) }, wantKept: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			noTools := func() (string, string) { return "", "" }
			m := &machine{toolchains: t.TempDir(), readTools: noTools}
			// The caller is connected to another server that shares the toolchain parent.
			sharing := &machine{toolchains: m.toolchains, readTools: noTools}
			dir := distributionDir(m.toolchains, tt.toolchain)
			program := mustLanguage(t, tt.toolchain.Language).binaryIn(dir)
			mustDo(t, os.MkdirAll(filepath.Dir(program), 0o755))
			mustDo(t, os.WriteFile(program, []byte("binary"), 0o755))
			lastUse := time.Now().Add(-tt.unused)
			mustDo(t, os.Chtimes(dir, lastUse, lastUse))
			var live []*connection
			var closed <-chan struct{}
			if tt.connect != nil {
				farmEnd, callerEnd := callerPair(t)
				c := connectionOn(farmEnd, sharing)
				c.told = []farmwire.Toolchain{tt.toolchain}
				tt.connect(c)
				live, closed = []*connection{c}, closedBy(callerEnd)
			}

			told := slices.Contains(m.state(nil).Toolchains, tt.toolchain)
			for range 2 {
				m.lookAtToolchains(nil)
				sharing.lookAtToolchains(live)
			}
			if _, err := os.Stat(program); err != nil {
				t.Fatalf("stat of the distribution's program after two looks = %v; want it left for one more", err)
			}
			if tt.between != nil {
				tt.between(m)
			}
			m.lookAtToolchains(nil)

			if told != tt.wantTold {
				t.Errorf("a Hello names the distribution = %v; want %v", told, tt.wantTold)
			}
			if _, err := os.Stat(dir); os.IsNotExist(err) == tt.wantKept {
				t.Errorf("stat of the distribution = %v; want it kept %v", err, tt.wantKept)
			}
			if left, err := filepath.Glob(filepath.Join(filepath.Dir(dir), ".incoming-*")); err != nil || len(left) != 0 {
				t.Errorf("staging directories = %q, %v; want none left", left, err)
			}
			if tt.wantClosed {
				select {
				case <-closed:
				case <-time.After(awaitDeadline):
					t.Error("the connection of the idle caller stays open; want it closed")
				}
			} else if tt.connect != nil {
				if err := live[0].conn.Send(farmwire.Frame{Type: farmwire.FrameQueueReport}); err != nil {
					t.Errorf("Send() over the connection after the looks = %v; want it left open", err)
				}
			}
		})
	}
}
