// intakestart.go holds `lym board intake start` and the intake wiring the verbs share.
// The wiring says where the intake agent's files lie under the prime and which session an intake verb runs for.

package boardcli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubissues"
	"github.com/Knatte18/loomyard/internal/intakeagent"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// intakeGeometry is where the intake agent's files lie, in the prime's `.lym/beam/` directory.
type intakeGeometry struct {
	prime      *lymcwd.Location
	recordPath string
	reportDir  string
}

// resolveIntakeGeometry places the intake agent's files under the prime of location's hub.
func resolveIntakeGeometry(location *lymcwd.Location) (intakeGeometry, error) {
	prime, err := hubgeom.PrimeWithoutGit(location)
	if err != nil {
		return intakeGeometry{}, err
	}
	recordPath, err := hubgeom.IntakeRecordPath(prime)
	if err != nil {
		return intakeGeometry{}, err
	}
	return intakeGeometry{
		prime:      prime,
		recordPath: recordPath,
		reportDir:  hubgeom.IntakeReportDir(prime),
	}, nil
}

// intakeCaller is the session an intake verb runs for.
type intakeCaller struct {
	// strandName is the caller's full agent name, empty for the operator at a terminal.
	strandName string
	// recordPath is the intake record's path, set for an intake strand alone.
	recordPath string
	// tented marks a caller inside a tent.
	tented bool
}

// isIntakeStrand reports whether the caller is a session of the intake agent's role.
func (c intakeCaller) isIntakeStrand() bool {
	return intakeagent.IsStrand(c.strandName)
}

// record reads the intake record, refusing when it does not name the caller's strand.
func (c intakeCaller) record() (intakeagent.Record, error) {
	record, found, err := intakeagent.ReadRecord(c.recordPath)
	if err != nil {
		return intakeagent.Record{}, fmt.Errorf("the intake record does not read: %v; way forward: retry", err)
	}
	if !found || record.AgentName != c.strandName {
		return intakeagent.Record{}, c.unnamed()
	}
	return record, nil
}

// unnamed is the refusal of a verb from an intake strand the record no longer names.
func (c intakeCaller) unnamed() error {
	return fmt.Errorf("the intake record no longer names the intake strand %s, so it reads and writes no issue; "+
		"way forward: end this strand, since its intake has been concluded", c.strandName)
}

// checkListed refuses an issue outside the caller's listing and one a read saw untrusted.
// It also refuses a caller the record does not name.
func (c intakeCaller) checkListed(number int) error {
	record, err := c.record()
	if err != nil {
		return err
	}
	if !record.Listed(number) {
		return fmt.Errorf("issue #%d is not in the intake strand %s's listing (%s); way forward: import or close only an issue of the listing",
			number, c.strandName, record.Numbers())
	}
	if record.Untrusted()[number] {
		return boardengine.WaitsForVetting(number)
	}
	return nil
}

// recordVerdicts writes one read's trust verdicts into the intake record, refusing when the write fails.
func (c intakeCaller) recordVerdicts(verdicts map[int]bool) error {
	err := intakeagent.RecordVerdicts(c.recordPath, c.strandName, verdicts)
	switch {
	case errors.Is(err, intakeagent.ErrNotNamed):
		return c.unnamed()
	case err != nil:
		return fmt.Errorf("the read's trust verdicts were not written into the intake record, so no issue text is shown or written: %v; "+
			"way forward: retry", err)
	}
	return nil
}

// intakeStartPayload is the optional payload of `intake start`.
var intakeStartPayload = payloadKeys{optional: []string{"leave_out", "named_waiting"}}

// intakeLeaveOut is what `intake start` leaves out of the agent's listing.
type intakeLeaveOut struct {
	// LeaveOut holds issues left out while they stand open, such as those an earlier agent reported failed.
	LeaveOut []int `json:"leave_out"`
	// NamedWaiting holds issues already named as waiting for vetting, left out while they read untrusted.
	NamedWaiting []int `json:"named_waiting"`
}

// leftOutIssue is one issue `intake start` left out that its fresh listing shows open, as it prints it.
type leftOutIssue struct {
	Number    int  `json:"number"`
	Untrusted bool `json:"untrusted"`
}

// readIntakeLeaveOut reads the optional payload of `intake start`; no payload leaves nothing out.
func readIntakeLeaveOut(args []string) (intakeLeaveOut, error) {
	var leave intakeLeaveOut
	if len(args) == 0 {
		return leave, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal([]byte(args[0]), &fields); err != nil {
		return leave, fmt.Errorf("the payload does not read: %v", err)
	}
	if err := refuseUnknownKey(intakeStartPayload, fields); err != nil {
		return leave, err
	}
	if err := json.Unmarshal([]byte(args[0]), &leave); err != nil {
		return leave, fmt.Errorf("the payload does not read: %v", err)
	}
	return leave, nil
}

// intakeStart starts the intake agent over every open issue of repo that no entry of b records.
// It leaves out each issue of leave.LeaveOut, and each of leave.NamedWaiting while it reads untrusted.
// It names each left-out issue the listing shows open, marked untrusted where it reads so.
// It names the issues that wait for the operator's vetting apart, with their summary.
// It starts no agent over such issues alone.
// With more untrusted open issues than the flood threshold it starts no agent, trusted issues included.
// Left-out issues count toward that threshold.
// It then prints the flood with the first of those issues and their count, so a flood costs no agent run.
// It refuses on any machine but the prime's owner, and while the intake record names a live strand.
// A refusal after the listing prints the waiting and left-out issues beside its error.
func intakeStart(out io.Writer, b *boardengine.Board, repo *hubissues.Repo, places intakeGeometry, leave intakeLeaveOut) int {
	if err := refuseOffPrimeOwner(places.prime); err != nil {
		return outputError(out, err.Error())
	}
	recorded, err := b.RecordedIssues()
	if err != nil {
		return outputError(out, err.Error())
	}
	reads, err := repo.ReadOpenIssues()
	if err != nil {
		return outputError(out, err.Error())
	}
	var issues []intakeagent.ListedIssue
	var untrustedOpen []int
	trusted, waiting, leftOut := []int{}, []int{}, []leftOutIssue{}
	for _, read := range reads {
		number := read.Issue.Number
		if _, done := recorded[number]; done {
			continue
		}
		if read.Untrusted {
			untrustedOpen = append(untrustedOpen, number)
		}
		if slices.Contains(leave.LeaveOut, number) || (read.Untrusted && slices.Contains(leave.NamedWaiting, number)) {
			leftOut = append(leftOut, leftOutIssue{Number: number, Untrusted: read.Untrusted})
			continue
		}
		issues = append(issues, intakeagent.ListedIssue{Number: number, Untrusted: read.Untrusted})
		if read.Untrusted {
			waiting = append(waiting, number)
		} else {
			trusted = append(trusted, number)
		}
	}
	if len(untrustedOpen) > intakeagent.FloodThreshold {
		return output.Ok(out, map[string]any{
			"issues": []int{}, "flood": true, "waiting": untrustedOpen[:intakeagent.WaitingNamedFirst],
			"waiting_summary": intakeagent.WaitingSummary(untrustedOpen), "left_out": leftOut,
		})
	}
	summary := intakeagent.WaitingSummary(waiting)
	if len(trusted) == 0 {
		return output.Ok(out, map[string]any{"issues": trusted, "waiting": waiting, "waiting_summary": summary, "left_out": leftOut})
	}

	startRefused := func(message string) int {
		return output.ErrFields(out, message, map[string]any{"waiting": waiting, "waiting_summary": summary, "left_out": leftOut})
	}
	model, err := resolveModel(fabricengine.ConfigDirs(places.prime), intakeagent.ModelSpec)
	if err != nil {
		return startRefused(fmt.Sprintf("the intake agent's model %s does not resolve: %v", intakeagent.ModelSpec, err))
	}
	parent, err := orchcli.NoticeDestination(places.prime)
	if err != nil {
		return startRefused(fmt.Sprintf("read the nearest live orch: %v", err))
	}
	starter := strandNameFromEnv()
	if starter == "" {
		starter = agentname.CallerOperator
	}
	shuttle, err := battencli.IntakeShuttle(places.prime)
	if err != nil {
		return startRefused(fmt.Sprintf("open the shuttle the intake agent runs through: %v", err))
	}
	record, err := intakeagent.Start(shuttle, intakeagent.StartRequest{
		RecordPath:  places.recordPath,
		ReportDir:   places.reportDir,
		StencilsDir: fabriclayout.StencilsDir(places.prime.HubPath),
		Parent:      parent.Name,
		Model:       model,
		Starter:     starter,
		Issues:      issues,
		Now:         time.Now(),
	})
	if err != nil {
		return startRefused(err.Error())
	}
	return output.Ok(out, map[string]any{
		"strand": record.AgentName, "report": record.ReportPath, "issues": trusted, "waiting": waiting, "waiting_summary": summary,
		"left_out": leftOut,
	})
}

// refuseOffPrimeOwner refuses when another machine owns the hub's prime, naming it and the prime's orch there.
func refuseOffPrimeOwner(prime *lymcwd.Location) error {
	boardDir := fabriclayout.BoardDir(prime.HubPath)
	owners, err := boardengine.ReadOwners(boardDir)
	if err != nil {
		return err
	}
	here, err := machinename.ReadIdentity()
	if err != nil {
		return err
	}
	if !boardengine.OwnedElsewhere(owners.Prime, owners.Registry, here) {
		return nil
	}
	orch := agentname.RoleOrch
	if shortname, found := fabricengine.ReadShortname(boardDir); found {
		if name, err := agentname.Format(shortname, "", agentname.RoleOrch); err == nil {
			orch = name
		}
	}
	return fmt.Errorf("the prime is owned by %s, and only its owner machine starts the intake agent; "+
		"way forward: ask the prime's orch there, %s, to run `lym board intake start`", owners.Prime, agentname.FormatMachineAddress(owners.Prime, orch))
}

// resolveModel resolves the model spec against the model registry of the config layers dirs.
func resolveModel(dirs configengine.Dirs, spec string) (shuttleengine.ModelChoice, error) {
	parsed, err := modelspec.Parse(spec)
	if err != nil {
		return shuttleengine.ModelChoice{}, err
	}
	registry, err := modelspec.LoadRegistry(dirs)
	if err != nil {
		return shuttleengine.ModelChoice{}, err
	}
	resolved, err := registry.Resolve(parsed)
	if err != nil {
		return shuttleengine.ModelChoice{}, err
	}
	return shuttleengine.NewModelChoice(resolved), nil
}
