// cloneflow.go drives the clone flow: its reads, and the runners of the action kinds only a clone lists.

package fabricengine

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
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

// cloneRead reads what the clone flow asks for and holds what its runners share.
type cloneRead struct {
	// facts are copied into the snapshot after every read and action list.
	facts fabriccore.CloneFacts
	prime *lymcwd.Location
	// env is what the clone's runners share; its mutation record is nil until the hub's name is known.
	env *runEnv
}

// reader returns the reader of the clone's fields.
// Each read keeps its error in the facts and returns none,
// so that a failure once the hub stands still reaches its teardown.
func (s *cloneRead) reader() *snapshotReader {
	reader := newSnapshotReader()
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

// readArgs checks that the clone's working directory is a directory.
// It also validates the requested subpath and a supplied shortname.
func (s *cloneRead) readArgs() {
	cwd := s.facts.Cwd
	// git started in a directory that is not there fails as if git itself were missing, so the directory is named here.
	info, statErr := os.Stat(cwd)
	s.facts.DirErr = fabriccore.CloneDirectoryRefusal(cwd, statErr, statErr == nil && info.IsDir())

	// An absolute or escaping subpath would pass the later existence probe in the cloned warp:
	// filepath.Join drops a leading separator, and ".." lands on a directory that always exists.
	s.facts.Subpath, s.facts.SubpathErr = lymcwd.ValidateAnchorRel(s.facts.Options.Subpath)
	s.facts.SubpathExplicit = strings.TrimSpace(s.facts.Options.Subpath) != ""

	if supplied := s.facts.Options.Shortname; supplied != "" {
		s.facts.ShortnameErr = agentname.ValidateShortname(supplied)
	}
}

// readLayout reads the records origin's layout: whether it holds a board, its records branches,
// and whether it rules this clone out.
func (s *cloneRead) readLayout(reader *snapshotReader) {
	layout, err := readOriginLayout(reader.repo(s.facts.Cwd), s.facts.Options.WeftURL)
	if err == nil {
		err = refuseOneURLClone(reader, s.facts.Cwd, layout, s.facts.Options)
	}
	s.facts.LayoutErr = err
	s.facts.OriginHoldsBoard = layout.BoardTip != ""
	s.facts.OriginHeads = layout.Heads
}

// readHub names the hub and reads what stands at its path, and the shortnames of the machine's other hubs.
// Under --reset, a clone given its code URL checks the target here;
// a clone that derives it leaves the check to the reset.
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

	otherHubs, err := otherNamedHubs(cwd, hubPath, opts.MachineHubs)
	switch {
	case err == nil:
		s.facts.OtherHubs = otherHubs
	case opts.Shortname != "":
		s.facts.HubErr = err
		return
	default:
		// With no supplied shortname the other hubs can only add a warning.
		logger.Warn("fabricengine: clone: the other hubs are not listed, so their shortnames are not compared", "error", err)
	}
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

// otherNamedHubs returns the hubs at machineHubs and directly in container that have recorded a shortname.
// It leaves out the hub at hubPath, and lists a hub reached by several paths once.
func otherNamedHubs(container, hubPath string, machineHubs []string) ([]fabriccore.NamedHub, error) {
	entries, err := os.ReadDir(container)
	if err != nil {
		return nil, fmt.Errorf("list the hubs in %s: %w", container, err)
	}
	candidates := slices.Clone(machineHubs)
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), fabriclayout.HubSuffix) {
			candidates = append(candidates, filepath.Join(container, entry.Name()))
		}
	}

	var seen []os.FileInfo
	if own, err := os.Stat(hubPath); err == nil {
		seen = append(seen, own)
	}
	var hubs []fabriccore.NamedHub
	for _, path := range candidates {
		info, err := os.Stat(path)
		if err != nil || slices.ContainsFunc(seen, func(other os.FileInfo) bool { return os.SameFile(info, other) }) {
			continue
		}
		seen = append(seen, info)
		if shortname, found := ReadShortname(fabriclayout.BoltDir(path)); found {
			hubs = append(hubs, fabriccore.NamedHub{Path: path, Shortname: shortname})
		}
	}
	return hubs, nil
}

// readStandingHub reads whether the hub at hubPath is whole, and for any other hub the work in it that origin lacks.
func readStandingHub(reader *snapshotReader, hubPath string) (completed bool, work fabriccore.HubWork, err error) {
	if hubCloneCompleted(reader, hubPath) {
		return true, fabriccore.HubWork{}, nil
	}
	work, err = hubWorkOriginLacks(reader, hubPath)
	if err != nil {
		return false, fabriccore.HubWork{}, fmt.Errorf("hub already exists at %s, and what it holds cannot be read: %w; way forward: %s", hubPath, err, moveAsideWayForward(hubPath))
	}
	work.Unrecognized = !looksLikeHub(hubPath)
	return false, work, nil
}

// readProbe reads the binding, anchor and shortname evidence in the records origin's HEAD commit.
// It settles the code URL against the supplied one.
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
}

// readSubpath checks the requested subpath against staged clones while the existing hub is still intact.
func (s *cloneRead) readSubpath(reader *snapshotReader) {
	opts := s.facts.Options
	codeURL, namespace := s.facts.Binding, gitrepo.RefNamespace{}
	if s.facts.OneRepository() {
		codeURL, namespace = opts.WeftURL, oneRepositoryNamespace()
	}
	s.facts.SubpathBeforeErr = checkSubpathBeforeReset(reader, s.facts.Cwd, opts.WeftURL, codeURL, s.facts.Subpath, namespace)
}

// readCode reads what the code clone checked out.
func (s *cloneRead) readCode(reader *snapshotReader) {
	codeURL := s.facts.Binding
	if s.facts.OneRepository() {
		codeURL = s.facts.Options.WeftURL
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

// readBoardRecords reads the binding and shortname on the board the records store tracks.
// It settles the code URL against the weft URL.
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
}

// readAnchor reads the anchor the records clone marks.
// With no marker read, it reads whether a superseded marker stands in the board
// and whether the requested subpath is a directory in the code clone.
func (s *cloneRead) readAnchor() {
	data, err := os.ReadFile(filepath.Join(s.facts.RecordsPath, lymcwd.AnchorFileName))
	if err == nil {
		s.facts.AnchorMarked = true
		s.facts.RecordedAnchor, s.facts.RecordedAnchorErr = validatedRecordedAnchor(data, "on "+fabriclayout.RecordsBranchName(s.facts.CodeBranch))
		return
	}
	// A superseded marker records a real anchor; creating over it would resolve `_lym` to the wrong place.
	_, staleErr := os.Stat(filepath.Join(fabriclayout.BoltDir(s.facts.HubPath), staleFabricAnchorName))
	s.facts.StaleAnchor = staleErr == nil
	info, statErr := os.Stat(filepath.Join(s.facts.CodePath, s.facts.Subpath))
	s.facts.SubpathIsDir = statErr == nil && info.IsDir()
}

// readPrime resolves the prime's layout at the marked anchor, or at the requested subpath when none is marked.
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
// Never create it with os.MkdirAll, which would silently accept a concurrent clone's hub.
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
// A set Message names where a derived URL came from, and is added to a failure.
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
// With Origin set, it also fetches the store's records.
func runRecordsStoreInit(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if err := initRecordsStore(env.reader.repo(action.Path), action.Ref, action.Path, action.Origin); err != nil {
		return fabriccore.Produced{}, err
	}
	env.rec.Append(fabriclayout.KindWorktreeCreated, action.Path, "")
	return fabriccore.Produced{}, nil
}

// runRecordsPrimary checks the records store at the action's Path out onto the records branch of the code branch Ref.
// With OneRepository set, it also records that branch in the store.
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

// runBoardWorktree makes the board worktree at the action's Path, on the branch Ref of the records store Paths[0].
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

// runBindingWrite records the code URL Ref in the board at the action's Path, uncommitted.
func runBindingWrite(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if err := WriteHubRepoURL(action.Path, action.Ref); err != nil {
		return fabriccore.Produced{}, err
	}
	env.rec.Append(fabriclayout.KindFileWritten, filepath.Join(action.Path, fabriclayout.WarpBindingFileName), "")
	return fabriccore.Produced{}, nil
}

// runShortnameWrite records the shortname Ref in the board at the action's Path, uncommitted.
func runShortnameWrite(env *runEnv, action fabriccore.Action) (fabriccore.Produced, error) {
	if err := WriteShortname(action.Path, action.Ref); err != nil {
		return fabriccore.Produced{}, err
	}
	env.rec.Append(fabriclayout.KindFileWritten, filepath.Join(action.Path, fabriclayout.ShortnameFileName), "")
	return fabriccore.Produced{}, nil
}

// seedPushCause wraps the failure of one seed push with the way forward its kind calls for.
// what names the pushed ref in the message, and board is true for the board push.
// A refused board push cannot be the host's refusal, since origin took the records branch beside it,
// so it is blamed on origin's own hooks or rules.
func seedPushCause(what string, board bool, cause error) error {
	switch {
	case board && gitrepo.IsPermanentRemoteRejection(cause):
		boardRef := oneRepositoryNamespace().Branch(fabriclayout.OneRepositoryBoardBranch)
		return fmt.Errorf("origin took the records branch, but its hooks or rules declined the board ref %s: %w; "+
			"way forward: fix or lift the rule that declines %s, then run the same clone again", boardRef, cause, boardRef)
	case gitrepo.IsPermanentRemoteRejection(cause):
		return fmt.Errorf("origin refused the seed push of the %s: %w; way forward: use a host that accepts refs outside refs/heads/ and refs/tags/, "+
			"or make a two-repository hub with `lym fabric clone <records-url> <code-url>`", what, cause)
	case errors.Is(cause, gitrepo.ErrPushAuthRefused):
		return fmt.Errorf("origin refused the seed push of the %s for want of authentication or permission: %w; "+
			"way forward: give this machine's git credentials push access to origin, then run the same clone again", what, cause)
	case board && errors.Is(cause, gitrepo.ErrLeaseRejected):
		return fmt.Errorf("origin now holds another hub's board, so the seed push of the %s lost its lease: %w; "+
			"way forward: run `lym fabric clone <url>` to join that hub, or use another origin to seed a separate one", what, cause)
	default:
		return fmt.Errorf("the seed push of the %s failed: %w; way forward: run the same clone again", what, cause)
	}
}
