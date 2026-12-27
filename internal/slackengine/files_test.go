// files_test.go covers the forwarding file, the connection check, the away record
// and the token and setup files, each in a temporary directory.

package slackengine_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestForwarding(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	now := time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)
	forwardingPath := func(t *testing.T) string {
		t.Helper()
		return filepath.Join(t.TempDir(), "slack", slackengine.ForwardingFileName)
	}

	t.Run("MissingFileHoldsNoOrchAndNoButtonIsOn", func(t *testing.T) {
		t.Parallel()
		path := forwardingPath(t)
		if orchs, err := slackengine.ReadForwarding(path); err != nil || len(orchs) != 0 {
			t.Errorf("ReadForwarding(missing) = %v, %v; want none", orchs, err)
		}
		if on, err := slackengine.ForwardingOn(path, "ly:orch"); err != nil || on {
			t.Errorf("ForwardingOn(missing) = %v, %v; want off", on, err)
		}
	})

	t.Run("WritesReadBackSortedWithAnOffOrchLeftOutAndARepeatIsUnchanged", func(t *testing.T) {
		t.Parallel()
		path := forwardingPath(t)
		steps := []struct {
			orch        string
			on          bool
			wantChanged bool
			wantOn      []string
		}{
			{"ly:payments:orch", true, true, []string{"ly:payments:orch"}},
			{"ly:orch", true, true, []string{"ly:orch", "ly:payments:orch"}},
			{"ly:orch", true, false, []string{"ly:orch", "ly:payments:orch"}},
			{"ly:payments:orch", false, true, []string{"ly:orch"}},
			{"ly:payments:orch", false, false, []string{"ly:orch"}},
			{"ly:other:orch", false, false, []string{"ly:orch"}},
		}
		for i, step := range steps {
			changed, err := slackengine.WriteForwarding(path, step.orch, step.on, now)
			if err != nil || changed != step.wantChanged {
				t.Fatalf("WriteForwarding #%d (%s, %v) = %v, %v; want changed %v", i+1, step.orch, step.on, changed, err, step.wantChanged)
			}
			orchs, err := slackengine.ReadForwarding(path)
			if err != nil {
				t.Fatalf("ReadForwarding after write #%d = %v", i+1, err)
			}
			if diff := cmp.Diff(step.wantOn, orchs); diff != "" {
				t.Errorf("ReadForwarding after write #%d mismatch (-want +got):\n%s", i+1, diff)
			}
			if on, err := slackengine.ForwardingOn(path, step.orch); err != nil || on != step.on {
				t.Errorf("ForwardingOn(%s) after write #%d = %v, %v; want %v", step.orch, i+1, on, err, step.on)
			}
		}
	})

	t.Run("UndecodableFileIsAnErrorNamingIt", func(t *testing.T) {
		t.Parallel()
		path := forwardingPath(t)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatalf("MkdirAll = %v", err)
		}
		if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
			t.Fatalf("WriteFile = %v", err)
		}
		if _, err := slackengine.ReadForwarding(path); err == nil || !strings.Contains(err.Error(), path) {
			t.Errorf("ReadForwarding({) = %v; want an error naming %s", err, path)
		}
		if on, err := slackengine.ForwardingOn(path, "ly:orch"); err == nil || on {
			t.Errorf("ForwardingOn({) = %v, %v; want an error and off", on, err)
		}
	})
}

func TestConnected(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("MissingDirectoryReadsDisconnected", func(t *testing.T) {
		t.Parallel()
		geom := newGeometry(t)
		if connected, err := slackengine.Connected(geom.MachinePaths()); err != nil || connected {
			t.Errorf("Connected(no directory) = %v, %v; want disconnected", connected, err)
		}
	})

	t.Run("HeldLockReadsConnectedAndFreeLockReadsDisconnectedAndStaysFree", func(t *testing.T) {
		t.Parallel()
		geom := newGeometry(t)
		if err := os.MkdirAll(filepath.Dir(geom.SocketLockPath), 0o700); err != nil {
			t.Fatalf("MkdirAll = %v", err)
		}
		held, acquired, err := lock.TryAcquireWriteLock(geom.SocketLockPath)
		if err != nil || !acquired {
			t.Fatalf("TryAcquireWriteLock = %v, %v; want the lock", acquired, err)
		}
		if connected, err := slackengine.Connected(geom.MachinePaths()); err != nil || !connected {
			t.Errorf("Connected(lock held) = %v, %v; want connected", connected, err)
		}
		if err := held.Release(); err != nil {
			t.Fatalf("Release = %v", err)
		}
		if connected, err := slackengine.Connected(geom.MachinePaths()); err != nil || connected {
			t.Errorf("Connected(lock free) = %v, %v; want disconnected", connected, err)
		}
		again, acquired, err := lock.TryAcquireWriteLock(geom.SocketLockPath)
		if err != nil || !acquired {
			t.Fatalf("TryAcquireWriteLock after Connected = %v, %v; want the lock left free", acquired, err)
		}
		if err := again.Release(); err != nil {
			t.Errorf("Release = %v", err)
		}
	})
}

func TestAwayFollowsTheOrchAboveUnlessSetAtTheOrch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// Both beams stand below the prime.
	const otherOrch = "ly:other:orch"
	record := slackengine.AwayRecord{
		Path: filepath.Join(t.TempDir(), "slack", slackengine.AwayFileName),
		Above: func() (map[string]string, error) {
			return map[string]string{paymentsOrch: primeOrch, otherOrch: primeOrch}, nil
		},
	}
	hour := func(n int) time.Time { return time.Date(2026, 11, 5, n, 0, 0, 0, time.FixedZone("CET", 3600)) }
	away := func(n int) string {
		return fmt.Sprintf("operator is away since 2026-11-05 %02d:00 +01:00: ask nothing you may settle yourself", n)
	}
	present := func(n int) string { return fmt.Sprintf("operator is present since 2026-11-05 %02d:00 +01:00", n) }
	const never = "operator is present"
	all, none := []string{primeOrch, otherOrch, paymentsOrch}, []string{}
	// Step n is made at hour n.
	steps := []struct {
		orch        string
		setting     slackengine.AwaySetting
		wantChanged []string
		wantAway    []string
		// wantLines are the state lines of the prime, other and payments.
		wantLines [3]string
	}{
		{primeOrch, slackengine.AwayOff, none, none, [3]string{never, never, never}},
		{primeOrch, slackengine.AwayOn, all, all, [3]string{away(2), away(2), away(2)}},
		{primeOrch, slackengine.AwayOn, none, all, [3]string{away(2), away(2), away(2)}},
		// A typed line ends an inherited away for that beam alone, until away is set above it again.
		{paymentsOrch, slackengine.AwayEnded, []string{paymentsOrch}, []string{primeOrch, otherOrch}, [3]string{away(2), away(2), present(4)}},
		{primeOrch, slackengine.AwayOn, []string{paymentsOrch}, all, [3]string{away(2), away(2), away(5)}},
		// A value of its own stands against every change above it.
		{otherOrch, slackengine.AwayOff, []string{otherOrch}, []string{primeOrch, paymentsOrch}, [3]string{away(2), present(6), away(5)}},
		{primeOrch, slackengine.AwayOff, []string{primeOrch, paymentsOrch}, none, [3]string{present(7), present(6), present(7)}},
		{primeOrch, slackengine.AwayOn, []string{primeOrch, paymentsOrch}, []string{primeOrch, paymentsOrch}, [3]string{away(8), present(6), away(8)}},
		{otherOrch, slackengine.AwayOn, []string{otherOrch}, all, [3]string{away(8), away(9), away(8)}},
		{primeOrch, slackengine.AwayEnded, []string{primeOrch, paymentsOrch}, []string{otherOrch}, [3]string{present(10), away(9), present(10)}},
		{otherOrch, slackengine.AwayInherit, []string{otherOrch}, none, [3]string{present(10), present(10), present(10)}},
		{primeOrch, slackengine.AwayShown, all, all, [3]string{away(12), away(12), away(12)}},
		// A Slack message to a beam that is away already leaves it following.
		{paymentsOrch, slackengine.AwayShown, none, all, [3]string{away(12), away(12), away(12)}},
		{primeOrch, slackengine.AwayOff, all, none, [3]string{present(14), present(14), present(14)}},
		{paymentsOrch, slackengine.AwayOn, []string{paymentsOrch}, []string{paymentsOrch}, [3]string{present(14), present(14), away(15)}},
		// A Slack message to an orch the operator is away from leaves an away that a typed line ended below it ended.
		{primeOrch, slackengine.AwayOn, []string{primeOrch, otherOrch}, all, [3]string{away(16), away(16), away(15)}},
		{paymentsOrch, slackengine.AwayEnded, []string{paymentsOrch}, []string{primeOrch, otherOrch}, [3]string{away(16), away(16), present(17)}},
		{primeOrch, slackengine.AwayShown, none, []string{primeOrch, otherOrch}, [3]string{away(16), away(16), present(17)}},
		{paymentsOrch, slackengine.AwayOn, []string{paymentsOrch}, all, [3]string{away(16), away(16), away(19)}},
	}
	for i, step := range steps {
		n := i + 1
		_, changes, err := record.Set(step.orch, step.setting, hour(n))
		if err != nil {
			t.Fatalf("Set #%d (%s, %s) = %v", n, step.orch, step.setting, err)
		}
		changed := []string{}
		for _, change := range changes {
			changed = append(changed, change.Orch)
		}
		if diff := cmp.Diff(step.wantChanged, changed); diff != "" {
			t.Errorf("orchs changed by step #%d mismatch (-want +got):\n%s", n, diff)
		}
		if err := record.MarkAnswered(step.orch, 7); err != nil {
			t.Fatalf("MarkAnswered #%d = %v", n, err)
		}
		orchs, err := record.AwayOrchs()
		if err != nil {
			t.Fatalf("AwayOrchs after step #%d = %v", n, err)
		}
		if diff := cmp.Diff(step.wantAway, orchs); diff != "" {
			t.Errorf("AwayOrchs after step #%d mismatch (-want +got):\n%s", n, diff)
		}
		for j, orch := range all {
			if got, err := record.Read(orch); err != nil || got.Line() != step.wantLines[j] {
				t.Errorf("Read(%s) after step #%d reads %q, %v; want %q", orch, n, got.Line(), err, step.wantLines[j])
			}
		}
	}
	if got, err := record.Read(primeOrch); err != nil || got.Answered != 7 {
		t.Errorf("Read(%s).Answered = %d, %v; want 7", primeOrch, got.Answered, err)
	}

	// A repeat of the away drops a prompt still waiting for its origin and keeps the time.
	if err := record.MarkUndecided(paymentsOrch, "prompt", hour(20)); err != nil {
		t.Fatalf("MarkUndecided = %v", err)
	}
	repeated, changes, err := record.Set(paymentsOrch, slackengine.AwayOn, hour(21))
	if err != nil || len(changes) != 0 || repeated.Undecided != "" || !repeated.Since.Equal(hour(19)) {
		t.Errorf("Set of a repeat = %+v, changes %v, %v; want no undecided prompt, since %s", repeated, changes, err, hour(19))
	}
	if stored, err := record.Read(paymentsOrch); err != nil || stored.Undecided != "" {
		t.Errorf("Read after the repeat = %+v, %v; want no undecided prompt", stored, err)
	}

	if _, _, err := record.Set(primeOrch, slackengine.AwayInherit, hour(18)); err == nil || !strings.Contains(err.Error(), "way forward") {
		t.Errorf("Set(%s, inherit) = %v; want a refusal with a way forward", primeOrch, err)
	}
	// A Slack message to the prime drops the prompt that waits for its origin at a beam that follows it.
	if _, _, err := record.Set(paymentsOrch, slackengine.AwayInherit, hour(18)); err != nil {
		t.Fatalf("Set(%s, inherit) = %v", paymentsOrch, err)
	}
	if err := record.MarkUndecided(paymentsOrch, "prompt", hour(18)); err != nil {
		t.Fatalf("MarkUndecided = %v", err)
	}
	if _, _, err := record.Set(primeOrch, slackengine.AwayShown, hour(19)); err != nil {
		t.Fatalf("Set(%s, shown) = %v", primeOrch, err)
	}
	if got, err := record.Read(paymentsOrch); err != nil || !got.On || got.Undecided != "" {
		t.Errorf("Read(%s) after the message to the prime = %+v, %v; want away with no undecided prompt", paymentsOrch, got, err)
	}
	// An order of the orchs that does not read keeps nobody from ending their away at the prime.
	unordered := record
	unordered.Above = func() (map[string]string, error) { return nil, errors.New("a pair record does not read") }
	if got, _, err := unordered.Set(primeOrch, slackengine.AwayOff, hour(22)); err != nil || got.On {
		t.Errorf("Set(%s, off) with no order = %+v, %v; want the operator present", primeOrch, got, err)
	}
	if got, err := unordered.Read(primeOrch); err != nil || got.On {
		t.Errorf("Read(%s) with no order = %+v, %v; want the operator present", primeOrch, got, err)
	}
	if err := os.WriteFile(record.Path, []byte("{"), 0o600); err != nil {
		t.Fatalf("WriteFile = %v", err)
	}
	if got, err := record.Read(primeOrch); err == nil || !strings.Contains(err.Error(), record.Path) {
		t.Errorf("Read({) = %+v, %v; want an error naming %s", got, err, record.Path)
	}
	if _, changes, err := record.Set(primeOrch, slackengine.AwayOn, hour(19)); err == nil || len(changes) != 0 {
		t.Errorf("Set over { = %v, %v; want an error and no change", changes, err)
	}
}

func TestCredentialFiles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("CredentialsReadBackWithPrivateModesAndTheBotTokenUnderToken", func(t *testing.T) {
		t.Parallel()
		dir := filepath.Join(t.TempDir(), "credentials")
		path := filepath.Join(dir, slackengine.TokenFileName)
		want := slackengine.Credentials{BotToken: "xoxb-secret", AppToken: "xapp-secret", AppID: "A1"}
		if err := slackengine.WriteCredentials(path, want); err != nil {
			t.Fatalf("WriteCredentials = %v", err)
		}
		got, err := slackengine.ReadCredentials(path)
		if err != nil || got != want {
			t.Errorf("ReadCredentials = %+v, %v; want %+v", got, err, want)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("ReadFile = %v", err)
		}
		var keys map[string]string
		if err := json.Unmarshal(raw, &keys); err != nil || keys["token"] != "xoxb-secret" {
			t.Errorf("credential file = %s (%v); want the bot token under the key token", raw, err)
		}
		if runtime.GOOS != "windows" {
			assertMode(t, path, 0o600)
			assertMode(t, dir, 0o700)
		}
	})

	t.Run("MissingFileReadsZeroCredentialsMissingBothTokens", func(t *testing.T) {
		t.Parallel()
		got, err := slackengine.ReadCredentials(filepath.Join(t.TempDir(), slackengine.TokenFileName))
		if err != nil || got != (slackengine.Credentials{}) {
			t.Errorf("ReadCredentials(missing) = %+v, %v; want zero credentials", got, err)
		}
		if diff := cmp.Diff([]string{"bot token (xoxb-)", "app-level token (xapp-)"}, got.Missing()); diff != "" {
			t.Errorf("Missing() mismatch (-want +got):\n%s", diff)
		}
	})

	t.Run("SetupReadsBackWithAPrivateMode", func(t *testing.T) {
		t.Parallel()
		path := filepath.Join(t.TempDir(), "slack", slackengine.SetupFileName)
		want := slackengine.Setup{OperatorID: "U456"}
		if err := slackengine.WriteSetup(path, want); err != nil {
			t.Fatalf("WriteSetup = %v", err)
		}
		got, found, err := slackengine.ReadSetup(path)
		if err != nil || !found || got != want {
			t.Errorf("ReadSetup = %+v, %v, %v; want %+v found", got, found, err, want)
		}
		if runtime.GOOS != "windows" {
			assertMode(t, path, 0o600)
		}
		if err := slackengine.SetOperator(path, "U789"); err != nil {
			t.Fatalf("SetOperator = %v", err)
		}
		wantReplaced := slackengine.Setup{OperatorID: "U789"}
		if got, found, err := slackengine.ReadSetup(path); err != nil || !found || got != wantReplaced {
			t.Errorf("ReadSetup after SetOperator = %+v, %v, %v; want %+v", got, found, err, wantReplaced)
		}
		unknownKeyPath := filepath.Join(t.TempDir(), "slack", slackengine.SetupFileName)
		if err := os.MkdirAll(filepath.Dir(unknownKeyPath), 0o700); err != nil {
			t.Fatalf("MkdirAll = %v", err)
		}
		if err := os.WriteFile(unknownKeyPath, []byte(`{"newer_key":"kept"}`), 0o600); err != nil {
			t.Fatalf("WriteFile = %v", err)
		}
		if err := slackengine.SetOperator(unknownKeyPath, "U1"); err != nil {
			t.Fatalf("SetOperator(file with an unknown key) = %v", err)
		}
		raw, err := os.ReadFile(unknownKeyPath)
		if err != nil {
			t.Fatalf("ReadFile = %v", err)
		}
		var keys map[string]string
		wantKeys := map[string]string{"newer_key": "kept", "operator_id": "U1"}
		if err := json.Unmarshal(raw, &keys); err != nil || !cmp.Equal(keys, wantKeys) {
			t.Errorf("setup file after SetOperator = %s (%v); want the keys %v", raw, err, wantKeys)
		}
	})

	t.Run("RequireConfiguredNamesTheVerbThatWritesWhatIsMissing", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		geom := slackengine.Geometry{
			TokenPath: filepath.Join(root, "credentials", slackengine.TokenFileName),
			SetupPath: filepath.Join(root, "slack", slackengine.SetupFileName),
		}
		const botKind, appKind = "bot token (xoxb-)", "app-level token (xapp-)"
		tokenRows := []struct {
			name        string
			credentials slackengine.Credentials
			wantNamed   []string
			wantAbsent  []string
		}{
			{"NoTokens", slackengine.Credentials{}, []string{botKind, appKind}, nil},
			{"BotTokenAlone", slackengine.Credentials{BotToken: "xoxb-secret"}, []string{appKind}, []string{botKind}},
			{"AppTokenAlone", slackengine.Credentials{AppToken: "xapp-secret"}, []string{botKind}, []string{appKind}},
		}
		for _, row := range tokenRows {
			if err := slackengine.WriteCredentials(geom.TokenPath, row.credentials); err != nil {
				t.Fatalf("WriteCredentials = %v", err)
			}
			_, _, err := slackengine.RequireConfigured(geom)
			if err == nil || !strings.Contains(err.Error(), "lym slack login") {
				t.Fatalf("RequireConfigured(%s) = %v; want an error naming lym slack login", row.name, err)
			}
			for _, kind := range row.wantNamed {
				if !strings.Contains(err.Error(), kind) {
					t.Errorf("RequireConfigured(%s) = %v; want it to name the %s", row.name, err, kind)
				}
			}
			for _, kind := range row.wantAbsent {
				if strings.Contains(err.Error(), kind) {
					t.Errorf("RequireConfigured(%s) = %v; want it not to name the %s", row.name, err, kind)
				}
			}
		}

		bothTokens := slackengine.Credentials{BotToken: "xoxb-secret", AppToken: "xapp-secret", AppID: "A1"}
		if err := slackengine.WriteCredentials(geom.TokenPath, bothTokens); err != nil {
			t.Fatalf("WriteCredentials = %v", err)
		}
		if _, _, err := slackengine.RequireConfigured(geom); err == nil || !strings.Contains(err.Error(), "lym slack setup --operator") {
			t.Errorf("RequireConfigured(no setup) = %v; want an error naming lym slack setup --operator", err)
		}
		want := slackengine.Setup{OperatorID: "U456"}
		if err := slackengine.WriteSetup(geom.SetupPath, want); err != nil {
			t.Fatalf("WriteSetup = %v", err)
		}
		credentials, setup, err := slackengine.RequireConfigured(geom)
		if err != nil || credentials != bothTokens || setup != want {
			t.Errorf("RequireConfigured(both) = %+v, %+v, %v; want %+v and %+v", credentials, setup, err, bothTokens, want)
		}
	})
}

// assertMode fails the test when the file or directory at path has permission bits other than want.
func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("Stat(%q) = %v", path, err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Errorf("mode of %q = %o; want %o", path, got, want)
	}
}
