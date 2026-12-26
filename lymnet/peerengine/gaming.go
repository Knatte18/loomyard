// gaming.go holds the machine's gaming mode: what the operator set it to mean here, and whether it is on.
// It checks and stores the settings, and takes the report of the host script that sees the running programs.

package peerengine

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	// gamingReportAge is how long a report that gaming mode is on counts.
	// The host script repeats it each minute, so gaming mode ends by itself once that script is gone.
	gamingReportAge = 3 * time.Minute
	// highestCPU is the highest CPU number a gaming mode's setting may name.
	highestCPU = 1023
	// programSuffix ends the file name of a Windows program.
	programSuffix = ".exe"
)

// OnlineCPUsFile is the file in which Linux lists the CPUs it runs on, as in `0-31`.
const OnlineCPUsFile = "/sys/devices/system/cpu/online"

// drivePathPattern matches a full Windows path on a drive, with no backslash at its end.
var drivePathPattern = regexp.MustCompile(`^[A-Za-z]:(\\[^\\]+)*$`)

// GamingSettings is what gaming mode means on this machine.
// The zero GamingSettings lists no program, so gaming mode is never on.
type GamingSettings struct {
	// Programs are the file names and the folders, as full Windows paths, of the programs that turn gaming mode on.
	Programs []string `json:"programs,omitempty"`
	// CPUs are the CPUs the farm prefers while gaming mode is on, as in `0-7,16`; empty means no limit.
	CPUs string `json:"cpus,omitempty"`
	// Slots are the run slots the farm offers at most while gaming mode is on; 0 changes nothing.
	Slots int `json:"slots,omitempty"`
}

// GamingState is a report that gaming mode is on.
type GamingState struct {
	// Program is the file name of the running program.
	Program string `json:"program"`
	// Until is when the report stops counting.
	Until time.Time `json:"until"`
	// Overridden says a thread count was chosen since the program started.
	// The count then stands in place of gaming mode's CPUs until the program ends, and gaming mode's slot limit stays.
	Overridden bool `json:"overridden,omitempty"`
}

// GamingChange is a change of the settings; a nil field leaves its setting as it is.
type GamingChange struct {
	// Programs replaces the whole list, and empty entries in it are dropped.
	Programs *[]string
	CPUs     *string
	Slots    *int
	// Threads is how many threads the farm may use from now on, 0 for every one.
	Threads *int
	// Order is the order a count takes the CPUs in, as ShareSettings holds it.
	Order *string
}

// GamingWatch is what the host script looks for and does.
type GamingWatch struct {
	// Programs are the listed programs and folders, empty when there is nothing to look for.
	Programs []string `json:"programs"`
	// CPUs are the numbers of the CPUs the farm is to have now, empty for every CPU.
	CPUs []int `json:"cpus"`
}

// GamingChoice is what the operator chose for the farm's CPUs and slots.
type GamingChoice struct {
	Settings GamingSettings
	Share    ShareSettings
	// Overridden says a thread count was chosen while a listed program runs.
	Overridden bool
}

// GamingChoice returns what the operator chose, without what the host says by itself.
func (r Record) GamingChoice() GamingChoice {
	return GamingChoice{Settings: r.Gaming, Share: r.Share, Overridden: r.GamingOn != nil && r.GamingOn.Overridden}
}

// gamingHolds reports whether gaming mode is on at now and no thread count chosen since stands in place of its CPUs.
func (r Record) gamingHolds(now time.Time) bool {
	return r.GamingOn != nil && now.Before(r.GamingOn.Until) && !r.GamingOn.Overridden
}

// SetGaming changes the gaming mode's settings and the farm's share, and rewrites the policy in the same step.
// A list left empty also turns gaming mode off.
// A thread count is stored without the threads that would split a core, once the host has named its CPUs.
// One set while a listed program runs stands in place of gaming mode's CPUs until that program ends.
// Gaming mode's slot limit stays.
// A change of the list leaves an earlier count standing only where it already stands in place of those CPUs.
// It returns the record as this call wrote it.
func SetGaming(dirs Dirs, change GamingChange, now time.Time, farmUser bool) (Record, PolicyWrite, error) {
	host, err := readHostShare(dirs)
	if err != nil {
		return Record{}, PolicyNone, err
	}
	return updateRecordAndPolicy(dirs, farmUser, func(record *Record) error {
		if change.Order != nil {
			order := strings.TrimSpace(*change.Order)
			if _, err := parseCPUOrder(order); err != nil {
				return err
			}
			record.Share.Order = order
		}
		if change.Threads != nil {
			threads, err := wholeThreads(host.CPUs, *change.Threads, record.Share.Order)
			if err != nil {
				return err
			}
			record.Share.Threads = threads
			record.Share.ChosenAt = now.UTC()
			if record.gamingHolds(now) {
				overridden := *record.GamingOn
				overridden.Overridden = true
				record.GamingOn = &overridden
			}
		}
		if change.Programs != nil {
			programs, err := gamingPrograms(*change.Programs)
			if err != nil {
				return err
			}
			record.Gaming.Programs = programs
			// A count chosen before a program was listed was not chosen over it.
			if record.GamingOn == nil || !record.GamingOn.Overridden {
				record.Share.ChosenAt = time.Time{}
			}
		}
		if change.CPUs != nil {
			text := strings.TrimSpace(*change.CPUs)
			if _, err := ParseCPUs(text); err != nil {
				return err
			}
			record.Gaming.CPUs = text
		}
		if change.Slots != nil {
			if *change.Slots < 0 {
				return fmt.Errorf("the slot count %d is below 0; way forward: name a count of 1 or more, or 0 to leave the pool as it is", *change.Slots)
			}
			record.Gaming.Slots = *change.Slots
		}
		if len(record.Gaming.Programs) == 0 {
			record.GamingOn = nil
		}
		return nil
	})
}

// ReportGaming records the host's report of now: the listed program that runs, and the CPUs the host read.
// It rewrites the policy in the same step and returns what to look for and to do from now on.
// A thread count chosen since the reported program started stands in place of gaming mode's CPUs.
// Gaming mode's slot limit stays.
// When a report does not say how long its program has run, the report before decides.
// A count then stands only if it stood there, for the same program, and that report still counted.
func ReportGaming(dirs Dirs, report GamingReport, now time.Time, farmUser bool) (GamingWatch, error) {
	machine, err := takeHostShare(dirs, report.Share, now)
	if err != nil {
		return GamingWatch{}, err
	}
	var current Record
	_, _, err = updateRecordAndPolicy(dirs, farmUser, func(record *Record) error {
		before := record.GamingOn
		record.GamingOn = nil
		if report.Program != "" && len(record.Gaming.Programs) > 0 {
			record.GamingOn = &GamingState{
				Program: report.Program, Until: now.Add(gamingReportAge).UTC(),
				Overridden: chosenSinceStart(report, before, record.Share.ChosenAt, now),
			}
		}
		current = *record
		if before == nil && record.GamingOn == nil {
			return errRecordUnchanged
		}
		return nil
	})
	if err != nil && !errors.Is(err, errRecordUnchanged) {
		return GamingWatch{}, err
	}
	cpus, err := current.cpusInForce(machine, now)
	if err != nil {
		return GamingWatch{}, err
	}
	return GamingWatch{Programs: append([]string{}, current.Gaming.Programs...), CPUs: append([]int{}, cpus...)}, nil
}

// chosenSinceStart reports whether a thread count, last chosen at chosenAt, was chosen since report's program started.
// before is the state the report before left, nil for none, and it decides when report does not say the program's age.
func chosenSinceStart(report GamingReport, before *GamingState, chosenAt, now time.Time) bool {
	if report.Age != nil {
		return !chosenAt.IsZero() && !chosenAt.Before(now.Add(-*report.Age))
	}
	return before != nil && before.Overridden && before.Program == report.Program && now.Before(before.Until)
}

// gamingPrograms returns entries as the settings hold them, each once.
// A program name ends in .exe, and a folder is a full path with no backslash at its end.
func gamingPrograms(entries []string) ([]string, error) {
	var programs []string
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if strings.ContainsAny(entry, `<>"|?*`) {
			return nil, fmt.Errorf("the entry %q holds a character no Windows file name has; "+
				"way forward: name each program or its folder in full, since no pattern is read", entry)
		}
		isProgram := strings.HasSuffix(strings.ToLower(entry), programSuffix)
		if strings.ContainsAny(entry, `\/:`) {
			entry = strings.TrimRight(strings.ReplaceAll(entry, "/", `\`), `\`)
			if isProgram || !drivePathPattern.MatchString(entry) {
				return nil, fmt.Errorf("the entry %q is no program name and no folder on a drive; "+
					`way forward: name a program as in game.exe, or a folder as in D:\Games`, entry)
			}
		} else if !isProgram {
			entry += programSuffix
		}
		if !slices.ContainsFunc(programs, func(held string) bool { return strings.EqualFold(held, entry) }) {
			programs = append(programs, entry)
		}
	}
	return programs, nil
}

// ParseCPUs returns the CPU numbers text names, sorted and each once; an empty text names none.
// Text is a comma-separated list of numbers and ranges, as in `0-7,16`.
func ParseCPUs(text string) ([]int, error) {
	if text == "" {
		return nil, nil
	}
	var cpus []int
	for _, part := range strings.Split(text, ",") {
		first, last, isRange := strings.Cut(strings.TrimSpace(part), "-")
		if !isRange {
			last = first
		}
		from, fromErr := strconv.Atoi(first)
		to, toErr := strconv.Atoi(last)
		if fromErr != nil || toErr != nil || from < 0 || from > to || to > highestCPU {
			return nil, fmt.Errorf("%q names no CPUs; way forward: list numbers and ranges of CPUs, counted from 0, as in 0-7,16", text)
		}
		for cpu := from; cpu <= to; cpu++ {
			cpus = append(cpus, cpu)
		}
	}
	slices.Sort(cpus)
	return slices.Compact(cpus), nil
}
