// record_test.go tests the owner record: registering, listing with pruning, owner grouping and the liveness seams.

package runproc

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// deadPID is above the kernel's pid_max (at most 2^22), so no process carries it.
const deadPID = 1 << 30

// listPIDs returns the pid of each record, in the records' order.
func listPIDs(t *testing.T, records []Record) []int {
	t.Helper()
	var pids []int
	for _, record := range records {
		pids = append(pids, record.PID)
	}
	return pids
}

// dirEntries returns the paths of the entries in dir.
func dirEntries(t *testing.T, dir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil {
		t.Fatalf("Glob(%s): %v", dir, err)
	}
	return matches
}

func TestRegisterAndList(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()

	self := SelfRecord(RoleDriver)
	if self.PID != os.Getpid() || self.StartTime == "" || self.Role != RoleDriver || !slices.Equal(self.Argv, os.Args) {
		t.Fatalf("SelfRecord(driver) = %+v; want the test process's pid, a start time, the role and os.Args", self)
	}
	wantGroup := 0
	stats, err := proc.ListStats()
	if err != nil {
		t.Fatalf("ListStats: %v", err)
	}
	for _, entry := range stats {
		if entry.PID == os.Getpid() && entry.PGID == os.Getpid() {
			wantGroup = os.Getpid()
		}
	}
	if self.PGID != wantGroup {
		t.Errorf("SelfRecord(driver).PGID = %d; want %d", self.PGID, wantGroup)
	}

	if err := Register(dir, "slug", self); err != nil {
		t.Fatalf("Register: %v", err)
	}
	if err := Register(dir, "slug", self); err != nil {
		t.Fatalf("Register again: %v", err)
	}
	if files := dirEntries(t, filepath.Join(dir, "slug")); len(files) != 2 {
		t.Errorf("owner directory after two registers = %v; want one record file and its lock file", files)
	}
	listed, err := List(dir, "slug")
	if err != nil || len(listed) != 1 {
		t.Fatalf("List(slug) = %+v, %v; want the one record", listed, err)
	}
	got := listed[0]
	if got.PID != self.PID || got.PGID != self.PGID || got.StartTime != self.StartTime || got.Role != self.Role || !slices.Equal(got.Argv, self.Argv) || !got.RegisteredAt.Equal(self.RegisteredAt) {
		t.Errorf("List(slug)[0] = %+v; want %+v", got, self)
	}

	if err := Register(dir, "removed", self); err != nil {
		t.Fatalf("Register(removed): %v", err)
	}
	writeEndNotice(dir, "removed", self, EndNotice{CallerPID: 1})
	if err := Remove(dir, "removed", self); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	if files := dirEntries(t, filepath.Join(dir, "removed")); len(files) != 0 {
		t.Errorf("owner directory after Remove = %v; want the record file, its lock file and its end notice gone", files)
	}
	if listed, err := List(dir, "removed"); err != nil || len(listed) != 0 {
		t.Errorf("List(removed) after Remove = %+v, %v; want nothing", listed, err)
	}
	if err := Remove(dir, "removed", self); err != nil {
		t.Errorf("Remove of a removed record = %v; want nil", err)
	}

	if _, found := ReadOwnEndNotice(dir, "slug"); found {
		t.Errorf("ReadOwnEndNotice(slug) before any end = found; want none")
	}
	sent := EndNotice{CallerPID: 77, CallerArgv: []string{"lym", "tender", "reap"}, At: time.Unix(1_000_000, 0).UTC()}
	writeEndNotice(dir, "slug", self, sent)
	if got, found := ReadOwnEndNotice(dir, "slug"); !found || got.CallerPID != sent.CallerPID || !slices.Equal(got.CallerArgv, sent.CallerArgv) || !got.At.Equal(sent.At) {
		t.Errorf("ReadOwnEndNotice(slug) = %+v, %v; want %+v", got, found, sent)
	}
	if files := dirEntries(t, filepath.Join(dir, "slug")); len(files) != 4 {
		t.Errorf("owner directory with an end notice = %v; want the record and the notice, each with its lock file", files)
	}
	if listed, err := List(dir, "slug"); err != nil || len(listed) != 1 {
		t.Errorf("List(slug) beside an end notice = %+v, %v; want the one record, the notice not read as one", listed, err)
	}
	if err := removeEndNotice(dir, "slug", self); err != nil {
		t.Fatalf("removeEndNotice: %v", err)
	}

	child := ChildRecord(os.Getpid(), RolePush, []string{"git", "push"})
	if child.PGID != os.Getpid() || child.StartTime != self.StartTime || child.Role != RolePush {
		t.Errorf("ChildRecord = %+v; want its own group, the pid's start time and the role", child)
	}

	stale := []Record{
		{PID: deadPID, StartTime: "1", Role: RoleLoop},
		{PID: os.Getpid(), StartTime: "reused", Role: RoleLoop},
	}
	for _, record := range stale {
		if err := Register(dir, "slug", record); err != nil {
			t.Fatalf("Register(%+v): %v", record, err)
		}
		writeEndNotice(dir, "slug", record, EndNotice{CallerPID: 1})
	}
	if listed, err = List(dir, "slug"); err != nil || !slices.Equal(listPIDs(t, listed), []int{os.Getpid()}) {
		t.Errorf("List(slug) with a dead pid and a reused pid = %v, %v; want only the live record", listed, err)
	}
	for _, record := range stale {
		path := recordPath(dir, "slug", record)
		notice := endNoticePath(dir, "slug", record)
		for _, name := range []string{path, path + ".lock", notice, notice + ".lock"} {
			if _, err := os.Stat(name); !os.IsNotExist(err) {
				t.Errorf("Stat(%s) after the read = %v; want the stale record's file removed", name, err)
			}
		}
	}

	if err := os.MkdirAll(filepath.Join(dir, "other"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "other", "7-1.json"), []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	withUnknownKey := map[string]any{"pid": os.Getpid(), "start_time": self.StartTime, "role": RoleSync, "future_key": 1}
	body, err := json.Marshal(withUnknownKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "other", "8-1.json"), body, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Register(dir, "empty", Record{PID: deadPID, StartTime: "1"}); err != nil {
		t.Fatal(err)
	}
	owners, err := Owners(dir)
	if err != nil {
		t.Fatalf("Owners: %v", err)
	}
	if len(owners) != 2 || len(owners["slug"]) != 1 || len(owners["other"]) != 1 || owners["other"][0].Role != RoleSync {
		t.Errorf("Owners = %+v; want slug and other with one record each, the undecodable file skipped, the unknown key read, and no empty owner", owners)
	}

	// Where no start time can be read, a record with an empty one lives while its pid does.
	if err := Register(dir, "windows", Record{PID: 42, Role: RoleBatten}); err != nil {
		t.Fatal(err)
	}

	alive := true
	unreadable := lister{
		startTime: func(int) (string, bool) { return "", false },
		isAlive:   func(int) bool { return alive },
		isRunning: func(int) bool { return alive },
	}
	if listed, err := unreadable.list(dir, "windows"); err != nil || len(listed) != 1 {
		t.Errorf("list with the pid alive = %+v, %v; want the record kept", listed, err)
	}
	alive = false
	if listed, err := unreadable.list(dir, "windows"); err != nil || len(listed) != 0 {
		t.Errorf("list with the pid dead = %+v, %v; want the record pruned", listed, err)
	}

	// A zombie's stat still carries the registered start time:
	// the record is left out of the listing yet kept on disk, until the zombie is gone.
	if err := Register(dir, "zombie", self); err != nil {
		t.Fatal(err)
	}
	running, alive := true, true
	zombieAware := lister{
		startTime: func(int) (string, bool) { return self.StartTime, true },
		isAlive:   func(int) bool { return alive },
		isRunning: func(int) bool { return running },
	}
	if listed, err := zombieAware.list(dir, "zombie"); err != nil || len(listed) != 1 {
		t.Errorf("list with the pid running = %+v, %v; want the record listed", listed, err)
	}
	running = false
	if listed, err := zombieAware.list(dir, "zombie"); err != nil || len(listed) != 0 {
		t.Errorf("list with the pid a zombie = %+v, %v; want the record left out", listed, err)
	}
	if _, err := os.Stat(recordPath(dir, "zombie", self)); err != nil {
		t.Errorf("Stat(zombie record) = %v; want the file kept for an end to reach the group", err)
	}
	alive = false
	if listed, err := zombieAware.list(dir, "zombie"); err != nil || len(listed) != 0 {
		t.Errorf("list with the pid reaped = %+v, %v; want nothing", listed, err)
	}
	if _, err := os.Stat(recordPath(dir, "zombie", self)); !os.IsNotExist(err) {
		t.Errorf("Stat(zombie record) after the reap = %v; want the file removed", err)
	}
}

func TestRegisterOrch_IsFoundByItsOwnerRoleAndPID(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()

	if err := RegisterOrch(dir, "beam", os.Getpid()); err != nil {
		t.Fatalf("RegisterOrch: %v", err)
	}
	self := SelfRecord(RoleOrch)
	listed, err := List(dir, "beam")
	if err != nil || len(listed) != 1 {
		t.Fatalf("List(beam) = %+v, %v; want the one orch record", listed, err)
	}
	if got := listed[0]; got.PID != os.Getpid() || got.Role != RoleOrch || got.StartTime != self.StartTime || got.PGID != self.PGID || got.Argv != nil {
		t.Errorf("List(beam)[0] = %+v; want the pid, RoleOrch, its start time, its own group only when it leads it and no command line", got)
	}

	tests := []struct {
		name  string
		owner string
		role  string
		pid   int
		want  bool
	}{
		{name: "TheRegisteredPIDUnderTheOrchRole", owner: "beam", role: RoleOrch, pid: os.Getpid(), want: true},
		{name: "AnotherRole", owner: "beam", role: RoleDobby, pid: os.Getpid()},
		{name: "AnotherPID", owner: "beam", role: RoleOrch, pid: deadPID},
		{name: "AnotherOwner", owner: "other", role: RoleOrch, pid: os.Getpid()},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := IsRegistered(dir, tt.owner, tt.role, tt.pid)
			if err != nil || got != tt.want {
				t.Errorf("IsRegistered(%s, %s, %d) = %v, %v; want %v", tt.owner, tt.role, tt.pid, got, err, tt.want)
			}
		})
	}
}
