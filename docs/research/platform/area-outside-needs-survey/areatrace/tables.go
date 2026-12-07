// tables.go is the entry point of the package: BuildTables reads a raw directory and writes the tab-separated tables.
// It also holds the per-call rules that decide which table gets which row.

package areatrace

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// ttyRequests are the terminal ioctl requests the ioctls table records whatever their result.
var ttyRequests = map[string]bool{
	"TCGETS": true, "TCGETS2": true, "TIOCGWINSZ": true, "TIOCGPGRP": true,
	"TIOCSCTTY": true, "TIOCSPGRP": true, "TIOCSTI": true,
}

// fieldEscaper keeps a tab or line break inside a traced value from breaking the table's rows.
var fieldEscaper = strings.NewReplacer("\t", `\t`, "\n", `\n`, "\r", `\r`)

// rowCounter counts identical rows and renders them as a table with a trailing count column.
type rowCounter struct {
	header string
	counts map[string]int
}

// newRowCounter returns an empty table whose header is columns followed by "count".
func newRowCounter(columns ...string) *rowCounter {
	return &rowCounter{header: strings.Join(columns, "\t") + "\tcount", counts: make(map[string]int)}
}

// add counts one row made of fields.
func (r *rowCounter) add(fields ...string) {
	escaped := make([]string, len(fields))
	for i, field := range fields {
		escaped[i] = fieldEscaper.Replace(field)
	}
	r.counts[strings.Join(escaped, "\t")]++
}

// render returns the table text: the header line, then every row in sorted order with its count.
func (r *rowCounter) render() string {
	keys := make([]string, 0, len(r.counts))
	for key := range r.counts {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var builder strings.Builder
	builder.WriteString(r.header + "\n")
	for _, key := range keys {
		builder.WriteString(key + "\t" + strconv.Itoa(r.counts[key]) + "\n")
	}
	return builder.String()
}

// tableBuilder accumulates the rows of every table while the trace files are streamed.
type tableBuilder struct {
	steps   stepList
	named   namedPaths
	lineage *lineage

	denials      *rowCounter
	outsideNeeds *rowCounter
	sockets      *rowCounter
	execs        *rowCounter
	ioctls       *rowCounter
}

// newTableBuilder returns a builder with every table empty.
func newTableBuilder(steps stepList, named namedPaths, lin *lineage) *tableBuilder {
	return &tableBuilder{
		steps:        steps,
		named:        named,
		lineage:      lin,
		denials:      newRowCounter("step", "domain", "process", "syscall", "right", "resource", "errno"),
		outsideNeeds: newRowCounter("step", "domain", "process", "kind", "result", "path"),
		sockets:      newRowCounter("step", "domain", "process", "syscall", "address", "result"),
		execs:        newRowCounter("step", "domain", "parent", "process", "path"),
		ioctls:       newRowCounter("step", "domain", "process", "device", "request", "result"),
	}
}

// observe adds the rows one call of one thread contributes.
func (b *tableBuilder) observe(thread threadKey, c call) {
	state := b.lineage.groupFor(thread).stateBefore(c.time)
	stepName := b.steps.nameAt(c.time)
	domain := domainOf(state.depth)
	process := processName(state.name)
	outcome := c.result.outcome()

	info, takesPath := pathCalls[c.name]
	var absolute, shown string
	hasPath := false
	if takesPath {
		if raw, dir, ok := c.pathArgument(info); ok {
			absolute = resolvePath(raw, dir, state.cwd)
			shown = b.named.display(absolute, info.kind == kindExec)
			hasPath = true
		}
	}
	addr, hasAddr := socketAddress(c)
	addrText := ""
	if hasAddr {
		addrText = addr.format(func(p string) string { return b.named.display(p, false) })
	}

	if c.result.failed && (c.result.errno == "EACCES" || c.result.errno == "EPERM") {
		resource := b.denialResource(c, hasPath, shown, hasAddr, addrText)
		b.denials.add(stepName, domain, process, c.name, requiredRight(c, addr, hasAddr), resource, c.result.errno)
	}
	if hasPath && domain != domainOutside && b.named.isOutsideHubAndAreas(absolute) {
		b.outsideNeeds.add(stepName, domain, process, accessKind(c, info), outcome, shown)
	}
	if hasAddr {
		b.sockets.add(stepName, domain, process, c.name, addrText, outcome)
	}
	if hasPath && info.kind == kindExec && !c.result.failed {
		b.execs.add(stepName, domain, process, processName(path.Base(absolute)), shown)
	}
	if c.name == "ioctl" {
		request := ioctlRequest(c)
		if c.result.failed || ttyRequests[request] {
			device := collapseDigits(b.named.replace(ioctlDevice(c)))
			b.ioctls.add(stepName, domain, process, device, request, outcome)
		}
	}
}

// denialResource describes what a denied call tried to reach, in the form of the denials table's resource column.
func (b *tableBuilder) denialResource(c call, hasPath bool, shown string, hasAddr bool, addrText string) string {
	switch {
	case hasPath:
		return shown
	case hasAddr:
		return addrText
	}
	switch c.name {
	case "ioctl":
		return b.named.display(ioctlDevice(c), false) + " " + ioctlRequest(c)
	case "kill", "tgkill", "tkill":
		return signalResource(c)
	}
	return "?"
}

// summaryRows returns the summary table's rows, sorted by fact.
func summaryRows(stats traceStats, lin *lineage) [][2]string {
	counts := lin.domainCounts()
	rows := [][2]string{
		{"files read", strconv.Itoa(stats.files)},
		{"lines read", strconv.Itoa(stats.lines)},
		{"lines skipped as unparsable", strconv.Itoa(stats.unparsable)},
		{"lines skipped as unfinished", strconv.Itoa(stats.unfinished)},
		{"thread groups seen", strconv.Itoa(len(lin.groups))},
		{"successful landlock_restrict_self calls", strconv.Itoa(stats.landlockCalls)},
	}
	for _, domain := range []string{domainOutside, domainArea, domainSession} {
		rows = append(rows, [2]string{"thread groups in domain " + domain, strconv.Itoa(counts[domain])})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i][0] < rows[j][0] })
	return rows
}

// renderSummary returns the summary table text.
func renderSummary(rows [][2]string) string {
	var builder strings.Builder
	builder.WriteString("fact\tvalue\n")
	for _, row := range rows {
		builder.WriteString(row[0] + "\t" + row[1] + "\n")
	}
	return builder.String()
}

// BuildTables reads the raw directory rawDir and writes the study's tables under outDir.
// The raw directory holds trace/, a directory of per-thread strace files named <prefix>.<tid>.
// It also holds steps.tsv, which lists the study's steps by start time.
// Its paths.tsv names directories of the study.
// It creates outDir if needed.
// It writes denials.tsv, outside-needs.tsv, sockets.tsv, execs.tsv, ioctls.tsv and summary.tsv into it.
// The trace files are read twice and never held in memory: once to replay the process tree, once to fill the tables.
// A line that cannot be parsed is counted in summary.tsv and skipped.
func BuildTables(rawDir, outDir string) error {
	steps, err := readSteps(filepath.Join(rawDir, "steps.tsv"))
	if err != nil {
		return err
	}
	named, err := readNamedPaths(filepath.Join(rawDir, "paths.tsv"))
	if err != nil {
		return err
	}
	files, err := listTraceFiles(filepath.Join(rawDir, "trace"))
	if err != nil {
		return err
	}
	events, stats, err := collectEvents(files)
	if err != nil {
		return err
	}
	lin := replayLineage(events, files)

	builder := newTableBuilder(steps, named, lin)
	for _, file := range files {
		err := readTraceLines(file.path, func(c call, kind lineKind) {
			if kind == lineCall {
				builder.observe(file.thread, c)
			}
		})
		if err != nil {
			return err
		}
	}

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}
	outputs := map[string]string{
		"denials.tsv":       builder.denials.render(),
		"outside-needs.tsv": builder.outsideNeeds.render(),
		"sockets.tsv":       builder.sockets.render(),
		"execs.tsv":         builder.execs.render(),
		"ioctls.tsv":        builder.ioctls.render(),
		"summary.tsv":       renderSummary(summaryRows(stats, lin)),
	}
	for name, content := range outputs {
		if err := os.WriteFile(filepath.Join(outDir, name), []byte(content), 0o644); err != nil {
			return fmt.Errorf("write %s: %w", name, err)
		}
	}
	return nil
}
