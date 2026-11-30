// cloneflow.go drives the clone flow: it reads what the flow asks for and runs each of its actions.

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
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/weftname"
)

// runClone clones as opts asks into cwd and returns the snapshot the flow ended on beside the result.
// A failed clone returns only the mutations in its result.
func runClone(cwd string, opts fabriclayout.CloneOptions) (snapshot fabriccore.Snapshot, res CloneResult, err error) {
	steps := &cloneSteps{facts: fabriccore.CloneFacts{
		Cwd:             filepath.Clean(cwd),
		Options:         opts,
		AnchorFile:      lymcwd.AnchorFileName,
		StaleAnchorFile: staleFabricAnchorName,
		Read:            map[fabriccore.Field]bool{},
	}}
	defer func() { res.Mutations = steps.rec.Snapshot() }()

	start := fabriccore.CloneRule(fabriccore.Snapshot{Clone: steps.facts})
	snapshot, ruleErr := runRule(fabriccore.CloneRule, start, steps.read, nil, steps.runners(), nil)
	verdict := fabriccore.CloneVerdict(snapshot)
	// The teardown's error holds what ended the clone, and names a hub it could not remove.
	if failed := cmp.Or(steps.teardownErr, steps.failure, verdict.Err, ruleErr); failed != nil {
		return snapshot, CloneResult{}, failed
	}
	regenerateAfterVerb(steps.rec, steps.prime, "clone")

	facts := steps.facts
	boardDir := fabriclayout.BoltDir(facts.HubPath)
	res = CloneResult{
		HubPath:             facts.HubPath,
		Anchor:              verdict.Anchor,
		BoardDir:            boardDir,
		WeftBase:            filepath.Join(RecordsWorktree(steps.prime), steps.prime.AnchorRel),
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
			hubTok:        steps.hubTok,
			recordsPath:   facts.RecordsPath,
			boardDir:      boardDir,
			recordsBranch: verdict.PrimeRecordsBranch,
			observedTip:   verdict.ObservedTip,
		}
	}
	return snapshot, res, nil
}

// cloneSteps reads what the clone flow asks for and runs its actions.
type cloneSteps struct {
	// rec is nil until the hub's name is known.
	rec *Mutations
	// facts are copied into the snapshot after every read and action list.
	facts fabriccore.CloneFacts
	// hubTok proves this clone created the hub.
	hubTok createdToken
	// prime is the resolved prime at its anchor.
	prime *lymcwd.Location
	// failure is the error of the first action that failed, the teardown aside.
	failure error
	// teardownErr is what the teardown of a half-built hub left the clone to return, nil when none ran.
	teardownErr error
}

// read reads the named fields, keeping each read's error in the facts, and copies the facts into the snapshot.
// It returns no error of a read, so that a failure once the hub stands still reaches its teardown.
func (s *cloneSteps) read(_ fabriccore.Phase, fields []fabriccore.Field, snapshot *fabriccore.Snapshot) error {
	for _, field := range fields {
		switch field {
		case fabriccore.FieldCloneArgs:
			s.readArgs()
		case fabriccore.FieldCloneLayout:
			s.readLayout()
		case fabriccore.FieldCloneHub:
			s.readHub()
		case fabriccore.FieldCloneProbe:
			s.readProbe()
		case fabriccore.FieldCloneSubpath:
			s.readSubpath()
		case fabriccore.FieldCloneCode:
			s.readCode()
		case fabriccore.FieldCloneBoardRecords:
			s.readBoardRecords()
		case fabriccore.FieldCloneAnchor:
			s.readAnchor()
		case fabriccore.FieldClonePrime:
			s.readPrime()
		default:
			return fmt.Errorf("fabricengine: a clone read has no field %q", field)
		}
		s.facts.Read[field] = true
	}
	snapshot.Clone = s.facts
	return nil
}

// readArgs checks the directory the hub is created in and the requested subpath, before anything is fetched.
func (s *cloneSteps) readArgs() {
	cwd := s.facts.Cwd
	// git started in a directory that is not there fails as if git itself were missing, so the directory is named here.
	if info, err := os.Stat(cwd); err != nil {
		s.facts.DirErr = fmt.Errorf("the directory the hub is created in cannot be read: %w; way forward: create it, or pass --into an existing directory", err)
	} else if !info.IsDir() {
		s.facts.DirErr = fmt.Errorf("%s, where the hub is created, is not a directory; way forward: pass --into an existing directory", cwd)
	}

	// A structurally impossible anchor is refused before teardown is the only way out.
	// An absolute or escaping subpath would pass the later existence probe in the cloned warp:
	// filepath.Join drops a leading separator, and ".." lands on a directory that always exists.
	s.facts.Subpath, s.facts.SubpathErr = lymcwd.ValidateAnchorRel(s.facts.Options.Subpath)
	s.facts.SubpathExplicit = strings.TrimSpace(s.facts.Options.Subpath) != ""
}

// readLayout reads origin's layout and the refusal it calls for.
func (s *cloneSteps) readLayout() {
	layout, err := readOriginLayout(s.facts.Cwd, s.facts.Options.WeftURL)
	if err == nil {
		err = refuseOneURLClone(s.facts.Cwd, layout, s.facts.Options)
	}
	s.facts.LayoutErr = err
	s.facts.OriginHoldsBoard = layout.boardTip != ""
	s.facts.OriginHeads = layout.heads
}

// readHub names the hub and reads what stands at its path.
// Under --reset, a clone given its code URL checks the target here,
// and a clone that derives it leaves the check to the reset itself.
func (s *cloneSteps) readHub() {
	opts, cwd := s.facts.Options, s.facts.Cwd
	url := opts.WarpURL
	switch {
	case url != "":
	case s.facts.OneRepository():
		url = opts.WeftURL
	default:
		url = s.facts.Binding
	}
	name := DeriveWarpName(url)
	s.facts.Name = name
	if name == "" {
		return
	}
	hubPath := fabriclayout.HubPath(cwd, name)
	s.facts.HubPath = hubPath
	s.facts.CodePath = filepath.Join(hubPath, name)
	s.facts.RecordsPath = weftname.SiblingPath(hubPath, name)
	s.rec = NewMutations(hubPath)

	if opts.Reset {
		if opts.WarpURL != "" || s.facts.OneRepository() {
			_, s.facts.HubErr = checkResetTarget(cwd, hubPath, opts)
		}
		_, err := os.Stat(hubPath)
		s.facts.HubStands = err == nil
		return
	}
	if _, err := os.Stat(hubPath); err != nil {
		return
	}
	s.facts.HubStands = true
	s.facts.HubCompleted, s.facts.HubWork, s.facts.HubErr = readStandingHub(hubPath)
	if s.facts.HubErr == nil {
		s.facts.MoveAside = moveAsideWayForward(hubPath)
	}
}

// readStandingHub reads what the refusal of a clone into the existing hubPath rests on:
// whether the hub is whole, and for any other hub the work in it that origin lacks.
// A hub whose work cannot be read is itself the error, which names the move aside.
func readStandingHub(hubPath string) (completed bool, work fabriccore.HubWork, err error) {
	if hubCloneCompleted(hubPath) {
		return true, fabriccore.HubWork{}, nil
	}
	work, err = hubWorkOriginLacks(hubPath)
	if err != nil {
		return false, fabriccore.HubWork{}, fmt.Errorf("hub already exists at %s, and what it holds cannot be read: %w; way forward: %s", hubPath, err, moveAsideWayForward(hubPath))
	}
	return false, work, nil
}

// readProbe reads what the records candidate records, before any hub directory exists.
func (s *cloneSteps) readProbe() {
	opts := s.facts.Options
	probe, err := probeWeftBinding(s.facts.Cwd, opts.WeftURL)
	if err != nil {
		s.facts.ProbeErr = err
		return
	}
	s.facts.RecordedShortname, s.facts.ShortnameFound = probe.RecordedShortname, probe.ShortnameFound
	s.facts.FreshBind = probe.freshBind()
	s.facts.LooksLikeRecords = probe.WeftLooksLikeWeft
	s.facts.Binding, s.facts.WriteBinding, s.facts.BindingErr = resolveEffectiveWarpURL(probe.RecordedWarpURL, probe.Found, opts.WarpURL)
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
func (s *cloneSteps) validateShortname() {
	if supplied := s.facts.Options.Shortname; supplied != "" {
		s.facts.ShortnameErr = agentname.ValidateShortname(supplied)
	}
}

// readSubpath checks the requested subpath against staged clones while the existing hub is still intact.
func (s *cloneSteps) readSubpath() {
	opts := s.facts.Options
	codeURL, namespace := s.facts.Binding, gitrepo.RefNamespace{}
	if s.facts.OneRepository() {
		codeURL, namespace = opts.WeftURL, oneRepositoryNamespace()
	}
	s.facts.SubpathBeforeErr = checkSubpathBeforeReset(s.facts.Cwd, opts.WeftURL, codeURL, s.facts.Subpath, namespace)
}

// readCode reads what the code clone checked out.
// A seeded clone reads no board records, so its supplied shortname is checked here.
func (s *cloneSteps) readCode() {
	codeURL := s.facts.Binding
	if s.facts.OneRepository() {
		codeURL = s.facts.Options.WeftURL
	}
	if s.facts.Options.SingleRepo {
		s.validateShortname()
	}
	if s.facts.UncheckedOutErr = refuseUncheckedOutWarpClone(s.facts.CodePath, codeURL); s.facts.UncheckedOutErr != nil {
		return
	}
	// The branch is read from the code clone, never the records one:
	// every new pair's records branch forks from the records branch of a code branch,
	// and the records remote's HEAD may name a default branch the code has none of.
	s.facts.CodeBranch, s.facts.CodeBranchErr = checkedOutBranch(s.facts.CodePath, "warp prime")
}

// readBoardRecords reads the records a joined hub's board holds, from the board origin's tip gave it.
func (s *cloneSteps) readBoardRecords() {
	opts := s.facts.Options
	warp, warpFound, shortname, shortnameFound, err := readJoinedBoardRecords(s.facts.RecordsPath, opts.WeftURL)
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
func (s *cloneSteps) readAnchor() {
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
func (s *cloneSteps) readPrime() {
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

// runners returns the runner of every action kind a clone lists.
// Every runner but the teardown's keeps the first failure.
func (s *cloneSteps) runners() map[fabriccore.ActionKind]actionRunner {
	runners := map[fabriccore.ActionKind]actionRunner{
		fabriccore.ActionHubReset: func(action fabriccore.Action) error {
			return resetHub(s.rec, s.facts.Cwd, action.Path, s.facts.Options)
		},
		fabriccore.ActionHubCreate:        s.createHub,
		fabriccore.ActionRepoClone:        s.cloneStore,
		fabriccore.ActionHookInstall:      s.installHook,
		fabriccore.ActionRecordsStoreInit: s.initRecords,
		fabriccore.ActionRecordsPrimary:   s.checkOutRecordsPrimary,
		fabriccore.ActionBoardWorktree:    s.addBoardWorktree,
		fabriccore.ActionExcludeWrite: func(action fabriccore.Action) error {
			if err := seedWeftArtifactExcludes(action.Path); err != nil {
				return fmt.Errorf("seed weft artifact excludes in board worktree: %w", err)
			}
			return nil
		},
		fabriccore.ActionScratchDir: func(action fabriccore.Action) error {
			if err := os.MkdirAll(action.Path, 0o755); err != nil {
				return err
			}
			s.rec.Append(fabriclayout.KindDirCreated, action.Path, "")
			return nil
		},
		fabriccore.ActionAnchorMarkerCommit: func(action fabriccore.Action) error {
			_, err := commitAnchorMarker(s.rec, action.Path, action.Paths[0], action.Message)
			return err
		},
		fabriccore.ActionBindingWrite: func(action fabriccore.Action) error {
			if err := writeWarpBinding(action.Path, action.Ref); err != nil {
				return err
			}
			s.rec.Append(fabriclayout.KindFileWritten, filepath.Join(action.Path, fabriclayout.WarpBindingFileName), "")
			return nil
		},
		fabriccore.ActionShortnameWrite: func(action fabriccore.Action) error {
			if err := WriteShortname(action.Path, action.Ref); err != nil {
				return err
			}
			s.rec.Append(fabriclayout.KindFileWritten, filepath.Join(action.Path, fabriclayout.ShortnameFileName), "")
			return nil
		},
	}
	for kind, run := range runners {
		runners[kind] = func(action fabriccore.Action) error {
			err := run(action)
			if err != nil && s.failure == nil {
				s.failure = err
			}
			return err
		}
	}
	runners[fabriccore.ActionHubTeardown] = s.tearDown
	return runners
}

// createHub creates the hub directory exclusively: os.Mkdir's EEXIST is the collision guarantee.
// A create after a stat that found nothing would race a concurrent clone, which MkdirAll would accept silently.
// The token it keeps lets a teardown prove that it removes a directory this clone created.
// A hub that appeared during the origin probes is refused as one that stood before them.
func (s *cloneSteps) createHub(action fabriccore.Action) error {
	opts := s.facts.Options
	if _, err := os.Stat(action.Path); err == nil && !opts.Reset {
		completed, work, err := readStandingHub(action.Path)
		if err != nil {
			return err
		}
		return fabriccore.ExistingHubRefusal(s.facts.Cwd, action.Path, moveAsideWayForward(action.Path), cloneArgs(opts), completed, work)
	}
	tok, err := createExclusiveDir(s.rec, action.Path)
	s.hubTok = tok
	return err
}

// cloneStore clones one store into the hub.
func (s *cloneSteps) cloneStore(action fabriccore.Action) error {
	if err := cloneRepo(action.Ref, action.Path); err != nil {
		if action.Store == fabriccore.StoreCode && s.facts.Options.WarpURL == "" && !s.facts.OneRepository() {
			// The derive path names its source, so a failure here is traceable to the binding that produced the URL.
			return fmt.Errorf("clone warp %s (from the %s binding on weft:main): %w", action.Ref, fabriclayout.WarpBindingFileName, err)
		}
		return err
	}
	// The clone brings a worktree into being; one entry at the coarsest covering root covers the whole tree.
	s.rec.Append(fabriclayout.KindWorktreeCreated, action.Path, "")
	return nil
}

// installHook installs the post-checkout hook, which warns of drift on every later checkout in the code store.
// A failure is logged and does not fail the clone, since the hook serves usability, not correctness.
func (s *cloneSteps) installHook(fabriccore.Action) error {
	// The install reads one field, WorktreePath(), so it needs a path, not a resolution.
	// The exclusive create leaves no marker yet, so the Location answers "." for its anchor.
	location, err := lymcwd.NamedWorktree(s.facts.HubPath, s.facts.Name)
	if err == nil {
		err = InstallPostCheckoutHook(location)
	}
	if err != nil {
		logger.Warn("fabricengine: post-checkout hook install failed (non-fatal)", "verb", "clone", "hub", s.facts.HubPath, "error", err)
	}
	return nil
}

// initRecords makes the records store of a one-repository hub, fetching it for a join.
func (s *cloneSteps) initRecords(action fabriccore.Action) error {
	if err := initRecordsStore(action.Ref, action.Path, !s.facts.Options.SingleRepo); err != nil {
		return err
	}
	s.rec.Append(fabriclayout.KindWorktreeCreated, action.Path, "")
	return nil
}

// checkOutRecordsPrimary puts the records primary on its records branch.
// A one-repository hub also records that branch, which no checkout moves.
func (s *cloneSteps) checkOutRecordsPrimary(action fabriccore.Action) error {
	if err := suffixWeftPrimaryBranch(action.Path, action.Ref); err != nil {
		return err
	}
	if !s.facts.OneRepository() {
		return nil
	}
	branch := fabriclayout.RecordsBranchName(action.Ref)
	if _, err := gitexec.Run([]string{"config", fabriclayout.PrimeRecordsBranchKey, branch}, action.Path); err != nil {
		return fmt.Errorf("record the prime's records branch %s: %w", branch, err)
	}
	return nil
}

// addBoardWorktree materializes the board as a second worktree of the records store.
// It adopts the branch when the records clone holds it, and otherwise creates a fresh orphan.
func (s *cloneSteps) addBoardWorktree(action fabriccore.Action) error {
	if err := ensureBoardWorktree(s.facts.RecordsPath, action.Ref, action.Path); err != nil {
		return err
	}
	s.rec.Append(fabriclayout.KindWorktreeCreated, action.Path, "")
	return nil
}

// tearDown removes the half-built hub on the token its creation minted.
// It fails only when the hub could not be removed.
func (s *cloneSteps) tearDown(action fabriccore.Action) error {
	cause := s.failure
	if cause == nil {
		cause = fabriccore.CloneVerdict(fabriccore.Snapshot{Clone: s.facts}).Err
	}
	s.teardownErr = teardownHub(s.rec, s.facts.Cwd, action.Path, s.hubTok, cause)
	if s.teardownErr != cause {
		return s.teardownErr
	}
	return nil
}
