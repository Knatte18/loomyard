// hubfixture_helper_test.go holds the hub, config and verdict fixtures that the tier0 and tier1 tests share.
// It carries no build tag, so it compiles into every tag set.

package loomcli

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
)

// pairHubShape describes a hub holding one pair, slug hubforge.TemplatePairSlug.
// It is the base of every registered hub that starts from that pair.
var pairHubShape = hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}}

// pairHubRegistration is the template of the pair hub: the template pair alone.
// No board entry, commit or record exists beyond the pair's own.
// A test copies it with copyHubTemplate.
// It adds the pairs its steps read beside the template pair to its copy with hubforge.AddPair.
var pairHubRegistration = &hubforge.Registration{
	Key:  "loomcli-pair-hub",
	Base: pairHubShape,
}

// hubDeploy is the deploy value the hub's landing.yaml carries.
// A config read from a pair's copy instead differs from it.
const hubDeploy = "./deploy-hub.sh"

// seedLandingConfig creates <baseDir>/_lym/config/landing.yaml with the embedded template's contents, its deploy set to deploy.
// The landing config loader is strict: an absent file is an error,
// so every test that wires a hub without this seed fails.
func seedLandingConfig(t *testing.T, baseDir, deploy string) {
	t.Helper()
	configDir := filepath.Join(baseDir, "_lym", "config")
	if err := os.MkdirAll(configDir, 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) = %v; want nil", configDir, err)
	}
	cfgPath := filepath.Join(configDir, "landing.yaml")
	contents := strings.Replace(landingshed.ConfigTemplate(), `deploy: ""`, fmt.Sprintf("deploy: %q", deploy), 1)
	if err := os.WriteFile(cfgPath, []byte(contents), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", cfgPath, err)
	}
}

// hubLocation returns a *lymcwd.Location standing in for a real hub location.
// Its anchor path is seeded on disk with loom.yaml, motif.yaml, arras.yaml and a pair landing.yaml that blanks deploy.
// Its hub is seeded with the loom, motif and arras repo defaults and the board config.
// The hub also holds the hub-wide landing.yaml in the board directory.
// The hub also holds both loom stencils.
func hubLocation(t *testing.T, worktreeName, anchorRel string) *lymcwd.Location {
	t.Helper()
	hub := t.TempDir()
	loc := &lymcwd.Location{HubPath: hub, WorktreeName: worktreeName, AnchorRel: anchorRel}
	// hubgeom.ReedGeometry stats the worktree's .git entry to tell the prime from a task worktree.
	if err := os.MkdirAll(filepath.Join(loc.WorktreePath(), ".git"), 0o755); err != nil {
		t.Fatalf("MkdirAll(.git) = %v; want nil", err)
	}
	seedLoomConfig(t, loc.AnchorPath(), nil)
	seedLoomConfig(t, fabriclayout.BoardDir(hub), nil)
	// The darn writer's table reads the run's entry labels through the hub's board, which needs its config.
	boardConfigPath := configengine.ConfigFile(fabriclayout.BoardDir(hub), "board")
	if err := os.WriteFile(boardConfigPath, []byte(boardengine.ConfigTemplate()), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) = %v; want nil", boardConfigPath, err)
	}
	seedLandingConfig(t, fabriclayout.BoardDir(hub), hubDeploy)
	seedLandingConfig(t, loc.AnchorPath(), "")
	// stencilstore.Read hard-errors on a missing file,
	// so the stencils the Spec closures read are seeded into the hub's stencils directory.
	seedStencilCopies(t, fabriclayout.StencilsDir(hub))
	return loc
}

// stencilTemplate holds the files a production stencil reconcile writes, read once per test binary.
// The key is the path relative to the stencils directory.
var stencilTemplate struct {
	once  sync.Once
	files map[string][]byte
	err   error
}

// seedStencilCopies gives dir the files a production stencil reconcile writes.
// The reconcile runs once per test binary, in the first caller's temporary directory, and the files are kept in memory.
// Every later call writes those files into its own dir, so a test may rewrite its copy without touching another's.
func seedStencilCopies(t *testing.T, dir string) {
	t.Helper()
	stencilTemplate.once.Do(func() {
		source := t.TempDir()
		stencilkit.SeedInto(t, source)
		stencilTemplate.files = map[string][]byte{}
		stencilTemplate.err = filepath.WalkDir(source, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			rel, err := filepath.Rel(source, path)
			if err != nil {
				return err
			}
			content, err := os.ReadFile(path)
			stencilTemplate.files[rel] = content
			return err
		})
	})
	if stencilTemplate.err != nil || len(stencilTemplate.files) == 0 {
		t.Fatalf("read the seeded stencils = %d files, %v; want the files and nil", len(stencilTemplate.files), stencilTemplate.err)
	}
	for rel, content := range stencilTemplate.files {
		path := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(path), err)
		}
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatalf("WriteFile(%q) = %v; want nil", path, err)
		}
	}
}

// hubLocationAt returns a Location whose anchor is anchorPath.
// When languageContent is non-empty, the hub holds it as the hub-wide language.yaml; otherwise the hub holds none.
// The hub is anchorPath's parent directory, so a test's plan fixtures and its language file share one temp tree.
func hubLocationAt(t *testing.T, anchorPath, languageContent string) *lymcwd.Location {
	t.Helper()
	loc := &lymcwd.Location{HubPath: filepath.Dir(anchorPath), WorktreeName: filepath.Base(anchorPath), AnchorRel: "."}
	if languageContent != "" {
		languagePath := configengine.ConfigFile(fabriclayout.BoardDir(loc.HubPath), "language")
		if err := os.MkdirAll(filepath.Dir(languagePath), 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(languagePath), err)
		}
		if err := os.WriteFile(languagePath, []byte(languageContent), 0o644); err != nil {
			t.Fatalf("WriteFile(%q) = %v; want nil", languagePath, err)
		}
	}
	return loc
}

// parityVerdict is the shared three-valued outcome both the producer side and the CLI side map onto before comparison.
// Its string values let a mismatch failure message name the two sides' verdicts readably.
type parityVerdict string

const (
	verdictDone  parityVerdict = "done"
	verdictStuck parityVerdict = "stuck"
	verdictError parityVerdict = "error"
)

// producerVerdict maps a shuttleengine.Gate closure's raw (GateResult, error) onto a parityVerdict.
// A non-nil error gives verdictError.
// GateResult.Passed == false gives verdictStuck.
// GateResult.Passed == true gives verdictDone.
func producerVerdict(result shuttleengine.GateResult, err error) parityVerdict {
	if err != nil {
		return verdictError
	}
	if !result.Passed {
		return verdictStuck
	}
	return verdictDone
}

// cliVerdict maps a decoded verb envelope onto a parityVerdict.
// ok == true gives verdictDone.
// ok == false with a "findings" key present gives verdictStuck.
// ok == false without a "findings" key gives verdictError.
// The findings-key presence check is structural, never a matter of message wording.
func cliVerdict(env envelope.Envelope) parityVerdict {
	if env.OK {
		return verdictDone
	}
	if _, hasFindings := env.Raw["findings"]; hasFindings {
		return verdictStuck
	}
	return verdictError
}
