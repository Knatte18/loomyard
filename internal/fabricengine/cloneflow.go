// cloneflow.go drives the clone flow.
// It reads what the flow asks for and holds the runners of the kinds only a clone lists.

package fabricengine

import (
	"cmp"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/weftname"
)

// runClone clones as opts asks into cwd and returns the snapshot the flow ended on beside the result.
// A failed clone returns only the mutations in its result.
func runClone(cwd string, opts fabriclayout.CloneOptions) (snapshot fabriccore.Snapshot, res CloneResult, err error) {
	read := &cloneRead{facts: fabriccore.CloneFacts{
		Cwd:             filepath.Clean(cwd),
		Options:         opts,
		AnchorFile:      lymcwd.AnchorFileName,
		StaleAnchorFile: staleFabricAnchorName,
		Read:            map[fabriccore.Field]bool{},
	}}
	reader := read.reader()
	read.env = newRunEnv(nil, nil, nil, reader)
	defer func() { res.Mutations = read.env.rec.Snapshot() }()

	start := fabriccore.CloneRule(fabriccore.Snapshot{Clone: read.facts})
	snapshot, ruleErr := runRule(fabriccore.CloneRule, start, reader, nil, read.env, nil)
	if failed := cloneError(snapshot, ruleErr); failed != nil {
		return snapshot, CloneResult{}, failed
	}
	verdict := fabriccore.CloneVerdict(snapshot)
	regenerateAfterVerb(read.env.rec, read.prime, "clone")

	facts := read.facts
	boardDir := fabriclayout.BoltDir(facts.HubPath)
	res = CloneResult{
		HubPath:             facts.HubPath,
		Anchor:              verdict.Anchor,
		BoardDir:            boardDir,
		WeftBase:            filepath.Join(RecordsWorktree(read.prime), read.prime.AnchorRel),
		PrimeCwd:            filepath.Join(facts.CodePath, verdict.Anchor),
		WarpURL:             verdict.WarpURL,
		WarpBindingRecorded: verdict.BindingRecorded,
		Shortname:           verdict.Shortname,
		ShortnameRecorded:   verdict.ShortnameRecorded,
		Warning:             verdict.Warning,
	}
	if verdict.Seeded {
		res.seed = &cloneSeed{
			container:     facts.Cwd,
			hubPath:       facts.HubPath,
			hubTok:        read.env.tokens.path(facts.HubPath),
			recordsPath:   facts.RecordsPath,
			boardDir:      boardDir,
			recordsBranch: verdict.PrimeRecordsBranch,
			observedTip:   verdict.ObservedTip,
		}
	}
	return snapshot, res, nil
}

// cloneError returns the error of a clone that ended on snapshot, nil for a hub that was made.
// The cause is the first action that failed ahead of the teardown, else the stop the verdict names, else ruleErr.
// A teardown that could not remove the half-built hub names that hub beside the cause.
func cloneError(snapshot fabriccore.Snapshot, ruleErr error) error {
	failed, _ := fabriccore.FirstFailure(snapshot)
	if failed.Action.Kind == fabriccore.ActionHubTeardown {
		failed = fabriccore.Outcome{}
	}
	cause := cmp.Or(failed.Err, fabriccore.CloneVerdict(snapshot).Err)
	if last, ended := fabriccore.LastFailure(snapshot); ended && last.Action.Kind == fabriccore.ActionHubTeardown {
		return residualHubError(cause, last.Action.Path)
	}
	return cmp.Or(cause, ruleErr)
}

// cloneRead reads what the clone flow asks for.
type cloneRead struct {
	// facts are copied into the snapshot after every read and action list.
	facts fabriccore.CloneFacts
	// prime is the resolved prime at its anchor.
	prime *lymcwd.Location
	// env is what the clone's runners share; its mutation record is nil until the hub's name is known.
	env *runEnv
}

// reader returns the reader of the clone's fields.
// Each read keeps its error in the facts, and the facts are copied into the snapshot after every read.
// No read returns an error, so that a failure once the hub stands still reaches its teardown.
// The hub is not known before the clone makes it, so the reader reads no field of the hub itself.
func (s *cloneRead) reader() *snapshotReader {
	reader := newSnapshotReader("", nil)
	reads := map[fabriccore.Field]func(){
		fabriccore.FieldCloneArgs:         s.readArgs,
		fabriccore.FieldCloneLayout:       func() { s.readLayout(reader) },
		fabriccore.FieldCloneHub:          func() { s.readHub(reader) },
		fabriccore.FieldCloneProbe:        func() { s.readProbe(reader) },
		fabriccore.FieldCloneSubpath:      func() { s.readSubpath(reader) },
		fabriccore.FieldCloneCode:         func() { s.readCode(reader) },
		fabriccore.FieldCloneBoardRecords: func() { s.readBoardRecords(reader) },
		fabriccore.FieldCloneAnchor:       s.readAnchor,
		fabriccore.FieldClonePrime:        s.readPrime,
	}
	for field, read := range reads {
		reader.field(field, func(*fabriccore.Snapshot) error {
			read()
			s.facts.Read[field] = true
			return nil
		})
	}
	reader.publishing(func(snapshot *fabriccore.Snapshot) { snapshot.Clone = s.facts })
	return reader
}

// readArgs checks the directory the hub is created in and the requested subpath, before anything is fetched.
func (s *cloneRead) readArgs() {
	cwd := s.facts.Cwd
	// git started in a directory that is not there fails as if git itself were missing, so the directory is named here.
	info, statErr := os.Stat(cwd)
	s.facts.DirErr = fabriccore.CloneDirectoryRefusal(cwd, statErr, statErr == nil && info.IsDir())

	// A structurally impossible anchor is refused before teardown is the only way out.
	// An absolute or escaping subpath would pass the later existence probe in the cloned warp:
	// filepath.Join drops a leading separator, and ".." lands on a directory that always exists.
	s.facts.Subpath, s.facts.SubpathErr = lymcwd.ValidateAnchorRel(s.facts.Options.Subpath)
	s.facts.SubpathExplicit = strings.TrimSpace(s.facts.Options.Subpath) != ""
}

// readLayout reads origin's layout and the refusal it calls for, probing origin's root through reader.
func (s *cloneRead) readLayout(reader *snapshotReader) {
	layout, err := readOriginLayout(reader.repo(s.facts.Cwd), s.facts.Options.WeftURL)
	if err == nil {
		err = refuseOneURLClone(reader, s.facts.Cwd, layout, s.facts.Options)
	}
	s.facts.LayoutErr = err
	s.facts.OriginHoldsBoard = layout.BoardTip != ""
	s.facts.OriginHeads = layout.Heads
}

// readHub names the hub and reads what stands at its path.
// Under --reset, a clone given its code URL checks the target here,
// and a clone that derives it leaves the check to the reset itself.
// The standing hub's stores are read through reader.
func (s *cloneRead) readHub(reader *snapshotReader) {
	opts, cwd := s.facts.Options, s.facts.Cwd
	url := opts.WarpURL
	switch {
	case url != "":
	case s.facts.OneRepository():
		url = opts.WeftURL
	default:
		url = s.facts.Binding
	}
	name := fabriccore.DeriveWarpName(url)
	s.facts.Name = name
	if name == "" {
		return
	}
	hubPath := fabriclayout.HubPath(cwd, name)
	s.facts.HubPath = hubPath
	s.facts.CodePath = filepath.Join(hubPath, name)
	s.facts.RecordsPath = weftname.SiblingPath(hubPath, name)
	s.env.rec = NewMutations(hubPath)

	if opts.Reset {
		if opts.WarpURL != "" || s.facts.OneRepository() {
			_, s.facts.HubErr = checkResetTarget(reader, cwd, hubPath, opts)
		}
		_, err := os.Stat(hubPath)
		s.facts.HubStands = err == nil
		return
	}
	if _, err := os.Stat(hubPath); err != nil {
		return
	}
	s.facts.HubStands = true
	s.facts.HubCompleted, s.facts.HubWork, s.facts.HubErr = readStandingHub(reader, hubPath)
	if s.facts.HubErr == nil {
		s.facts.MoveAside = moveAsideWayForward(hubPath)
	}
}

// readStandingHub reads what the refusal of a clone into the existing hubPath rests on:
// whether the hub is whole, and for any other hub the work in it that origin lacks.
// A hub whose work cannot be read is itself the error, which names the move aside.
// The hub's stores are read through reader.
func readStandingHub(reader *snapshotReader, hubPath string) (completed bool, work fabriccore.HubWork, err error) {
	if hubCloneCompleted(reader, hubPath) {
		return true, fabriccore.HubWork{}, nil
	}
	work, err = hubWorkOriginLacks(reader, hubPath)
	if err != nil {
		return false, fabriccore.HubWork{}, fmt.Errorf("hub already exists at %s, and what it holds cannot be read: %w; way forward: %s", hubPath, err, moveAsideWayForward(hubPath))
	}
	return false, work, nil
}

// readProbe reads what the records candidate records, before any hub directory exists, through reader.
func (s *cloneRead) readProbe(reader *snapshotReader) {
	opts := s.facts.Options
	probe, err := probeWeftBinding(reader, s.facts.Cwd, opts.WeftURL)
	if err != nil {
		s.facts.ProbeErr = err
		return
	}
	s.facts.RecordedShortname, s.facts.ShortnameFound = probe.Shortname, probe.ShortnameFound
	s.facts.FreshBind = !probe.BindingFound && !probe.AnchorFound
	s.facts.LooksLikeRecords = probe.LooksLikeRecords
	s.facts.Binding, s.facts.WriteBinding, s.facts.BindingErr = resolveEffectiveWarpURL(probe.Binding, probe.BindingFound, opts.WarpURL)
	if s.facts.BindingErr != nil && opts.WarpURL == "" {
		// The resolver's message does not name the weft URL, so this error names it.
		s.facts.BindingErr = &sentinelError{
			sentinel: ErrNoWarpBinding,
			msg:      fmt.Sprintf("weft %s has no recorded warp binding; supply the warp URL explicitly: lym fabric clone <weft-url> <warp-url>", opts.WeftURL),
		}
	}
	s.validateShortname()
}

// validateShortname checks the supplied --shortname value against the grammar.
func (s *cloneRead) validateShortname() {
	if supplied := s.facts.Options.Shortname; supplied != "" {
		s.facts.ShortnameErr = agentname.ValidateShortname(supplied)
	}
}

// readSubpath checks the requested subpath against staged clones while the existing hub is still intact.
// The staged clones are read through reader.
func (s *cloneRead) readSubpath(reader *snapshotReader) {
	opts := s.facts.Options
	codeURL, namespace := s.facts.Binding, gitrepo.RefNamespace{}
	if s.facts.OneRepository() {
		codeURL, namespace = opts.WeftURL, oneRepositoryNamespace()
	}
	s.facts.SubpathBeforeErr = checkSubpathBeforeReset(reader, s.facts.Cwd, opts.WeftURL, codeURL, s.facts.Subpath, namespace)
}

// readCode reads what the code clone checked out.
// A seeded clone reads no board records, so its supplied shortname is checked here.
// The code clone is read through reader.
func (s *cloneRead) readCode(reader *snapshotReader) {
	codeURL := s.facts.Binding
	if s.facts.OneRepository() {
		codeURL = s.facts.Options.WeftURL
	}
	if s.facts.Options.SingleRepo {
		s.validateShortname()
	}
	code := reader.repo(s.facts.CodePath)
	if s.facts.UncheckedOutErr = refuseUncheckedOutWarpClone(code, s.facts.CodePath, codeURL); s.facts.UncheckedOutErr != nil {
		return
	}
	// The branch is read from the code clone, never the records one:
	// every new pair's records branch forks from the records branch of a code branch,
	// and the records remote's HEAD may name a default branch the code has none of.
	s.facts.CodeBranch, s.facts.CodeBranchErr = checkedOutBranch(code, s.facts.CodePath, "warp prime")
}

// readBoardRecords reads the records a joined hub's board holds, from the board origin's tip gave it.
// The records store is read through reader.
func (s *cloneRead) readBoardRecords(reader *snapshotReader) {
	opts := s.facts.Options
	warp, warpFound, shortname, shortnameFound, err := readJoinedBoardRecords(reader.repo(s.facts.RecordsPath), opts.WeftURL)
	if err != nil {
		s.facts.BoardRecordsErr = err
		return
	}
	s.facts.RecordedShortname, s.facts.ShortnameFound = shortname, shortnameFound
	s.facts.FreshBind = !warpFound
	s.facts.Binding, s.facts.WriteBinding, s.facts.BindingErr = resolveEffectiveWarpURL(warp, warpFound, opts.WeftURL)
	s.validateShortname()
}

// readAnchor reads the marker committed at the root of the prime's records worktree.
// Without one, it reads a superseded marker on the board and whether the requested subpath is a directory.
func (s *cloneRead) readAnchor() {
	data, err := os.ReadFile(filepath.Join(s.facts.RecordsPath, lymcwd.AnchorFileName))
	if err == nil {
		s.facts.AnchorMarked = true
		s.facts.RecordedAnchor, s.facts.RecordedAnchorErr = validatedRecordedAnchor(data, "on "+fabriclayout.RecordsBranchName(s.facts.CodeBranch))
		return
	}
	// A superseded marker records a real anchor.
	// Creating over it would silently resolve `_lym` to the wrong place for a subpath-anchored repo.
	_, staleErr := os.Stat(filepath.Join(fabriclayout.BoltDir(s.facts.HubPath), staleFabricAnchorName))
	s.facts.StaleAnchor = staleErr == nil
	info, statErr := os.Stat(filepath.Join(s.facts.CodePath, s.facts.Subpath))
	s.facts.SubpathIsDir = statErr == nil && info.IsDir()
}

// readPrime resolves the prime now that the marker is recorded, so its anchor is the hub's.
func (s *cloneRead) readPrime() {
	anchor := s.facts.Subpath
	if s.facts.AnchorMarked {
		anchor = s.facts.RecordedAnchor
	}
	primeCwd := filepath.Join(s.facts.CodePath, anchor)
	prime, err := lymcwd.Resolve(primeCwd)
	if err != nil {
		s.facts.PrimeErr = fmt.Errorf("resolve prime layout at %s: %w", primeCwd, err)
		return
	}
	s.prime = prime
}

// runHubCreate creates the hub directory at the action's Path exclusively and keeps the proof that it did.
// os.Mkdir's EEXIST is the collision guarantee:
// a create after a stat that found nothing would race a concurrent clone, which MkdirAll would accept silently.
// A hub that appeared during the origin probes is refused as one that stood before them.
// The refusal speaks in the words of the clone the request Clone spells.
func runHubCreate(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	opts := *action.Clone
	if _, err := os.Stat(action.Path); err == nil && !opts.Reset {
		completed, work, err := readStandingHub(env.reader, action.Path)
		if err != nil {
			return fabriccore.Produced{}, err
		}
		return fabriccore.Produced{}, fabriccore.ExistingHubRefusal(filepath.Dir(action.Path), action.Path, moveAsideWayForward(action.Path), opts, completed, work)
	}
	tok, err := createExclusiveDir(env.rec, action.Path)
	if err != nil {
		return fabriccore.Produced{}, err
	}
	env.tokens.keepPath(action.Path, tok)
	return fabriccore.Produced{}, nil
}

// runRepoClone clones the URL Ref of the action's store to its Path.
// A set Message names where a derived URL came from, so a failure is traceable to the record that produced it.
func runRepoClone(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if err := cloneRepo(env.reader, action.Ref, action.Path); err != nil {
		if action.Message != "" {
			return fabriccore.Produced{}, fmt.Errorf("clone %s %s (%s): %w", sideName(action.Store), action.Ref, action.Message, err)
		}
		return fabriccore.Produced{}, err
	}
	// The clone brings a worktree into being; one entry at the coarsest covering root covers the whole tree.
	env.rec.Append(fabriclayout.KindWorktreeCreated, action.Path, "")
	return fabriccore.Produced{}, nil
}

// runRecordsStoreInit makes the one-repository records store at the action's Path from the URL Ref.
// For a join under Origin it fetches the store from origin.
func runRecordsStoreInit(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if err := initRecordsStore(env.reader.repo(action.Path), action.Ref, action.Path, action.Origin); err != nil {
		return fabriccore.Produced{}, err
	}
	env.rec.Append(fabriclayout.KindWorktreeCreated, action.Path, "")
	return fabriccore.Produced{}, nil
}

// runRecordsPrimary puts the records store at the action's Path on the records branch of the code branch Ref.
// A store that shares one repository with the code also records that branch, which no checkout moves.
func runRecordsPrimary(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if err := suffixWeftPrimaryBranch(env.reader.repo(action.Path), action.Path, action.Ref); err != nil {
		return fabriccore.Produced{}, err
	}
	if !action.OneRepository {
		return fabriccore.Produced{}, nil
	}
	branch := fabriclayout.RecordsBranchName(action.Ref)
	if err := env.reader.repo(action.Path).SetConfig(fabriclayout.PrimeRecordsBranchKey, branch); err != nil {
		return fabriccore.Produced{}, fmt.Errorf("record the prime's records branch %s: %w", branch, err)
	}
	return fabriccore.Produced{}, nil
}

// runBoardWorktree materializes the board at the action's Path as a second worktree of the records store Paths[0].
// It adopts the branch Ref when the records store holds it, and otherwise creates a fresh orphan.
func runBoardWorktree(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if err := ensureBoardWorktree(env.reader.repo(action.Paths[0]), action.Paths[0], action.Ref, action.Path); err != nil {
		return fabriccore.Produced{}, err
	}
	env.rec.Append(fabriclayout.KindWorktreeCreated, action.Path, "")
	return fabriccore.Produced{}, nil
}

// runExcludeWrite seeds the exclude entries of the records artifacts in the worktree at the action's Path.
func runExcludeWrite(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if err := seedWeftArtifactExcludes(env.reader.repo(action.Path), action.Path); err != nil {
		return fabriccore.Produced{}, fmt.Errorf("seed weft artifact excludes in board worktree: %w", err)
	}
	return fabriccore.Produced{}, nil
}

// runScratchDir makes the hub's never-tracked directory at the action's Path.
func runScratchDir(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if err := os.MkdirAll(action.Path, 0o755); err != nil {
		return fabriccore.Produced{}, err
	}
	env.rec.Append(fabriclayout.KindDirCreated, action.Path, "")
	return fabriccore.Produced{}, nil
}

// runBindingWrite records the code URL Ref in the board at the action's Path.
func runBindingWrite(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if err := writeWarpBinding(action.Path, action.Ref); err != nil {
		return fabriccore.Produced{}, err
	}
	env.rec.Append(fabriclayout.KindFileWritten, filepath.Join(action.Path, fabriclayout.WarpBindingFileName), "")
	return fabriccore.Produced{}, nil
}

// runShortnameWrite records the shortname Ref in the board at the action's Path.
func runShortnameWrite(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if err := WriteShortname(action.Path, action.Ref); err != nil {
		return fabriccore.Produced{}, err
	}
	env.rec.Append(fabriclayout.KindFileWritten, filepath.Join(action.Path, fabriclayout.ShortnameFileName), "")
	return fabriccore.Produced{}, nil
}
