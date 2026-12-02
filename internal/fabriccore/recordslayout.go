// recordslayout.go holds the rules of the one-repository layout and of the probes a clone makes before any hub exists.

package fabriccore

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

const (
	recordsHeadsPrefix = fabriclayout.RecordsNamespaceRoot + fabriclayout.RecordsNamespaceHeads
	recordsTagsPrefix  = fabriclayout.RecordsNamespaceRoot + fabriclayout.RecordsNamespaceTags
)

// RecordsNamespaceOf answers the records namespace a store's origin fetch refspecs name, as its heads and tags prefixes.
// found is true when the source of one refspec starts under the namespace's branches.
// Both prefixes are empty otherwise.
func RecordsNamespaceOf(refspecs []string) (heads, tags string, found bool) {
	for _, refspec := range refspecs {
		source, _, _ := strings.Cut(strings.TrimPrefix(refspec, "+"), ":")
		if strings.HasPrefix(source, recordsHeadsPrefix) {
			return recordsHeadsPrefix, recordsTagsPrefix, true
		}
	}
	return "", "", false
}

// ConfigSetting is one config setting: its key, lower-cased as git prints it, and its value.
type ConfigSetting struct {
	Key   string
	Value string
}

// RecordsStoreClaim names the setting that marks a repository as a one-repository records store.
// settings are the repository's config settings, and pushKey is the config key of origin's push refspecs.
// A non-empty prime's records branch key marks the store, and so does a push refspec into the records namespace.
// A branch whose merge setting names a ref under that namespace marks it too.
// It returns empty when no setting does.
func RecordsStoreClaim(settings []ConfigSetting, pushKey string) string {
	for _, setting := range settings {
		name, value := setting.Key, strings.TrimSpace(setting.Value)
		switch {
		case name == strings.ToLower(fabriclayout.PrimeRecordsBranchKey) && value != "":
			return fmt.Sprintf("%s %s", fabriclayout.PrimeRecordsBranchKey, value)
		case name == pushKey && strings.Contains(value, fabriclayout.RecordsNamespaceRoot):
			return fmt.Sprintf("the push refspec %s", value)
		case strings.HasPrefix(name, "branch.") && strings.HasSuffix(name, ".merge") && strings.HasPrefix(value, fabriclayout.RecordsNamespaceRoot):
			return fmt.Sprintf("the upstream setting %s %s", name, value)
		}
	}
	return ""
}

// RecordsLayoutMessage words the error of a records store whose origin layout cannot be read.
// dir is the store, claim the setting that marks it a records store and remote the name of its origin remote.
// originMissing words the store that has no such remote, and otherwise the store whose fetch refspecs lack the namespace.
func RecordsLayoutMessage(dir, claim, remote string, originMissing bool) string {
	restoreFetch := fmt.Sprintf("`git -C %s config --replace-all remote.%s.fetch '+%s*:refs/remotes/%s/*'` and `git -C %s config --add remote.%s.fetch '+%s*:refs/tags/*'`",
		dir, remote, recordsHeadsPrefix, remote, dir, remote, recordsTagsPrefix)
	if originMissing {
		return fmt.Sprintf("fabricengine: the repository at %s holds %s, so it is a one-repository records store, but it has no %s remote; "+
			"way forward: add it with `git -C %s remote add --no-tags %s <code-url>`, restore its fetch refspecs with %s, "+
			"and its push refspecs `refs/heads/*:%s*` and `refs/tags/*:%s*`",
			dir, claim, remote, dir, remote, restoreFetch, recordsHeadsPrefix, recordsTagsPrefix)
	}
	return fmt.Sprintf("fabricengine: the repository at %s holds %s, so it is a one-repository records store, "+
		"but no %s fetch refspec maps %s; way forward: restore its fetch refspecs with %s",
		dir, claim, remote, recordsHeadsPrefix, restoreFetch)
}

// OriginLayout is what a one-URL clone reads from origin before it creates anything.
type OriginLayout struct {
	// DefaultBranch is the branch origin's HEAD names, empty when origin reports none.
	DefaultBranch string
	// BoardTip is the tip of the board's branch under the records namespace, empty when origin holds none.
	BoardTip string
	// Heads maps each branch under the records namespace, by its local name, to its tip.
	Heads map[string]string
	// LegacyBolt reports whether origin holds the board branch of the earlier one-repository layout.
	LegacyBolt bool
	// LegacyBranch names that board branch, whether or not origin holds it.
	LegacyBranch string
	// AnchorFile and LymDir name what the code branches of the earlier layout track.
	// A refusal words them, and the parse leaves both empty.
	AnchorFile string
	LymDir     string
}

// OriginLayoutOf builds the layout origin advertises.
// headTarget is the full ref origin's HEAD names, empty when origin reports none.
// advertised maps each full ref name origin lists to its tip.
// legacyRef is the full ref of the earlier layout's board branch.
// A ref outside the namespace's branches is left out, and no advertised ref reads as an empty layout.
func OriginLayoutOf(headTarget string, advertised map[string]string, legacyRef string) OriginLayout {
	layout := OriginLayout{Heads: map[string]string{}, LegacyBranch: strings.TrimPrefix(legacyRef, "refs/heads/")}
	layout.DefaultBranch, _ = strings.CutPrefix(headTarget, "refs/heads/")
	for ref, sha := range advertised {
		if ref == legacyRef {
			layout.LegacyBolt = true
			continue
		}
		if name, isBranch := strings.CutPrefix(ref, recordsHeadsPrefix); isBranch {
			layout.Heads[name] = sha
		}
	}
	layout.BoardTip = layout.Heads[fabriclayout.OneRepositoryBoardBranch]
	return layout
}

// CodeRootProbe is what the root of the code origin's default branch holds.
type CodeRootProbe struct {
	// BindingFound marks the record of a records repository.
	BindingFound bool
	// RecordsFound marks the anchor marker or the tracked lym directory of the earlier layout.
	RecordsFound bool
}

// OneURLCloneRefusal decides whether origin's layout rules out a one-URL clone, each refusal naming its way forward.
// An empty refusal with needProbe false lets the clone go on.
// A board branch of the earlier one-repository layout is refused with or without opts.SingleRepo.
// Without opts.SingleRepo it refuses an origin that holds records branches and no board:
// a seed that stopped before its board landed leaves that, and the way forward is the seed.
// With opts.SingleRepo it refuses an origin that already holds a board.
// It then asks for the code origin's root with needProbe while probe is nil.
// A probed root refuses a records repository, and a default branch that tracks the earlier layout.
func OneURLCloneRefusal(layout OriginLayout, opts fabriclayout.CloneOptions, probe *CodeRootProbe) (refusal string, needProbe bool) {
	legacyRefusal := fmt.Sprintf("%s holds the branch %s, the layout of an earlier one-repository hub; "+
		"way forward: delete %s on origin and remove %s and %s from the code branches, then clone again",
		opts.WeftURL, layout.LegacyBranch, layout.LegacyBranch, layout.AnchorFile, layout.LymDir)
	switch {
	case layout.LegacyBolt:
		return legacyRefusal, false
	case !opts.SingleRepo:
		if len(layout.Heads) > 0 && layout.BoardTip == "" {
			return fmt.Sprintf("%s holds records under %s and no board, so a one-repository seed stopped before its board landed; "+
				"way forward: run `lym fabric clone --single-repo --shortname <shortname> %s` to seed it",
				opts.WeftURL, fabriclayout.RecordsNamespaceRoot, opts.WeftURL), false
		}
		return "", false
	case layout.BoardTip != "":
		return fmt.Sprintf("%s already holds a one-repository hub's board under %s; way forward: run the same clone without --single-repo to join it",
			opts.WeftURL, fabriclayout.RecordsNamespaceRoot), false
	case probe == nil:
		return "", true
	case probe.BindingFound:
		return fmt.Sprintf("%s holds %s on its default branch %s, so it is a records repository; "+
			"way forward: make a two-repository hub with `lym fabric clone <records-url> <code-url>`",
			opts.WeftURL, fabriclayout.WarpBindingFileName, layout.DefaultBranch), false
	case probe.RecordsFound:
		return legacyRefusal, false
	}
	return "", false
}

const (
	// FieldProbeUnborn is whether the candidate's HEAD has no commits.
	FieldProbeUnborn Field = "probe_unborn"
	// FieldProbeShortname is the shortname recorded at the candidate's HEAD.
	FieldProbeShortname Field = "probe_shortname"
	// FieldProbeAnchor is whether the candidate's HEAD holds the anchor marker.
	FieldProbeAnchor Field = "probe_anchor"
	// FieldProbeMainAnchor is whether the candidate's main weft branch holds the anchor marker.
	FieldProbeMainAnchor Field = "probe_main_anchor"
	// FieldProbeBinding is the warp binding recorded at the candidate's HEAD.
	FieldProbeBinding Field = "probe_binding"
	// FieldProbeSuperseded is whether the candidate's HEAD holds the superseded anchor marker.
	FieldProbeSuperseded Field = "probe_superseded"
)

// WeftProbeFacts is what a throwaway clone of the records candidate shows, and what is judged from it.
type WeftProbeFacts struct {
	UnbornRead bool
	Unborn     bool

	ShortnameRead bool
	// Shortname is the recorded shortname, and ShortnameFound whether its value is usable.
	Shortname      string
	ShortnameFound bool

	AnchorRead   bool
	AnchorAtHead bool

	MainAnchorRead bool
	AnchorOnMain   bool

	BindingRead bool
	// Binding is the recorded warp URL, empty when none is recorded.
	Binding string

	SupersededRead bool
	Superseded     bool

	// BindingFound, LooksLikeRecords and AnchorFound are the judgment, set on a verdict alone.
	BindingFound     bool
	LooksLikeRecords bool
	AnchorFound      bool
}

// WeftProbeVerdict judges whether the probed candidate records a warp binding or looks like a records repository.
// A non-empty next names the fact to read before it is asked again, and verdict then holds no judgment.
// An unborn candidate looks like a records repository, as an empty one does.
// A binding that is not blank is found.
// Without one, a marker makes the candidate look like a records repository and counts as its anchor.
// That marker is the anchor marker at HEAD or on the main weft branch, or else the superseded marker.
func WeftProbeVerdict(facts WeftProbeFacts) (verdict WeftProbeFacts, next Field) {
	switch {
	case !facts.UnbornRead:
		return facts, FieldProbeUnborn
	case facts.Unborn:
		facts.LooksLikeRecords = true
		return facts, ""
	case !facts.ShortnameRead:
		return facts, FieldProbeShortname
	case !facts.AnchorRead:
		return facts, FieldProbeAnchor
	case !facts.AnchorAtHead && !facts.MainAnchorRead:
		return facts, FieldProbeMainAnchor
	case !facts.BindingRead:
		return facts, FieldProbeBinding
	}
	anchor := facts.AnchorAtHead || facts.AnchorOnMain
	facts.Binding = strings.TrimSpace(facts.Binding)
	switch {
	case facts.Binding != "":
		facts.BindingFound, facts.AnchorFound = true, anchor
	case anchor:
		facts.LooksLikeRecords, facts.AnchorFound = true, true
	case !facts.SupersededRead:
		return facts, FieldProbeSuperseded
	default:
		facts.LooksLikeRecords, facts.AnchorFound = facts.Superseded, facts.Superseded
	}
	return facts, ""
}
