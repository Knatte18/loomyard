// end_test.go tests the end sequence over a scripted process table and a fake clock, so no row spawns a process or waits.

package runproc

import (
	"errors"
	"fmt"
	"slices"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// world is a scripted process table with a fake clock and a recorder of the signals sent to it.
// A signalled process leaves the table unless a row makes it ignore SIGTERM or both signals, or turn zombie on SIGTERM.
type world struct {
	start         time.Time
	clock         time.Time
	table         map[int]proc.StatEntry
	signals       []string
	ignoreTerm    map[int]bool
	immortal      map[int]bool
	zombieOnTerm  map[int]bool
	failSignal    map[int]bool
	afterTerm     func(w *world)
	onFirstSignal func(w *world)
	slept         bool
	statsErr      error
}

// entry returns a process table entry with the given pid, parent pid, process group and start time.
func entry(pid, ppid, pgid int, startTime string) proc.StatEntry {
	return proc.StatEntry{PID: pid, PPID: ppid, PGID: pgid, StartTime: startTime}
}

// pidSet returns the set of the given pids.
func pidSet(pids []int) map[int]bool {
	set := map[int]bool{}
	for _, pid := range pids {
		set[pid] = true
	}
	return set
}

// react changes the table as the process pid answers SIGKILL when kill is set, and SIGTERM otherwise.
func (w *world) react(pid int, kill bool) {
	current, found := w.table[pid]
	if !found || w.immortal[pid] || (!kill && w.ignoreTerm[pid]) {
		return
	}
	if !kill && w.zombieOnTerm[pid] {
		current.Zombie = true
		w.table[pid] = current
		return
	}
	delete(w.table, pid)
}

// record adds to signals a SIGKILL when kill is set, and a SIGTERM otherwise, sent to id,
// where kind is "pid" or "group".
// When it is the first entry of signals, record then runs onFirstSignal, if set.
func (w *world) record(kind string, kill bool, id int) {
	signalName := "term"
	if kill {
		signalName = "kill"
	}
	if len(w.signals) == 0 && w.onFirstSignal != nil {
		defer w.onFirstSignal(w)
	}
	w.signals = append(w.signals, fmt.Sprintf("%s %s %d", signalName, kind, id))
}

// ender returns an ender for the operating system goos that lists, signals and waits on the world,
// with the pids in ancestors as the caller's ancestors.
// Its waits advance the fake clock, and the first one after a signal runs afterTerm, if set.
func (w *world) ender(goos string, ancestors []int) ender {
	return ender{
		stats: func() ([]proc.StatEntry, error) {
			if w.statsErr != nil {
				return nil, w.statsErr
			}
			var entries []proc.StatEntry
			for _, current := range w.table {
				entries = append(entries, current)
			}
			slices.SortFunc(entries, func(a, b proc.StatEntry) int { return a.PID - b.PID })
			return entries, nil
		},
		startTime: func(pid int) (string, bool) {
			current, found := w.table[pid]
			return current.StartTime, found
		},
		isAlive: func(pid int) bool {
			_, found := w.table[pid]
			return found
		},
		isAncestor: func(pid int) bool { return slices.Contains(ancestors, pid) },
		signalProcess: func(pid int, kill bool) error {
			if _, found := w.table[pid]; !found {
				return syscall.ESRCH
			}
			if w.failSignal[pid] {
				return syscall.EPERM
			}
			w.record("pid", kill, pid)
			w.react(pid, kill)
			return nil
		},
		signalGroup: func(pgid int, kill bool) error {
			var members []int
			for pid, current := range w.table {
				if current.PGID == pgid {
					members = append(members, pid)
				}
			}
			if len(members) == 0 {
				return syscall.ESRCH
			}
			w.record("group", kill, pgid)
			for _, pid := range members {
				w.react(pid, kill)
			}
			return nil
		},
		quitProcess: func(pid int) error {
			if _, found := w.table[pid]; !found {
				return syscall.ESRCH
			}
			w.signals = append(w.signals, fmt.Sprintf("quit pid %d", pid))
			w.react(pid, false)
			return nil
		},
		sleep: func(d time.Duration) {
			w.clock = w.clock.Add(d)
			if !w.slept && len(w.signals) > 0 {
				w.slept = true
				if w.afterTerm != nil {
					w.afterTerm(w)
				}
			}
		},
		now:  func() time.Time { return w.clock },
		goos: goos,
	}
}

func TestEnd(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	setStart := func(pid int, startTime string) func(w *world) {
		return func(w *world) {
			current := w.table[pid]
			current.StartTime = startTime
			w.table[pid] = current
		}
	}
	setGroup := func(pid, pgid int) func(w *world) {
		return func(w *world) {
			current := w.table[pid]
			current.PGID = pgid
			w.table[pid] = current
		}
	}

	tests := []struct {
		name          string
		table         []proc.StatEntry
		records       []Record
		process       *Record
		ancestors     []int
		spare         []string
		role          string
		pid           int
		caller        int
		ignoreTerm    []int
		immortal      []int
		zombieOnTerm  []int
		failSignal    []int
		afterTerm     func(w *world)
		onFirstSignal func(w *world, dir string)
		goos          string
		statsErr      error
		wantSignals   []string
		wantEnded     []Ended
		wantSurvivors []Ended
		wantSpent     time.Duration
		// otherRecords are registered under a second owner.
		otherRecords []Record
		// wantNotices lists the pids of the table that hold an end notice naming the caller under the ended owner.
		// It is read at the first signal, or after the end when none is sent;
		// nil leaves the notices unchecked.
		wantNotices []int
		// wantOtherNotices lists the pids of otherRecords that hold one under the second owner;
		// nil leaves them unchecked.
		wantOtherNotices []int
		// resumes runs the end as a suspend does,
		// and every notice read must carry Resumes then and only then.
		resumes bool
	}{
		{
			name:        "a recorded leader ends with one group signal",
			table:       []proc.StatEntry{entry(10, 1, 10, "100"), entry(11, 10, 10, "110")},
			records:     []Record{{PID: 10, PGID: 10, StartTime: "100", Role: RoleLoop}},
			wantSignals: []string{"term group 10"},
			wantEnded:   []Ended{{10, RoleLoop}, {11, "descendant of loop"}},
			wantNotices: []int{10, 11},
		},
		{
			name:             "a loop registered under a second owner below an ended record gets a notice under both owners",
			table:            []proc.StatEntry{entry(190, 1, 5, "1900"), entry(191, 190, 191, "1910")},
			records:          []Record{{PID: 190, StartTime: "1900", Role: RoleDobby}},
			otherRecords:     []Record{{PID: 191, PGID: 191, StartTime: "1910", Role: RoleLoop}},
			role:             RoleDobby,
			wantSignals:      []string{"term pid 190", "term group 191"},
			wantEnded:        []Ended{{190, RoleDobby}, {191, "descendant of dobby"}},
			wantNotices:      []int{190, 191},
			wantOtherNotices: []int{191},
		},
		{
			name:             "a suspend of a dobby marks the notice of the loop below it, under both owners, for its run's next driver",
			table:            []proc.StatEntry{entry(192, 1, 5, "1920"), entry(193, 192, 193, "1930")},
			records:          []Record{{PID: 192, StartTime: "1920", Role: RoleDobby}},
			otherRecords:     []Record{{PID: 193, PGID: 193, StartTime: "1930", Role: RoleLoop}},
			role:             RoleDobby,
			resumes:          true,
			wantSignals:      []string{"term pid 192", "term group 193"},
			wantEnded:        []Ended{{192, RoleDobby}, {193, "descendant of dobby"}},
			wantNotices:      []int{192, 193},
			wantOtherNotices: []int{193},
		},
		{
			name:        "a group member that ignores SIGTERM after its leader exits gets the group SIGKILL",
			table:       []proc.StatEntry{entry(12, 1, 12, "120"), entry(13, 12, 12, "130")},
			records:     []Record{{PID: 12, PGID: 12, StartTime: "120", Role: RoleLoop}},
			ignoreTerm:  []int{13},
			wantSignals: []string{"term group 12", "kill group 12"},
			wantEnded:   []Ended{{12, RoleLoop}, {13, "descendant of loop"}},
			wantSpent:   endGrace,
		},
		{
			name:          "a group whose leader is gone still reports a member that survives SIGKILL",
			table:         []proc.StatEntry{{PID: 12, PPID: 1, PGID: 12, StartTime: "120", Zombie: true}, entry(14, 1, 12, "140")},
			records:       []Record{{PID: 12, PGID: 12, StartTime: "120", Role: RoleLoop}},
			immortal:      []int{14},
			wantSignals:   []string{"term group 12", "kill group 12"},
			wantSurvivors: []Ended{{14, "descendant of loop"}},
			wantSpent:     endGrace + killBound,
		},
		{
			name:          "a process whose signal call fails is reported when it stays alive",
			table:         []proc.StatEntry{entry(15, 1, 5, "150")},
			records:       []Record{{PID: 15, StartTime: "150", Role: RoleLoop}},
			failSignal:    []int{15},
			wantSurvivors: []Ended{{15, RoleLoop}},
			wantSpent:     endGrace + killBound,
		},
		{
			name:        "a non-leader ends with its descendants signalled by pid",
			table:       []proc.StatEntry{entry(20, 1, 5, "200"), entry(21, 20, 5, "210"), entry(22, 21, 5, "220")},
			records:     []Record{{PID: 20, StartTime: "200", Role: RoleLoop}},
			wantSignals: []string{"term pid 20", "term pid 21", "term pid 22"},
			wantEnded:   []Ended{{20, RoleLoop}, {21, "descendant of loop"}, {22, "descendant of loop"}},
		},
		{
			name:        "a descendant leading its own group gets a group signal",
			table:       []proc.StatEntry{entry(30, 1, 5, "300"), entry(31, 30, 31, "310"), entry(32, 31, 31, "320")},
			records:     []Record{{PID: 30, StartTime: "300", Role: RolePush}},
			wantSignals: []string{"term pid 30", "term group 31"},
			wantEnded:   []Ended{{30, RolePush}, {31, "descendant of push"}, {32, "descendant of push"}},
		},
		{
			name:        "the caller and an ancestor of it are not signalled",
			table:       []proc.StatEntry{entry(40, 1, 5, "400"), entry(41, 40, 5, "410"), entry(42, 1, 5, "420")},
			records:     []Record{{PID: 40, StartTime: "400", Role: RoleBatten}, {PID: 41, StartTime: "410", Role: RoleDriver}, {PID: 42, StartTime: "420", Role: RoleLoop}},
			ancestors:   []int{40},
			caller:      41,
			wantSignals: []string{"term pid 42"},
			wantEnded:   []Ended{{42, RoleLoop}},
			wantNotices: []int{42},
		},
		{
			name:        "a spared role is left alone with the processes below it",
			table:       []proc.StatEntry{entry(66, 1, 5, "660"), entry(67, 1, 5, "670"), entry(68, 67, 5, "680")},
			records:     []Record{{PID: 66, StartTime: "660", Role: RoleBatten}, {PID: 67, StartTime: "670", Role: RoleDobby}},
			spare:       []string{RoleDobby},
			wantSignals: []string{"term pid 66"},
			wantEnded:   []Ended{{66, RoleBatten}},
			wantNotices: []int{66},
		},
		{
			name:        "an in-process record is left alone with its host and the host's other children",
			table:       []proc.StatEntry{entry(76, 1, 5, "760"), entry(77, 76, 5, "770"), entry(78, 76, 78, "780")},
			records:     []Record{{PID: 76, StartTime: "760", Role: RoleBatten, InProcess: true}, {PID: 78, PGID: 78, StartTime: "780", Role: RoleLoop}},
			wantSignals: []string{"term group 78"},
			wantEnded:   []Ended{{78, RoleLoop}},
			wantNotices: []int{78},
		},
		{
			name:        "an owner ended with no spared role reaches its dobby and the processes below it",
			table:       []proc.StatEntry{entry(66, 1, 5, "660"), entry(67, 1, 5, "670"), entry(68, 67, 5, "680")},
			records:     []Record{{PID: 66, StartTime: "660", Role: RoleBatten}, {PID: 67, StartTime: "670", Role: RoleDobby}},
			wantSignals: []string{"term pid 66", "term pid 67", "term pid 68"},
			wantEnded:   []Ended{{66, RoleBatten}, {67, RoleDobby}, {68, "descendant of dobby"}},
		},
		{
			name:        "ending one role leaves the other roles and the processes below them alone",
			table:       []proc.StatEntry{entry(70, 1, 70, "700"), entry(71, 70, 70, "710"), entry(72, 1, 5, "720"), entry(73, 72, 5, "730"), entry(74, 1, 74, "740"), entry(75, 74, 74, "750")},
			records:     []Record{{PID: 70, PGID: 70, StartTime: "700", Role: RoleDriver}, {PID: 72, StartTime: "720", Role: RoleDobby}, {PID: 74, PGID: 74, StartTime: "740", Role: RoleDriver}},
			role:        RoleDobby,
			wantSignals: []string{"term pid 72", "term pid 73"},
			wantEnded:   []Ended{{72, RoleDobby}, {73, "descendant of dobby"}},
		},
		{
			name:        "ending one record leaves another record of the same role and the processes below it alone",
			table:       []proc.StatEntry{entry(180, 1, 180, "1800"), entry(181, 180, 180, "1810"), entry(182, 1, 182, "1820"), entry(183, 182, 182, "1830")},
			records:     []Record{{PID: 180, PGID: 180, StartTime: "1800", Role: RoleCapture}, {PID: 182, PGID: 182, StartTime: "1820", Role: RoleCapture}},
			pid:         180,
			wantSignals: []string{"term group 180"},
			wantEnded:   []Ended{{180, RoleCapture}, {181, "descendant of " + RoleCapture}},
		},
		{
			name:    "a recorded pid whose start time differs is left alone",
			table:   []proc.StatEntry{entry(50, 1, 5, "999")},
			records: []Record{{PID: 50, StartTime: "500", Role: RoleLoop}},
		},
		{
			name:    "a record that appears during the first pass is ended by the second",
			table:   []proc.StatEntry{entry(60, 1, 5, "600")},
			records: []Record{{PID: 60, StartTime: "600", Role: RoleLoop}},
			onFirstSignal: func(w *world, dir string) {
				w.table[61] = entry(61, 1, 5, "610")
				if err := Register(dir, "slug", Record{PID: 61, StartTime: "610", Role: RoleSync}); err != nil {
					panic(err)
				}
			},
			wantSignals: []string{"term pid 60", "term pid 61"},
			wantEnded:   []Ended{{60, RoleLoop}, {61, RoleSync}},
		},
		{
			name:        "a process that ignores SIGTERM is killed after the grace",
			table:       []proc.StatEntry{entry(70, 1, 5, "700")},
			records:     []Record{{PID: 70, StartTime: "700", Role: RoleLoop}},
			ignoreTerm:  []int{70},
			wantSignals: []string{"term pid 70", "kill pid 70"},
			wantEnded:   []Ended{{70, RoleLoop}},
			wantSpent:   endGrace,
		},
		{
			name:          "a process that survives SIGKILL is named in a survivors error",
			table:         []proc.StatEntry{entry(80, 1, 5, "800")},
			records:       []Record{{PID: 80, StartTime: "800", Role: RoleDriver}},
			immortal:      []int{80},
			wantSignals:   []string{"term pid 80", "kill pid 80"},
			wantSurvivors: []Ended{{80, RoleDriver}},
			wantSpent:     endGrace + killBound,
		},
		{
			name:         "a process that reads zombie after SIGTERM counts as ended",
			table:        []proc.StatEntry{entry(90, 1, 5, "900")},
			records:      []Record{{PID: 90, StartTime: "900", Role: RoleLoop}},
			zombieOnTerm: []int{90},
			wantSignals:  []string{"term pid 90"},
			wantEnded:    []Ended{{90, RoleLoop}},
		},
		{
			name:        "a descendant whose pid is reused between SIGTERM and SIGKILL gets no SIGKILL",
			table:       []proc.StatEntry{entry(100, 1, 5, "1000"), entry(101, 100, 5, "1010")},
			records:     []Record{{PID: 100, StartTime: "1000", Role: RoleLoop}},
			ignoreTerm:  []int{101},
			afterTerm:   setStart(101, "9999"),
			wantSignals: []string{"term pid 100", "term pid 101"},
			wantEnded:   []Ended{{100, RoleLoop}, {101, "descendant of loop"}},
		},
		{
			name:        "a recorded non-leader whose pid is reused between SIGTERM and SIGKILL gets no SIGKILL",
			table:       []proc.StatEntry{entry(110, 1, 5, "1100")},
			records:     []Record{{PID: 110, StartTime: "1100", Role: RoleLoop}},
			ignoreTerm:  []int{110},
			afterTerm:   setStart(110, "9999"),
			wantSignals: []string{"term pid 110"},
			wantEnded:   []Ended{{110, RoleLoop}},
		},
		{
			name:    "a recorded leader whose group no live process reports gets no group signal",
			table:   []proc.StatEntry{entry(120, 1, 7, "1200")},
			records: []Record{{PID: 120, PGID: 120, StartTime: "1200", Role: RoleLoop}},
		},
		{
			name:    "a recorded leader whose group only an older process reports gets no group signal",
			table:   []proc.StatEntry{entry(130, 1, 7, "1300"), entry(131, 1, 130, "50")},
			records: []Record{{PID: 130, PGID: 130, StartTime: "1300", Role: RoleLoop}},
		},
		{
			name:          "a leader whose group empties between SIGTERM and SIGKILL gets no group SIGKILL",
			table:         []proc.StatEntry{entry(140, 1, 140, "1400")},
			records:       []Record{{PID: 140, PGID: 140, StartTime: "1400", Role: RoleLoop}},
			ignoreTerm:    []int{140},
			afterTerm:     setGroup(140, 7),
			wantSignals:   []string{"term group 140"},
			wantSurvivors: []Ended{{140, RoleLoop}},
			wantSpent:     endGrace + killBound,
		},
		{
			name:          "a descendant leader whose group empties between SIGTERM and SIGKILL gets no group SIGKILL",
			table:         []proc.StatEntry{entry(150, 1, 5, "1500"), entry(151, 150, 151, "1510")},
			records:       []Record{{PID: 150, StartTime: "1500", Role: RoleLoop}},
			ignoreTerm:    []int{151},
			afterTerm:     setGroup(151, 7),
			wantSignals:   []string{"term pid 150", "term group 151"},
			wantEnded:     []Ended{{150, RoleLoop}},
			wantSurvivors: []Ended{{151, "descendant of loop"}},
			wantSpent:     endGrace + killBound,
		},
		{
			name:        "Windows signals nothing",
			table:       []proc.StatEntry{entry(160, 1, 160, "1600")},
			records:     []Record{{PID: 160, PGID: 160, StartTime: "1600", Role: RoleLoop}},
			goos:        "windows",
			wantNotices: []int{},
		},
		{
			name:     "an unsupported process listing signals nothing",
			table:    []proc.StatEntry{entry(165, 1, 5, "1650")},
			records:  []Record{{PID: 165, StartTime: "1650", Role: RoleLoop}},
			statsErr: errors.ErrUnsupported,
		},
		{
			name:    "EndProcess leaves a pid whose start time differs alone",
			table:   []proc.StatEntry{entry(170, 1, 5, "999")},
			process: &Record{PID: 170, StartTime: "1700", Role: "orphan"},
		},
		{
			name:        "EndProcess ends a matching pid by SIGTERM",
			table:       []proc.StatEntry{entry(171, 1, 5, "1710")},
			process:     &Record{PID: 171, StartTime: "1710", Role: "orphan"},
			wantSignals: []string{"term pid 171"},
			wantEnded:   []Ended{{171, "orphan"}},
		},
		{
			name:        "EndProcess kills a pid that ignores SIGTERM after the grace",
			table:       []proc.StatEntry{entry(172, 1, 5, "1720")},
			process:     &Record{PID: 172, StartTime: "1720", Role: "orphan"},
			ignoreTerm:  []int{172},
			wantSignals: []string{"term pid 172", "kill pid 172"},
			wantEnded:   []Ended{{172, "orphan"}},
			wantSpent:   endGrace,
		},
		{
			name:        "EndProcess sends no SIGKILL to a pid reused between the signals",
			table:       []proc.StatEntry{entry(173, 1, 5, "1730")},
			process:     &Record{PID: 173, StartTime: "1730", Role: "orphan"},
			ignoreTerm:  []int{173},
			afterTerm:   setStart(173, "9999"),
			wantSignals: []string{"term pid 173"},
			wantEnded:   []Ended{{173, "orphan"}},
		},
		{
			name:          "EndProcess returns a survivors error for a pid that survives SIGKILL",
			table:         []proc.StatEntry{entry(174, 1, 5, "1740")},
			process:       &Record{PID: 174, StartTime: "1740", Role: "orphan"},
			immortal:      []int{174},
			wantSignals:   []string{"term pid 174", "kill pid 174"},
			wantSurvivors: []Ended{{174, "orphan"}},
			wantSpent:     endGrace + killBound,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			begin := time.Unix(1_000_000, 0)
			w := &world{
				start:        begin,
				clock:        begin,
				table:        map[int]proc.StatEntry{},
				ignoreTerm:   pidSet(tt.ignoreTerm),
				immortal:     pidSet(tt.immortal),
				zombieOnTerm: pidSet(tt.zombieOnTerm),
				failSignal:   pidSet(tt.failSignal),
				afterTerm:    tt.afterTerm,
				statsErr:     tt.statsErr,
			}
			for _, current := range tt.table {
				w.table[current.PID] = current
			}
			// The notices are read while the signalled processes still live: a listing prunes a gone process's notice.
			var noticed, otherNoticed []int
			tableProcesses := []Record{}
			for _, current := range tt.table {
				tableProcesses = append(tableProcesses, Record{PID: current.PID, StartTime: current.StartTime})
			}
			noticedUnder := func(owner string, processes []Record) []int {
				pids := []int{}
				for _, process := range processes {
					notice, found := readEndNotice(dir, owner, process)
					if !found {
						continue
					}
					pids = append(pids, process.PID)
					if notice.CallerPID != tt.caller || !notice.At.Equal(begin) || notice.Resumes != tt.resumes {
						t.Errorf("end notice of %d under %s = %+v; want caller %d at %v, resumes %v", process.PID, owner, notice, tt.caller, begin, tt.resumes)
					}
				}
				return pids
			}
			readNotices := func() {
				noticed = noticedUnder("slug", tableProcesses)
				otherNoticed = noticedUnder("beam", tt.otherRecords)
			}
			w.onFirstSignal = func(w *world) {
				readNotices()
				if tt.onFirstSignal != nil {
					tt.onFirstSignal(w, dir)
				}
			}
			for _, record := range tt.records {
				if err := Register(dir, "slug", record); err != nil {
					t.Fatalf("Register(%+v): %v", record, err)
				}
			}
			for _, record := range tt.otherRecords {
				if err := Register(dir, "beam", record); err != nil {
					t.Fatalf("Register(%+v): %v", record, err)
				}
			}

			e := w.ender(tt.goos, tt.ancestors)
			e.resumes = tt.resumes
			var ended []Ended
			var err error
			switch {
			case tt.process != nil:
				ended, err = e.endProcess(tt.process.PID, tt.process.StartTime, tt.process.Role)
			default:
				ends := endsEveryRoleBut(tt.spare)
				if tt.role != "" {
					ends = endsOnlyRole(tt.role)
				}
				if tt.pid != 0 {
					ends = endsOnlyPID(tt.pid)
				}
				ended, err = e.end(dir, "slug", tt.caller, ends)
			}

			var survivors *SurvivorsError
			switch {
			case len(tt.wantSurvivors) > 0:
				if !errors.As(err, &survivors) || !slices.Equal(survivors.Survivors, tt.wantSurvivors) {
					t.Errorf("end error = %v; want a SurvivorsError of %v", err, tt.wantSurvivors)
				}
			case err != nil:
				t.Errorf("end error = %v; want none", err)
			}
			if !slices.Equal(ended, tt.wantEnded) {
				t.Errorf("ended = %v; want %v", ended, tt.wantEnded)
			}
			if !slices.Equal(w.signals, tt.wantSignals) {
				t.Errorf("signals = %v; want %v", w.signals, tt.wantSignals)
			}
			if spent := w.clock.Sub(w.start); spent < tt.wantSpent {
				t.Errorf("clock advanced %v; want at least %v", spent, tt.wantSpent)
			}
			if len(w.signals) == 0 {
				readNotices()
			}
			if tt.wantNotices != nil && !slices.Equal(noticed, tt.wantNotices) {
				t.Errorf("processes with an end notice = %v; want %v", noticed, tt.wantNotices)
			}
			if tt.wantOtherNotices != nil && !slices.Equal(otherNoticed, tt.wantOtherNotices) {
				t.Errorf("processes with an end notice under the second owner = %v; want %v", otherNoticed, tt.wantOtherNotices)
			}
			// No listing prunes the notice of a process the ended owner holds no record of, so the end removes it.
			for _, process := range tableProcesses {
				_, live := w.table[process.PID]
				if live || slices.ContainsFunc(tt.records, func(record Record) bool { return record.PID == process.PID }) {
					continue
				}
				if _, found := readEndNotice(dir, "slug", process); found {
					t.Errorf("end notice of the unrecorded %d is left after it ended", process.PID)
				}
			}
		})
	}
}

func TestQuitRecord_SignalsOnlyTheRecordedProcessAndEndsWhatItsExitLeaves(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name        string
		table       []proc.StatEntry
		record      Record
		pid         int
		caller      int
		ancestors   []int
		immortal    []int
		wantSignals []string
		wantEnded   []Ended
		wantSpent   time.Duration
	}{
		{
			name:        "ALeaderThatExitsHasTheGroupItLeftEnded",
			table:       []proc.StatEntry{entry(10, 1, 10, "100"), entry(11, 10, 10, "110")},
			record:      Record{PID: 10, PGID: 10, StartTime: "100", Role: RoleLoop},
			pid:         10,
			wantSignals: []string{"quit pid 10", "exit hook", "term group 10"},
			wantEnded:   []Ended{{10, RoleLoop}, {11, "descendant of loop"}},
		},
		{
			name:   "TheCallerIsNotSignalled",
			table:  []proc.StatEntry{entry(20, 1, 5, "200")},
			record: Record{PID: 20, StartTime: "200", Role: RoleLoop},
			pid:    20,
			caller: 20,
		},
		{
			name:      "AnAncestorOfTheCallerIsNotSignalled",
			table:     []proc.StatEntry{entry(21, 1, 5, "210")},
			record:    Record{PID: 21, StartTime: "210", Role: RoleLoop},
			pid:       21,
			ancestors: []int{21},
		},
		{
			name:   "APidUnderAnotherStartTimeIsNotSignalled",
			table:  []proc.StatEntry{entry(22, 1, 5, "999")},
			record: Record{PID: 22, StartTime: "220", Role: RoleLoop},
			pid:    22,
		},
		{
			name:   "AnUnlistedPidIsNotSignalled",
			table:  []proc.StatEntry{entry(23, 1, 5, "230"), entry(24, 1, 5, "240")},
			record: Record{PID: 23, StartTime: "230", Role: RoleLoop},
			pid:    24,
		},
		{
			name:        "AProcessThatOutlivesTheGraceIsNotReportedEnded",
			table:       []proc.StatEntry{entry(30, 1, 30, "300"), entry(31, 30, 30, "310")},
			record:      Record{PID: 30, PGID: 30, StartTime: "300", Role: RoleLoop},
			pid:         30,
			immortal:    []int{30},
			wantSignals: []string{"quit pid 30"},
			wantSpent:   endGrace,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			begin := time.Unix(1_000_000, 0)
			w := &world{start: begin, clock: begin, table: map[int]proc.StatEntry{}, immortal: pidSet(tt.immortal)}
			for _, current := range tt.table {
				w.table[current.PID] = current
			}
			if err := Register(dir, "slug", tt.record); err != nil {
				t.Fatalf("Register(%+v): %v", tt.record, err)
			}

			// The hook is logged among the signals, which pins that it runs before what the process left is ended.
			onExit := func() { w.signals = append(w.signals, "exit hook") }
			ended, err := w.ender("linux", tt.ancestors).quitRecord(dir, "slug", tt.pid, tt.caller, onExit)

			if err != nil {
				t.Errorf("quitRecord error = %v; want none", err)
			}
			if !slices.Equal(ended, tt.wantEnded) {
				t.Errorf("ended = %v; want %v", ended, tt.wantEnded)
			}
			if !slices.Equal(w.signals, tt.wantSignals) {
				t.Errorf("signals = %v; want %v", w.signals, tt.wantSignals)
			}
			if spent := w.clock.Sub(w.start); spent < tt.wantSpent {
				t.Errorf("clock advanced %v; want at least %v", spent, tt.wantSpent)
			}
		})
	}
}

func TestEndSubject_EndsTheRunsThenTheSubjectAndItsDobbyLast(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	registered := map[string][]Record{
		"run-a": {{PID: 10, StartTime: "100", Role: RoleDriver}},
		"run-b": {
			{PID: 20, StartTime: "200", Role: RoleLoop},
			{PID: 21, StartTime: "210", Role: RoleTeardown},
		},
		"beam": {
			{PID: 30, StartTime: "300", Role: RoleDobby},
			{PID: 40, StartTime: "400", Role: RoleOrch},
			{PID: 50, StartTime: "500", Role: RoleAdopt},
			{PID: 60, StartTime: "600", Role: RoleSync},
			{PID: 61, StartTime: "610", Role: RoleTeardown},
			{PID: 62, StartTime: "620", Role: RoleFarmListener},
		},
		"other": {{PID: 70, StartTime: "700", Role: RoleLoop}},
		HubOwner: {
			{PID: 80, StartTime: "800", Role: RolePush},
			{PID: 82, StartTime: "820", Role: RoleSlackRelay},
			{PID: 83, StartTime: "830", Role: RoleTeardown},
			{PID: 84, StartTime: "840", Role: RoleOrch},
			{PID: 85, StartTime: "850", Role: RoleDobby},
			{PID: 86, StartTime: "860", Role: RoleBoardServer},
			{PID: 87, StartTime: "870", Role: RoleActionRunner},
		},
	}
	beamRuns := []string{"run-a", "run-b"}
	tests := []struct {
		name          string
		subject       string
		runs          []string
		endDobby      bool
		immortal      []int
		wantSignals   []string
		wantEnded     []Ended
		wantSurvivors []Ended
	}{
		{
			name:        "EveryProcessEnds",
			subject:     "beam",
			runs:        beamRuns,
			endDobby:    true,
			wantSignals: []string{"term pid 10", "term pid 20", "term pid 40", "term pid 30"},
			wantEnded:   []Ended{{10, RoleDriver}, {20, RoleLoop}, {40, RoleOrch}, {30, RoleDobby}},
		},
		{
			name:          "ARunProcessThatSurvivesStillLetsTheRestEnd",
			subject:       "beam",
			runs:          beamRuns,
			endDobby:      true,
			immortal:      []int{10},
			wantSignals:   []string{"term pid 10", "kill pid 10", "term pid 20", "term pid 40", "term pid 30"},
			wantEnded:     []Ended{{20, RoleLoop}, {40, RoleOrch}, {30, RoleDobby}},
			wantSurvivors: []Ended{{10, RoleDriver}},
		},
		{
			name:        "AnUnsetEndDobbyLeavesTheSubjectsDobbyRunning",
			subject:     "beam",
			runs:        beamRuns,
			wantSignals: []string{"term pid 10", "term pid 20", "term pid 40"},
			wantEnded:   []Ended{{10, RoleDriver}, {20, RoleLoop}, {40, RoleOrch}},
		},
		{
			name:        "TheHubOwnerSubjectEndsTheBoardServerAndLeavesThePushesSlackRelayTeardownAndActionRunnerAlone",
			subject:     HubOwner,
			endDobby:    true,
			wantSignals: []string{"term pid 84", "term pid 86", "term pid 85"},
			wantEnded:   []Ended{{84, RoleOrch}, {86, RoleBoardServer}, {85, RoleDobby}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			begin := time.Unix(1_000_000, 0)
			w := &world{start: begin, clock: begin, table: map[int]proc.StatEntry{}, immortal: pidSet(tt.immortal)}
			for owner, records := range registered {
				for _, record := range records {
					w.table[record.PID] = entry(record.PID, 1, 5, record.StartTime)
					if err := Register(dir, owner, record); err != nil {
						t.Fatalf("Register(%s, %+v): %v", owner, record, err)
					}
				}
			}

			ended, err := w.ender("linux", nil).endSubject(dir, tt.subject, tt.runs, 0, tt.endDobby)

			var survivors *SurvivorsError
			switch {
			case len(tt.wantSurvivors) > 0:
				if !errors.As(err, &survivors) || !slices.Equal(survivors.Survivors, tt.wantSurvivors) {
					t.Errorf("endSubject error = %v; want a SurvivorsError of %v", err, tt.wantSurvivors)
				}
			case err != nil:
				t.Errorf("endSubject error = %v; want none", err)
			}
			if !slices.Equal(ended, tt.wantEnded) {
				t.Errorf("ended = %v; want %v", ended, tt.wantEnded)
			}
			if !slices.Equal(w.signals, tt.wantSignals) {
				t.Errorf("signals = %v; want %v, with the hub-wide processes, every teardown child and the other owner left alone", w.signals, tt.wantSignals)
			}
		})
	}
}
