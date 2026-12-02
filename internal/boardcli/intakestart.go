// intakestart.go holds `lym board intake start` and the intake wiring the verbs share.
// The wiring says where the intake agent's files lie under the prime and which session an intake verb runs for.
// It also says which shuttle the agent runs through.

package boardcli

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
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
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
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
		reportDir:  filepath.Join(hubgeom.DobbyBeamDir(prime), lymdirs.IntakeReportDirName),
	}, nil
}

// intakeCaller is the session an intake verb runs for.
type intakeCaller struct {
	// strandName is the caller's full agent name, empty for the operator at a terminal.
	strandName string
	// recordPath is the intake record's path, set for an intake strand alone.
	recordPath string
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

// checkListed refuses an issue outside the caller's listing, and a caller the record does not name.
func (c intakeCaller) checkListed(number int) error {
	record, err := c.record()
	if err != nil {
		return err
	}
	if !record.Listed(number) {
		return fmt.Errorf("issue #%d is not in the intake strand %s's listing (%s); way forward: import or close only an issue of the listing",
			number, c.strandName, record.Numbers())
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

// intakeStart starts the intake agent over every open issue of repo that no entry of b records.
// It refuses on any machine but the prime's owner, and while the intake record names a live strand.
func intakeStart(out io.Writer, b *boardengine.Board, repo *hubissues.Repo, places intakeGeometry) int {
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
	numbers := []int{}
	for _, read := range reads {
		if _, done := recorded[read.Issue.Number]; done {
			continue
		}
		issues = append(issues, intakeagent.ListedIssue{Number: read.Issue.Number, Untrusted: read.Untrusted})
		numbers = append(numbers, read.Issue.Number)
	}
	if len(issues) == 0 {
		return output.Ok(out, map[string]any{"issues": numbers})
	}

	model, err := resolveIntakeModel(fabricengine.ConfigDirs(places.prime))
	if err != nil {
		return outputError(out, fmt.Sprintf("the intake agent's model %s does not resolve: %v", intakeagent.ModelSpec, err))
	}
	parent, err := orchcli.NoticeDestination(places.prime)
	if err != nil {
		return outputError(out, fmt.Sprintf("read the nearest live orch: %v", err))
	}
	starter := strandNameFromEnv()
	if starter == "" {
		starter = agentname.CallerOperator
	}
	shuttle, err := newIntakeShuttle(places.prime)
	if err != nil {
		return outputError(out, fmt.Sprintf("open the shuttle the intake agent runs through: %v", err))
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
		return outputError(out, err.Error())
	}
	return output.Ok(out, map[string]any{"strand": record.AgentName, "report": record.ReportPath, "issues": numbers})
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

// resolveIntakeModel resolves the intake agent's model spec against the hub's model registry.
func resolveIntakeModel(dirs configengine.Dirs) (shuttleengine.ModelChoice, error) {
	parsed, err := modelspec.Parse(intakeagent.ModelSpec)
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

// newIntakeShuttle builds the shuttle the intake agent runs through over the prime, with reed over the prime's session.
func newIntakeShuttle(prime *lymcwd.Location) (*intakeagent.Shuttle, error) {
	runner, err := battencli.ShuttleRunner(prime)
	if err != nil {
		return nil, err
	}
	reedConfig, err := reedengine.LoadConfig(fabricengine.ConfigDirs(prime), "reed")
	if err != nil {
		return nil, err
	}
	reedGeometry, err := hubgeom.ReedGeometry(prime)
	if err != nil {
		return nil, err
	}
	return intakeagent.NewShuttle(runner, reedengine.New(reedConfig, reedGeometry, shuttleengines.EnvScrub())), nil
}
