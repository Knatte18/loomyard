// cloneflow.go holds the flow of a clone: its refusals, its phase requests, its action order and its teardown.
// It also holds the verdict a clone ends in.

package fabriccore

import (
	"errors"
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// The parts of a snapshot that a clone asks for.
const (
	// FieldCloneArgs is whether the directory the hub is created in stands,
	// and the validation of the subpath and the supplied shortname.
	FieldCloneArgs Field = "clone_args"
	// FieldCloneLayout is what origin's layout shows a one-URL clone.
	FieldCloneLayout Field = "clone_layout"
	// FieldCloneHub is the hub's name and path, what stands there, and the shortnames of the machine's other hubs.
	FieldCloneHub Field = "clone_hub"
	// FieldCloneProbe is what the records candidate records before any hub exists.
	FieldCloneProbe Field = "clone_probe"
	// FieldCloneSubpath is whether a reset clone would refuse its subpath.
	FieldCloneSubpath Field = "clone_subpath"
	// FieldCloneCode is the state of the code clone and the branch it checked out.
	FieldCloneCode Field = "clone_code"
	// FieldCloneBoardRecords is the records a joined hub's board holds.
	FieldCloneBoardRecords Field = "clone_board_records"
	// FieldCloneAnchor is the committed anchor marker, a superseded one and the requested subpath's directory.
	FieldCloneAnchor Field = "clone_anchor"
	// FieldClonePrime is the resolution of the prime at its anchor.
	FieldClonePrime Field = "clone_prime"
)

// The action kinds only a clone lists.
// Each kind's comment names the fields of an action that the kind reads.
const (
	// ActionHubReset removes the hub standing at Path for the clone the request Clone spells: Path and Clone.
	ActionHubReset ActionKind = "hub_reset"
	// ActionHubCreate creates the hub directory, refusing one that exists, for the clone Clone spells: Path and Clone.
	ActionHubCreate ActionKind = "hub_create"
	// ActionRepoClone clones the URL Ref to Path: Store, Ref, Path and Message, where a derived URL came from.
	ActionRepoClone ActionKind = "repo_clone"
	// ActionRecordsStoreInit makes a one-repository records store at Path from the URL Ref: Ref, Path and Origin.
	// Origin fetches the store's records, for a join.
	ActionRecordsStoreInit ActionKind = "records_store_init"
	// ActionRecordsPrimary checks the records store at Path out onto the records branch of the code branch Ref:
	// Path, Ref and OneRepository, which also records that branch in the store.
	ActionRecordsPrimary ActionKind = "records_primary"
	// ActionBoardWorktree makes the board worktree at Path on the branch Ref of the records store Paths[0]:
	// Path, Ref and Paths.
	ActionBoardWorktree ActionKind = "board_worktree"
	// ActionScratchDir makes the hub's never-tracked directory: Path.
	ActionScratchDir ActionKind = "scratch_dir"
	// ActionBindingWrite records the code URL Ref in the board at Path: Path and Ref.
	ActionBindingWrite ActionKind = "binding_write"
	// ActionShortnameWrite records the shortname Ref in the board at Path: Path and Ref.
	ActionShortnameWrite ActionKind = "shortname_write"
	// ActionHubTeardown removes the hub this clone created: Path, Owner and Dirt.
	ActionHubTeardown ActionKind = "hub_teardown"
)

// cloneAnchorSubject is the subject of the commit that records a new hub's anchor.
const cloneAnchorSubject = "fabric clone: record anchor"

// NamedHub is a hub that has recorded a shortname.
type NamedHub struct {
	Path      string
	Shortname string
}

// CloneFacts is what a clone is handed and reads.
// Each read keeps its own error, so the verdict returns it unchanged.
type CloneFacts struct {
	// Cwd is the directory the hub is created in, and Options the clone's request.
	Cwd     string
	Options fabriclayout.CloneOptions
	// AnchorFile and StaleAnchorFile name the anchor marker and its superseded name.
	AnchorFile      string
	StaleAnchorFile string
	// Read holds the fields read so far.
	Read map[Field]bool

	// DirErr refuses a Cwd that is no directory, and SubpathErr an unusable subpath.
	DirErr     error
	SubpathErr error
	// ShortnameErr refuses a supplied shortname that breaks the grammar.
	ShortnameErr error
	// Subpath is the validated anchor asked for, and SubpathExplicit whether the request named one.
	Subpath         string
	SubpathExplicit bool

	// LayoutErr is a failed read of origin's layout or the refusal it calls for.
	LayoutErr        error
	OriginHoldsBoard bool
	// OriginHeads maps each records branch on origin to its tip.
	OriginHeads map[string]string

	// Name is the hub's name, empty when no URL gives one, and HubPath, CodePath and RecordsPath where things go.
	Name        string
	HubPath     string
	CodePath    string
	RecordsPath string
	// HubStands is whether something stands at HubPath.
	HubStands    bool
	HubCompleted bool
	HubWork      HubWork
	// MoveAside spells the move of a standing hub out of the clone's way.
	MoveAside string
	// HubErr is the refusal of a reset target, or a failure to read a standing hub or the hubs beside it.
	HubErr error
	// OtherHubs are the hubs of the machine and of Cwd that have a shortname, without the one at HubPath.
	OtherHubs []NamedHub

	ProbeErr error
	// Binding is the effective code URL, and WriteBinding whether the clone records it.
	Binding      string
	WriteBinding bool
	BindingErr   error
	// RecordedShortname and ShortnameFound are the recorded shortname.
	RecordedShortname string
	ShortnameFound    bool
	// FreshBind is whether lym has never touched the records.
	FreshBind bool
	// LooksLikeRecords is whether the records candidate passes the guard against a swapped argument order.
	LooksLikeRecords bool

	SubpathBeforeErr error

	UncheckedOutErr error
	CodeBranch      string
	CodeBranchErr   error

	BoardRecordsErr error

	// AnchorMarked is whether the prime's records worktree carries a marker, which records RecordedAnchor.
	AnchorMarked      bool
	RecordedAnchor    string
	RecordedAnchorErr error
	StaleAnchor       bool
	SubpathIsDir      bool

	PrimeErr error
}

// OneRepository reports whether the clone makes a one-repository hub: one URL, seeded or joined.
func (f CloneFacts) OneRepository() bool {
	return f.Options.WarpURL == "" && (f.Options.SingleRepo || f.OriginHoldsBoard)
}

// codeURL returns the URL the code store is cloned from.
func (f CloneFacts) codeURL() string {
	if f.OneRepository() {
		return f.Options.WeftURL
	}
	return f.Binding
}

// binding returns the code URL the hub records and whether the clone writes it.
// A seeded hub records its one URL.
func (f CloneFacts) binding() (url string, write bool) {
	if f.Options.SingleRepo {
		return f.Options.WeftURL, true
	}
	return f.Binding, f.WriteBinding
}

// shortname resolves the shortname the clone takes.
// A seeded hub holds no record yet.
func (f CloneFacts) shortname() (effective string, write bool, warning string, refusal *Refusal) {
	return ResolveShortname(f.RecordedShortname, f.ShortnameFound, f.Options.Shortname, f.FreshBind || f.Options.SingleRepo)
}

// otherHubsNamed returns the paths of the other hubs that have recorded shortname.
func (f CloneFacts) otherHubsNamed(shortname string) []string {
	var paths []string
	for _, hub := range f.OtherHubs {
		if hub.Shortname == shortname {
			paths = append(paths, hub.Path)
		}
	}
	return paths
}

// anchor returns the anchor the hub takes: the recorded one when the marker stands, else the requested one.
func (f CloneFacts) anchor() string {
	if f.AnchorMarked {
		return f.RecordedAnchor
	}
	return f.Subpath
}

// cloneStop returns the first thing, in the order the reads are made, that ends the clone on the facts read so far.
// It returns nil while nothing does.
func cloneStop(facts CloneFacts) error {
	if !facts.Read[FieldCloneArgs] {
		return nil
	}
	if err := cloneArgumentStop(facts); err != nil {
		return err
	}
	if err := cloneBeforeHubStop(facts); err != nil {
		return err
	}
	return cloneAfterHubStop(facts)
}

// cloneArgumentStop returns the stop of an argument or of origin's layout.
func cloneArgumentStop(facts CloneFacts) error {
	opts := facts.Options
	switch {
	case facts.DirErr != nil:
		return facts.DirErr
	case opts.WeftURL == "":
		return errors.New("the records repository's URL is required")
	case opts.DiscardWork && !opts.Reset:
		return &Refusal{
			Reason:     fmt.Sprintf("--%s only widens --reset", CloneDiscardWorkFlag),
			WayForward: "way forward: pass --reset with it, or leave it out",
		}
	case facts.SubpathErr != nil:
		return facts.SubpathErr
	case facts.ShortnameErr != nil:
		return facts.ShortnameErr
	case opts.SingleRepo && opts.WarpURL != "":
		return &Refusal{
			Reason:     "--single-repo takes the project repository's URL alone",
			WayForward: "way forward: give --single-repo one URL, the project repository's, or leave --single-repo out to keep the records in a repository of their own",
		}
	case opts.SingleRepo && opts.Shortname == "":
		return &Refusal{Reason: "a fresh --single-repo clone needs the repo's shortname: pass --shortname <shortname>, 2-6 characters matching [a-z][a-z0-9]{1,5}, e.g. lym fabric clone --single-repo --shortname lx <project-url>"}
	}
	return facts.LayoutErr
}

// cloneShortnameStop returns the refusal of the supplied shortname against the recorded one.
func cloneShortnameStop(facts CloneFacts) error {
	if _, _, _, refusal := facts.shortname(); refusal != nil {
		return refusal
	}
	return nil
}

// cloneBeforeHubStop returns the stop of what is read before the hub is created.
// Of a stop of the hub and one of the probe, it returns the hub's for a clone given the code URL,
// and the probe's for a clone that derives it.
func cloneBeforeHubStop(facts CloneFacts) error {
	opts := facts.Options
	hubStop := func() error {
		if !facts.Read[FieldCloneHub] {
			return nil
		}
		switch {
		case facts.Name == "" && opts.WarpURL != "":
			return fmt.Errorf("could not derive repo name from the project repository's URL %s", opts.WarpURL)
		case facts.Name == "" && facts.OneRepository():
			return fmt.Errorf("could not derive repo name from the project repository's URL %s", opts.WeftURL)
		case facts.Name == "":
			return fmt.Errorf("could not derive repo name from the project repository's URL %s, which %s on the records repository's main branch records",
				facts.Binding, fabriclayout.WarpBindingFileName)
		case facts.HubErr != nil:
			return facts.HubErr
		case !opts.Reset && facts.HubStands:
			return ExistingHubRefusal(facts.Cwd, facts.HubPath, facts.MoveAside, opts, facts.HubCompleted, facts.HubWork)
		}
		if holders := facts.otherHubsNamed(opts.Shortname); len(holders) > 0 {
			return takenShortnameRefusal(opts.Shortname, holders)
		}
		return nil
	}
	probeStop := func() error {
		switch {
		case !facts.Read[FieldCloneProbe]:
			return nil
		case facts.ProbeErr != nil:
			return facts.ProbeErr
		case facts.BindingErr != nil:
			return facts.BindingErr
		}
		return cloneShortnameStop(facts)
	}

	if opts.WarpURL == "" {
		if err := probeStop(); err != nil {
			return err
		}
		if err := hubStop(); err != nil {
			return err
		}
		return facts.SubpathBeforeErr
	}
	if err := hubStop(); err != nil {
		return err
	}
	if err := probeStop(); err != nil {
		return err
	}
	// The guard applies on the bootstrap path alone, which only a clone given both URLs reaches.
	if facts.Read[FieldCloneProbe] && facts.WriteBinding && !facts.LooksLikeRecords && !opts.ForceBootstrap {
		return &Refusal{
			Reason: fmt.Sprintf("%s does not look like a records repository: it holds files, but none of LoomYard's records (no %s)",
				opts.WeftURL, facts.AnchorFile),
			WayForward: "way forward: give the records repository's URL first and the project repository's second, as in " +
				"`lym fabric clone --shortname <shortname> <records-url> <project-url>`; when the order is right, " +
				"as for a new records repository created with a README, add --force-bootstrap",
		}
	}
	return facts.SubpathBeforeErr
}

// cloneAfterHubStop returns the stop of what is read once the hub stands.
func cloneAfterHubStop(facts CloneFacts) error {
	switch {
	case !facts.Read[FieldCloneCode]:
		return nil
	case facts.UncheckedOutErr != nil:
		return facts.UncheckedOutErr
	case facts.CodeBranchErr != nil:
		return facts.CodeBranchErr
	}
	if facts.Read[FieldCloneBoardRecords] {
		switch {
		case facts.BoardRecordsErr != nil:
			return facts.BoardRecordsErr
		case facts.BindingErr != nil:
			return facts.BindingErr
		}
		if err := cloneShortnameStop(facts); err != nil {
			return err
		}
	}
	if !facts.Read[FieldCloneAnchor] {
		return nil
	}
	recordsBranch := fabriclayout.RecordsBranchName(facts.CodeBranch)
	switch {
	case facts.AnchorMarked && facts.RecordedAnchorErr != nil:
		return facts.RecordedAnchorErr
	case facts.AnchorMarked:
		if refusal := AdoptRecordedAnchor(facts.RecordedAnchor, "on "+recordsBranch, facts.Subpath, facts.SubpathExplicit); refusal != nil {
			return refusal
		}
	case facts.StaleAnchor:
		// The remedy names the marker on the prime's records branch, never a re-clone:
		// this comes from a clone, so another clone reproduces it.
		return fmt.Errorf(
			"found stale %s marker with no %s beside it at %s; in an existing hub, commit %s holding the old marker's content at the root of the records repository's branch %s "+
				"from the prime's records worktree and push it, remove %s from the %s worktree, commit and push that, then retry this clone",
			facts.StaleAnchorFile, facts.AnchorFile, fabriclayout.BoltDir(facts.HubPath),
			facts.AnchorFile, recordsBranch,
			facts.StaleAnchorFile, fabriclayout.BoltDirName)
	case !facts.SubpathIsDir:
		return fmt.Errorf("subpath %q does not exist as a directory in the cloned project repository", facts.Subpath)
	}
	return facts.PrimeErr
}

// CloneRule returns the next reads or actions of the clone on snapshot, or its refusal.
// The clone makes the hub, its stores, its board and its records,
// and it refuses its arguments before anything is fetched.
// A stop or a failed action once the hub stands lists the hub's teardown.
func CloneRule(snapshot Snapshot) Answer {
	facts := snapshot.Clone
	ran := len(snapshot.Outcomes)
	teardown := Answer{Actions: []Action{{Kind: ActionHubTeardown, Path: facts.HubPath, Owner: OwnedCreated, Dirt: DirtyNone}}}
	if slices.ContainsFunc(snapshot.Outcomes, func(outcome Outcome) bool { return outcome.Action.Kind == ActionHubTeardown }) {
		return Answer{}
	}
	if lastFailed(snapshot) {
		// A failed reset or create left no hub of this clone to remove.
		if kind := snapshot.Outcomes[ran-1].Action.Kind; kind == ActionHubReset || kind == ActionHubCreate {
			return Answer{}
		}
		return teardown
	}
	if stop := cloneStop(facts); stop != nil {
		if ran > 0 {
			return teardown
		}
		if refusal, ok := stop.(*Refusal); ok {
			return Answer{Refusal: refusal}
		}
		return Answer{}
	}

	ask := func(phase Phase, field Field) Answer { return Answer{Phase: phase, Read: []Field{field}} }
	if ran == 0 {
		if answer, asks := cloneAsksBeforeHub(facts); asks {
			return answer
		}
	}

	opts := facts.Options
	var made []Action
	if opts.Reset {
		made = append(made, Action{Kind: ActionHubReset, Path: facts.HubPath, Clone: &opts})
	}
	cloneCode := Action{Kind: ActionRepoClone, Store: StoreCode, Ref: facts.codeURL(), Path: facts.CodePath}
	if opts.WarpURL == "" && !facts.OneRepository() {
		cloneCode.Message = fmt.Sprintf("named in %s on the records repository's default branch", fabriclayout.WarpBindingFileName)
	}
	made = append(made, Action{Kind: ActionHubCreate, Path: facts.HubPath, Clone: &opts}, cloneCode)
	if ran < len(made) {
		return Answer{Actions: made[ran:]}
	}
	if !facts.Read[FieldCloneCode] {
		return ask(PhasePreLock, FieldCloneCode)
	}

	boardDir := fabriclayout.BoltDir(facts.HubPath)
	boardBranch := facts.CodeBranch
	records := Action{Kind: ActionRepoClone, Store: StoreRecords, Ref: opts.WeftURL, Path: facts.RecordsPath}
	if facts.OneRepository() {
		boardBranch = fabriclayout.OneRepositoryBoardBranch
		records = Action{Kind: ActionRecordsStoreInit, Ref: opts.WeftURL, Path: facts.RecordsPath, Origin: !opts.SingleRepo}
	}
	made = append(made,
		records,
		Action{Kind: ActionRecordsPrimary, Path: facts.RecordsPath, Ref: facts.CodeBranch, OneRepository: facts.OneRepository()},
		Action{Kind: ActionBoardWorktree, Path: boardDir, Ref: boardBranch, Paths: []string{facts.RecordsPath}},
		// The excludes come before the scratch directory, so the board never shows it as untracked.
		Action{Kind: ActionExcludeWrite, Path: boardDir},
		Action{Kind: ActionScratchDir, Path: fabriclayout.HubScratchDir(facts.HubPath)},
	)
	if ran < len(made) {
		return Answer{Actions: made[ran:]}
	}
	if facts.OneRepository() && !opts.SingleRepo && !facts.Read[FieldCloneBoardRecords] {
		return ask(PhasePreLock, FieldCloneBoardRecords)
	}
	if !facts.Read[FieldCloneAnchor] {
		return ask(PhasePreLock, FieldCloneAnchor)
	}

	if !facts.AnchorMarked {
		made = append(made, Action{Kind: ActionAnchorMarkerCommit, Path: facts.RecordsPath, Paths: []string{facts.Subpath}, Message: cloneAnchorSubject})
	}
	if url, write := facts.binding(); write {
		made = append(made, Action{Kind: ActionBindingWrite, Path: boardDir, Ref: url})
	}
	if shortname, write, _, _ := facts.shortname(); write {
		made = append(made, Action{Kind: ActionShortnameWrite, Path: boardDir, Ref: shortname})
	}
	if ran < len(made) {
		return Answer{Actions: made[ran:]}
	}
	if !facts.Read[FieldClonePrime] {
		return ask(PhasePreLock, FieldClonePrime)
	}
	return Answer{}
}

// cloneAsksBeforeHub returns the next read a clone makes before it creates anything, and whether one is left.
func cloneAsksBeforeHub(facts CloneFacts) (Answer, bool) {
	type step struct {
		field Field
		phase Phase
	}
	hub := step{FieldCloneHub, PhasePreLock}
	probe := step{FieldCloneProbe, PhaseOrigin}
	opts := facts.Options

	steps := []step{{FieldCloneArgs, PhasePreLock}}
	if opts.WarpURL == "" {
		steps = append(steps, step{FieldCloneLayout, PhaseOrigin})
	}
	switch {
	case opts.WarpURL != "":
		steps = append(steps, hub, probe)
	case facts.OneRepository():
		steps = append(steps, hub)
	default:
		steps = append(steps, probe, hub)
	}
	// Only a reset over a standing hub can lose one to a subpath the clone would refuse later.
	if opts.Reset && facts.SubpathExplicit && !opts.SingleRepo && facts.HubStands {
		steps = append(steps, step{FieldCloneSubpath, PhaseOrigin})
	}
	for _, next := range steps {
		if !facts.Read[next.field] {
			return Answer{Phase: next.phase, Read: []Field{next.field}}, true
		}
	}
	return Answer{}, false
}

// CloneOutcome is how a clone ends.
type CloneOutcome struct {
	// Err is the stop, refusal or kept read error that ended the clone, nil for none.
	Err error
	// Anchor is the hub's anchor, and WarpURL the code URL cloned.
	Anchor  string
	WarpURL string
	// BindingRecorded and ShortnameRecorded are set when the clone wrote the record.
	BindingRecorded   bool
	Shortname         string
	ShortnameRecorded bool
	// Warning is non-empty when the clone leaves something the operator must do.
	Warning string
	// Seeded marks a hub whose records origin does not hold yet.
	Seeded bool
	// PrimeRecordsBranch is the prime's records branch, and ObservedTip its tip on origin before the clone.
	PrimeRecordsBranch string
	ObservedTip        string
}

// CloneVerdict returns how the clone that ended on snapshot went, as far as its reads tell.
// The error of a failed action is the caller's to keep.
func CloneVerdict(snapshot Snapshot) CloneOutcome {
	facts := snapshot.Clone
	if stop := cloneStop(facts); stop != nil {
		return CloneOutcome{Err: stop}
	}
	shortname, writeShortname, warning, _ := facts.shortname()
	if holders := facts.otherHubsNamed(shortname); len(holders) > 0 {
		warning = sharedShortnameWarning(shortname, holders)
	}
	_, writeBinding := facts.binding()
	recordsBranch := fabriclayout.RecordsBranchName(facts.CodeBranch)
	return CloneOutcome{
		Anchor:             facts.anchor(),
		WarpURL:            facts.codeURL(),
		BindingRecorded:    writeBinding,
		Shortname:          shortname,
		ShortnameRecorded:  writeShortname,
		Warning:            warning,
		Seeded:             facts.Options.SingleRepo,
		PrimeRecordsBranch: recordsBranch,
		ObservedTip:        facts.OriginHeads[recordsBranch],
	}
}
