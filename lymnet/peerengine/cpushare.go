// cpushare.go holds how many of the machine's threads the farm may use, and which CPUs that count means.
// It also holds what the Windows host last said of its CPUs, and the view that compares the two.

package peerengine

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/lymnet/internal/records"
)

// ShareSettings is what the operator chose of the machine's threads for the farm.
// The zero ShareSettings gives the farm every thread.
type ShareSettings struct {
	// Threads is how many threads the farm may use, 0 for every one.
	Threads int `json:"threads,omitempty"`
	// Order lists groups of CPUs in the order a count takes them, as in `0-15,16-31`; empty follows the machine's caches.
	Order string `json:"order,omitempty"`
	// ChosenAt is when Threads was last chosen.
	// It is zero while it never was, and after a change of the listed programs that found no choice standing.
	ChosenAt time.Time `json:"chosen_at,omitzero"`
}

// HostCPU is one hardware thread of the Windows host.
type HostCPU struct {
	// Number is the CPU's number as Windows counts it.
	Number int `json:"number"`
	// Core is equal for the threads of one core, and for no others.
	Core int `json:"core"`
	// Cache is equal for the CPUs that share a last-level cache, and for no others.
	Cache int `json:"cache"`
}

// HostShare is what the Windows host said of its CPUs and of the ones the farm has.
// The zero HostShare is no report.
type HostShare struct {
	// CPUs are the host's CPUs, empty while it never named them.
	CPUs []HostCPU `json:"cpus"`
	// Held lists the CPUs the farm has, as in `8-31`; empty when Fault is not.
	Held string `json:"held,omitempty"`
	// Fault is why the host could not read the CPUs the farm has.
	Fault string `json:"fault,omitempty"`
	// At is when the report arrived.
	At time.Time `json:"at"`
}

// GamingReport is what the Windows host says in one report.
type GamingReport struct {
	// Program is the file name of the listed program that runs, empty for none.
	Program string
	// Age is how long Program has run, nil when the host does not say.
	Age *time.Duration
	// Share is what the host read of its CPUs, nil from a host script of an earlier build.
	Share *HostShare
}

// ShareView is the farm's share of the machine's threads: what was chosen and what the Windows host read back.
// Each list of CPUs is sorted.
type ShareView struct {
	// Machine are the host's CPUs, empty while it never named them.
	Machine []int
	// Threads is the remembered count, 0 for every thread.
	Threads int
	// Remembered are the CPUs the remembered count means, empty while Machine is.
	Remembered []int
	// InForce are the CPUs the farm is to have now, empty while neither the machine nor a limit names any.
	InForce []int
	// Program is the listed program that runs, empty for none.
	Program string
	// Overridden says a count was chosen since Program started, which stands until it ends.
	Overridden bool
	// Held are the CPUs the farm has, as the host read them back; empty when HeldFault is not.
	Held []int
	// HeldFault is why Held is not known.
	HeldFault string
	// Pool is the number of run slots the farm offers now.
	Pool int

	cpus  []HostCPU
	order [][]int
}

// CPUsOf returns the CPUs a count of threads means on the view's machine, sorted.
// Count is above zero.
func (v ShareView) CPUsOf(count int) []int {
	return pickCPUs(v.cpus, count, v.order)
}

// ReadShareView returns the farm's share at now.
func ReadShareView(dirs Dirs, now time.Time) (ShareView, error) {
	record, err := ReadRecord(dirs)
	if err != nil {
		return ShareView{}, err
	}
	host, err := readHostShare(dirs)
	if err != nil {
		return ShareView{}, err
	}
	order, err := parseCPUOrder(record.Share.Order)
	if err != nil {
		return ShareView{}, err
	}
	remembered, err := record.rememberedCPUs(host.CPUs)
	if err != nil {
		return ShareView{}, err
	}
	inForce, err := record.cpusInForce(host.CPUs, now)
	if err != nil {
		return ShareView{}, err
	}
	view := ShareView{
		Machine: cpuNumbers(host.CPUs), Threads: record.Share.Threads, Program: policyOf(record).GamingProgram(now),
		Pool: record.Pool(now), cpus: host.CPUs, order: order,
	}
	view.Overridden = view.Program != "" && record.GamingOn.Overridden
	view.Remembered, view.InForce = remembered, inForce
	if remembered == nil {
		view.Remembered = view.Machine
	}
	if inForce == nil {
		view.InForce = view.Machine
	}
	switch {
	case host.At.IsZero():
		view.HeldFault = "the farm's script on Windows has not said; `lym peer start` names the Windows script to run when it is of an earlier lym"
	case !now.Before(host.At.Add(gamingReportAge)):
		view.HeldFault = "the farm's script on Windows last said so at " + host.At.Local().Format("15:04:05")
	case host.Fault != "":
		view.HeldFault = host.Fault
	default:
		if view.Held, err = ParseCPUs(host.Held); err != nil {
			return ShareView{}, err
		}
	}
	return view, nil
}

// ThreadsNote returns how the count record holds differs from the count asked for, and "" when it does not.
func ThreadsNote(asked int, record Record) string {
	held := record.Share.Threads
	if held == 0 || held == asked {
		return ""
	}
	return fmt.Sprintf("a count of %d would split a core, so the farm's count is %d", asked, held)
}

// ParseGamingReport returns the report that data, the JSON of the host script, holds.
func ParseGamingReport(data []byte) (GamingReport, error) {
	var sent struct {
		Program string `json:"program"`
		// Age is how many whole seconds Program has run.
		Age *int64 `json:"age"`
		// CPUs holds `<number>:<core>:<cache>` per CPU, separated by commas.
		CPUs  string `json:"cpus"`
		Held  string `json:"held"`
		Fault string `json:"fault"`
	}
	if err := json.Unmarshal(data, &sent); err != nil {
		return GamingReport{}, fmt.Errorf("decode the host's report: %w", err)
	}
	held, err := ParseCPUs(sent.Held)
	if err != nil {
		return GamingReport{}, fmt.Errorf("the CPUs the host says the farm has: %w", err)
	}
	share := &HostShare{Held: FormatCPUs(held), Fault: sent.Fault}
	if len(held) == 0 && share.Fault == "" {
		share.Fault = "the farm's script on Windows named no CPU"
	}
	for entry := range strings.SplitSeq(sent.CPUs, ",") {
		if entry == "" {
			continue
		}
		var numbers [3]int
		words := strings.Split(entry, ":")
		if len(words) != len(numbers) {
			return GamingReport{}, fmt.Errorf("the host's report names a CPU as %q; want its number, core and cache", entry)
		}
		for i, word := range words {
			if numbers[i], err = strconv.Atoi(word); err != nil {
				return GamingReport{}, fmt.Errorf("the host's report names a CPU as %q: %w", entry, err)
			}
		}
		share.CPUs = append(share.CPUs, HostCPU{Number: numbers[0], Core: numbers[1], Cache: numbers[2]})
	}
	report := GamingReport{Program: sent.Program, Share: share}
	if sent.Age != nil {
		if *sent.Age < 0 {
			return GamingReport{}, fmt.Errorf("the host's report says the program has run %d seconds", *sent.Age)
		}
		age := time.Duration(*sent.Age) * time.Second
		report.Age = &age
	}
	return report, nil
}

// FormatCPUs returns cpus, which are sorted, as ParseCPUs reads them, with ranges as in `0-7,16`.
func FormatCPUs(cpus []int) string {
	var parts []string
	for start := 0; start < len(cpus); {
		end := start
		for end+1 < len(cpus) && cpus[end+1] == cpus[end]+1 {
			end++
		}
		part := strconv.Itoa(cpus[start])
		if end > start {
			part += "-" + strconv.Itoa(cpus[end])
		}
		parts = append(parts, part)
		start = end + 1
	}
	return strings.Join(parts, ",")
}

// readHostShare returns the host's last report, the zero HostShare when there is none.
// A file that does not decode counts as no report.
func readHostShare(dirs Dirs) (HostShare, error) {
	share, _, err := records.ReadJSON[HostShare](dirs.HostSharePath(), dirs.HostSharePath()+recordLockSuffix)
	var syntax *json.SyntaxError
	var mistyped *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syntax) || errors.As(err, &mistyped):
		return HostShare{}, nil
	case err != nil:
		return HostShare{}, fmt.Errorf("read what the Windows host said of its CPUs: %w", err)
	}
	return share, nil
}

// takeHostShare stores share as the host's report of now and returns the host's CPUs.
// A share that names no CPU keeps those of the report before, and a nil share stores nothing.
func takeHostShare(dirs Dirs, share *HostShare, now time.Time) ([]HostCPU, error) {
	held, err := readHostShare(dirs)
	if err != nil || share == nil {
		return held.CPUs, err
	}
	next := *share
	next.At = now.UTC()
	if len(next.CPUs) == 0 {
		next.CPUs = held.CPUs
	}
	if err := records.WriteJSON(dirs.HostSharePath(), dirs.HostSharePath()+recordLockSuffix, next); err != nil {
		return nil, fmt.Errorf("store what the Windows host said of its CPUs: %w", err)
	}
	return next.CPUs, nil
}

// wholeThreads returns the count to remember for asked, 0 for every thread of machine.
// It is the most threads up to asked that split no core, and at least one core.
// With no machine known it is asked itself.
func wholeThreads(machine []HostCPU, asked int, order string) (int, error) {
	if asked < 0 {
		return 0, fmt.Errorf("the thread count %d is below 0; way forward: name a count of 1 or more, or 0 for every thread", asked)
	}
	if asked == 0 || len(machine) == 0 {
		return asked, nil
	}
	if asked > len(machine) {
		return 0, fmt.Errorf("this machine has %d threads and not %d; way forward: name a count of at most %d, or 0 for every thread",
			len(machine), asked, len(machine))
	}
	groups, err := parseCPUOrder(order)
	if err != nil {
		return 0, err
	}
	whole := len(pickCPUs(machine, asked, groups))
	if whole == len(machine) {
		return 0, nil
	}
	return whole, nil
}

// rememberedCPUs returns the CPUs of machine the remembered count means, nil for every CPU and while machine is empty.
func (r Record) rememberedCPUs(machine []HostCPU) ([]int, error) {
	if r.Share.Threads == 0 || r.Share.Threads >= len(machine) {
		return nil, nil
	}
	order, err := parseCPUOrder(r.Share.Order)
	if err != nil {
		return nil, err
	}
	return pickCPUs(machine, r.Share.Threads, order), nil
}

// cpusInForce returns the CPUs of machine the farm is to have at now, nil for every CPU.
// They are the remembered ones, or those of gaming mode while it is on and names no more of them.
func (r Record) cpusInForce(machine []HostCPU, now time.Time) ([]int, error) {
	remembered, err := r.rememberedCPUs(machine)
	if err != nil || !r.gamingHolds(now) {
		return remembered, err
	}
	limit, err := ParseCPUs(r.Gaming.CPUs)
	if err != nil {
		return nil, err
	}
	if len(limit) == 0 || (remembered != nil && len(limit) > len(remembered)) {
		return remembered, nil
	}
	return limit, nil
}

// parseCPUOrder returns the groups of CPUs text lists, in its order; an empty text lists none.
func parseCPUOrder(text string) ([][]int, error) {
	if text == "" {
		return nil, nil
	}
	var groups [][]int
	for part := range strings.SplitSeq(text, ",") {
		group, err := ParseCPUs(strings.TrimSpace(part))
		if err == nil && len(group) == 0 {
			err = errors.New("an entry between two commas is empty")
		}
		if err != nil {
			return nil, fmt.Errorf("the CPU order %q: %w; way forward: list ranges of CPUs in the order the farm takes them, as in 0-15,16-31", text, err)
		}
		groups = append(groups, group)
	}
	return groups, nil
}

// pickCPUs returns the CPUs of machine that count threads mean, sorted.
// They are whole cores, as many as count has room for and at least one.
// The groups of order go first, each from its highest CPU number down.
// The rest follow by last-level cache, the one with the highest CPU number first.
func pickCPUs(machine []HostCPU, count int, order [][]int) []int {
	var picked []int
	for _, core := range coresInOrder(machine, order) {
		if len(picked) > 0 && len(picked)+len(core) > count {
			break
		}
		picked = append(picked, core...)
	}
	slices.Sort(picked)
	return picked
}

// coresInOrder returns the CPUs of each core of machine, in the order a count takes them.
func coresInOrder(machine []HostCPU, order [][]int) [][]int {
	type core struct {
		cpus []int
		// group is the place in order of the first group that names a CPU of the core, past its end for none.
		group, cache, highest int
	}
	cores := map[int]*core{}
	cacheHighest := map[int]int{}
	for _, cpu := range machine {
		if cores[cpu.Core] == nil {
			cores[cpu.Core] = &core{group: len(order), cache: cpu.Cache}
		}
		held := cores[cpu.Core]
		held.cpus = append(held.cpus, cpu.Number)
		held.highest = max(held.highest, cpu.Number)
		cacheHighest[cpu.Cache] = max(cacheHighest[cpu.Cache], cpu.Number)
		if at := slices.IndexFunc(order, func(group []int) bool { return slices.Contains(group, cpu.Number) }); at >= 0 {
			held.group = min(held.group, at)
		}
	}
	sorted := slices.SortedFunc(maps.Values(cores), func(a, b *core) int {
		byGroup := cmp.Compare(a.group, b.group)
		if byGroup == 0 && a.group == len(order) {
			byGroup = cmp.Compare(cacheHighest[b.cache], cacheHighest[a.cache])
		}
		return cmp.Or(byGroup, cmp.Compare(b.highest, a.highest))
	})
	cpus := make([][]int, len(sorted))
	for i, held := range sorted {
		cpus[i] = held.cpus
	}
	return cpus
}

// cpuNumbers returns the numbers of cpus, sorted.
func cpuNumbers(cpus []HostCPU) []int {
	numbers := make([]int, len(cpus))
	for i, cpu := range cpus {
		numbers[i] = cpu.Number
	}
	slices.Sort(numbers)
	return numbers
}
