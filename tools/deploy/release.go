// release.go signs and writes the release of a production deploy.
// It also starts the farm listeners that carry the release to linked machines.

package main

import (
	"bytes"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/lymrelease"
)

// releasePlugin is the marketplace name of the plugin a release carries.
const releasePlugin = "ly"

// hubFarm is what a deploy reads about one hub whose farm is on, before it installs anything.
type hubFarm struct {
	primeDir string
	// record is the state record of the hub's farm listener, zero when there is none.
	record farmlisten.State
	// held reports whether a running listener holds its lock.
	held bool
}

// readHubFarms returns the live hubs of this machine whose farm is on.
// A hub that cannot be read is printed and left out.
func readHubFarms() ([]hubFarm, error) {
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return nil, err
	}
	records, err := hubregistry.Open(stateDir)
	if err != nil {
		return nil, err
	}
	entries, err := records.Live()
	if err != nil {
		return nil, fmt.Errorf("read the records of hubs in %s: %w", hubregistry.HubDir(stateDir), err)
	}
	var hubs []hubFarm
	for _, entry := range entries {
		hub, farmOn, err := readHubFarm(entry.HubPath)
		if err != nil {
			fmt.Printf("  Left out hub %s: %v\n", entry.HubPath, err)
			continue
		}
		if farmOn {
			hubs = append(hubs, hub)
		}
	}
	return hubs, nil
}

// readHubFarm reads the farm facts of the hub at hubPath, and reports whether its farm is on.
func readHubFarm(hubPath string) (hubFarm, bool, error) {
	prime, err := lymcwd.NamedWorktree(hubPath, strings.TrimSuffix(filepath.Base(hubPath), fabriclayout.HubSuffix))
	if err != nil {
		return hubFarm{}, false, err
	}
	cfg, err := gateslot.LoadConfig(hubgeom.OwnSettingDirs(prime))
	if err != nil || !cfg.Farm.Enabled {
		return hubFarm{}, false, err
	}
	paths := farmlisten.NewPaths(fabriclayout.HubScratchDir(hubPath))
	record, _, err := farmlisten.ReadState(paths)
	if err != nil {
		return hubFarm{}, false, err
	}
	held, err := farmlisten.Held(paths)
	if err != nil {
		return hubFarm{}, false, err
	}
	return hubFarm{primeDir: prime.WorktreePath(), record: record, held: held}, true, nil
}

// errCheckoutMoved marks a release left unsigned because the checkout's HEAD left the commit being released.
var errCheckoutMoved = errors.New("the checkout's HEAD moved")

// releaseInput holds every fact a release is signed from.
type releaseInput struct {
	key    ed25519.PrivateKey
	commit string
	// head is the commit the checkout's HEAD names once the release gate has passed.
	head string
	// builtRevision is the VCS revision stamped into the installed lym, empty when it carries none.
	builtRevision  string
	now            time.Time
	platform       string
	plugin         lymrelease.PluginRef
	lymSHA256      string
	pluginTreeHash string
	// releaseSerial is the serial the release directory's manifest names, 0 when it holds none.
	releaseSerial uint64
	hubs          []hubFarm
}

// signRelease signs the manifest of in, with a serial above every release this machine knows of.
// The serial is above the release directory's.
// When the directory holds no release, it is above every serial a connected farm names.
// It refuses when the directory holds no release and no farm is connected, since no serial floor is then known.
// A HEAD that no longer names the commit is refused with errCheckoutMoved.
// lym may then have been built or tested from another commit's files.
// It refuses a lym that is not stamped with the commit, since every receiver's probe would refuse that release.
func signRelease(in releaseInput) (lymrelease.Signed, error) {
	if in.head != in.commit {
		return lymrelease.Signed{}, fmt.Errorf("%w from %s to %s while lym was built and tested; "+
			"way forward: a deploy of the newer commit releases it", errCheckoutMoved, in.commit, in.head)
	}
	if in.builtRevision == "" {
		return lymrelease.Signed{}, fmt.Errorf("the installed lym carries no revision stamp, so it is not known to be "+
			"the commit %s being released; way forward: deploy from a checkout whose `.git` is a directory, "+
			"without `-buildvcs=false` in GOFLAGS", in.commit)
	}
	if in.builtRevision != in.commit {
		return lymrelease.Signed{}, fmt.Errorf("the installed lym is stamped with revision %q, not with the commit %s "+
			"being released; way forward: deploy again", in.builtRevision, in.commit)
	}
	floor := in.releaseSerial
	if floor == 0 {
		connected := false
		for _, hub := range in.hubs {
			if !hub.held {
				continue
			}
			for _, farm := range hub.record.Farms {
				connected = true
				floor = slices.Max(append(farm.ReleaseSerials, floor))
			}
		}
		if !connected {
			return lymrelease.Signed{}, errors.New("the release directory holds no release and no hub whose farm is on " +
				"has a listener with a connected farm, so the serials already released are unknown; " +
				"way forward: run `lym gate farm pair` in a hub whose farm is on, which starts its listener, then deploy again")
		}
	}
	return lymrelease.Sign(lymrelease.Manifest{
		Commit:         in.commit,
		Serial:         lymrelease.NextSerial(in.now, floor),
		Platform:       in.platform,
		Plugin:         in.plugin,
		LymSHA256:      in.lymSHA256,
		PluginTreeHash: in.pluginTreeHash,
	}, in.key)
}

// releaseSource is the part of a release read from the checkout: the commit and the plugin it carries.
// The deploy reads it before it builds lym, so a commit that lands on the checkout afterwards changes none of it.
type releaseSource struct {
	commit         string
	plugin         lymrelease.PluginRef
	pluginTar      []byte
	pluginTreeHash string
}

// readReleaseSource reads the release of commit from the checkout at root, whose HEAD is commit.
// It tars the tracked files of the marketplace's release plugin as the working tree holds them.
func readReleaseSource(root, commit string) (releaseSource, error) {
	source := releaseSource{commit: commit}
	m, err := readMarketplace(root)
	if err != nil {
		return releaseSource{}, err
	}
	at := slices.IndexFunc(m.Plugins, func(p marketplacePlugin) bool { return p.Name == releasePlugin })
	if at < 0 {
		return releaseSource{}, fmt.Errorf("marketplace.json names no %s plugin", releasePlugin)
	}
	source.plugin = lymrelease.PluginRef{Marketplace: m.Name, Name: releasePlugin, Version: m.Plugins[at].Version}

	sourceRel := filepath.ToSlash(filepath.Clean(m.Plugins[at].Source))
	listing, err := gitOut(root, "ls-files", "-s", "-z", "--", sourceRel)
	if err != nil {
		return releaseSource{}, fmt.Errorf("git ls-files %s: %w", sourceRel, err)
	}
	var tracked []lymrelease.PluginFile
	for _, record := range strings.FieldsFunc(listing, func(r rune) bool { return r == 0 }) {
		// A record is "<mode> <object> <stage>\t<path>".
		stage, path, _ := strings.Cut(record, "\t")
		mode, _, _ := strings.Cut(stage, " ")
		tracked = append(tracked, lymrelease.PluginFile{Path: path, Mode: mode})
	}
	var pluginTar bytes.Buffer
	files, err := lymrelease.WritePluginTar(&pluginTar, root, sourceRel, tracked)
	if err != nil {
		return releaseSource{}, err
	}
	source.pluginTar = pluginTar.Bytes()
	source.pluginTreeHash = lymrelease.TreeHash(files)
	return source, nil
}

// writeRelease signs a release of source and of the lym installed in destDir.
// It writes the release into the release directory of dirs.
// head is the commit the checkout's HEAD names now.
func writeRelease(source releaseSource, head string, dirs lymrelease.Dirs, destDir string, hubs []hubFarm) error {
	in := releaseInput{
		commit:         source.commit,
		head:           head,
		now:            time.Now(),
		platform:       lymrelease.ThisPlatform(),
		plugin:         source.plugin,
		pluginTreeHash: source.pluginTreeHash,
		hubs:           hubs,
	}
	key, found, err := lymrelease.PrivateKey(dirs)
	if err != nil {
		return err
	}
	if !found {
		return errors.New("the release key is gone; way forward: deploy again")
	}
	in.key = key

	lym := filepath.Join(destDir, binaryName())
	stamp, err := buildvcs.OfFile(lym)
	if err != nil {
		return fmt.Errorf("read the installed lym's stamp: %w", err)
	}
	in.builtRevision = stamp.Revision
	if in.lymSHA256, err = lymrelease.FileSHA256(lym); err != nil {
		return fmt.Errorf("hash the installed lym: %w", err)
	}
	if in.releaseSerial, _, err = lymrelease.ReleaseSerial(dirs.ReleaseDir()); err != nil {
		return err
	}

	signed, err := signRelease(in)
	if err != nil {
		return err
	}
	if err := lymrelease.WriteRelease(dirs.ReleaseDir(), signed, bytes.NewReader(source.pluginTar)); err != nil {
		return err
	}
	fmt.Printf("Signed release of %s into %s\n", in.commit, dirs.ReleaseDir())
	return nil
}

// startListeners brings the farm listener of each hub onto the installed lym and prints what each start reports.
// start runs lym with argv in the directory dir and returns its output.
// A failed start is printed and stops nothing.
func startListeners(out io.Writer, hubs []hubFarm, start func(dir string, argv []string) (string, error)) {
	for _, hub := range hubs {
		output, err := start(hub.primeDir, []string{"gate", "farm", farmlisten.ReplaceListenerVerb})
		output = strings.TrimSpace(output)
		if err != nil {
			fmt.Fprintf(out, "  WARNING: the farm listener of %s was not replaced: %v: %s\n", hub.primeDir, err, output)
			fmt.Fprintf(out, "  The release reaches that hub's farm at its next gate call.\n")
			continue
		}
		fmt.Fprintf(out, "Farm listener of %s: %s\n", hub.primeDir, output)
	}
}
