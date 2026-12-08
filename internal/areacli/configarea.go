// configarea.go runs `lym config area` from a host shell where the layered config does not serve it:
// a write of a hub's grant list, which lives outside the hub, and a write of the area switch over an area hub.
// Neither runs git, since agents write the Bolt checkout.

package areacli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// maxSwitchFileBytes bounds the read of the area switch's file, which a process inside the area writes.
const maxSwitchFileBytes = 1 << 16

// configAreaWayForward is the way past a form of `lym config area` the host shell does not take over an area hub.
const configAreaWayForward = "way forward: run `lym config area --set enabled=<true or false>` from a host shell, or the full verb from a pane of the hub's server"

// switchLinkWayForward is the way past a switch file whose path holds a link or an entry that is no regular file.
const switchLinkWayForward = "way forward: remove the link or the entry on that path from a host shell"

// grantsWriteWayForward is the way past a write of the grant list that mixes in another key or flag.
var grantsWriteWayForward = "way forward: write the grant list alone, with `lym config area --set " + areaengine.GrantsKey +
	".<name>.<key>=<value>` or `--unset " + areaengine.GrantsKey + ".<name>` from a host shell"

// ConfigAreaFromHost runs `lym config area` where the layered config does not serve it, and answers ran false elsewhere.
// setPairs and unsetKeys are the `--set` and `--unset` values of the invocation.
// otherFlags reports whether it carries any other flag.
// Off Linux ran is false for every form.
// A pair or key under the grant list writes the grant list of the working directory's hub, over any hub.
// That write refuses inside every area, so no process inside an area widens what an area reaches.
// Every other form runs only over an area hub, from outside its area:
// ran is false, and nothing is written, inside the area of that hub and where no area hub holds the directory.
// It refuses from inside another area.
// Over an area hub it takes a single `--set enabled=true` or `--set enabled=false` alone.
// It refuses every other form but a write of the grant list.
// It rewrites the switch's file under the hub with no symbolic link followed, keeping any other line the file holds.
// It runs no git, so the file stays uncommitted until the next board sync.
// It writes the envelope of the write to out and answers 0, or 1 when the write is refused.
func ConfigAreaFromHost(ctx context.Context, out io.Writer, setPairs, unsetKeys []string, otherFlags bool) (exitCode int, ran bool, err error) {
	if runtime.GOOS != "linux" {
		return 0, false, nil
	}
	if namesGrants(setPairs, unsetKeys) {
		exitCode, err := configGrants(ctx, out, setPairs, unsetKeys, otherFlags)
		return exitCode, true, err
	}
	insideKey, inside, err := selfArea()
	if err != nil {
		return 1, true, err
	}
	// A working directory that does not resolve lies under no area hub this write can serve.
	cwd, err := canonicalCwd(ctx)
	if err != nil {
		return 0, false, nil
	}
	hubPath, found, err := findAreaHub(cwd, insideKey)
	switch {
	case err != nil:
		return 1, true, err
	case !found:
		return 0, false, nil
	case inside:
		return 1, true, HubRefusal(hubPath)
	}
	value, err := switchValue(hubPath, setPairs, otherFlags || len(unsetKeys) > 0)
	if err != nil {
		return 1, true, err
	}
	path := configengine.ConfigFile(fabriclayout.BoltDir(hubPath), areaengine.ConfigModule)
	if err := writeSwitch(hubPath, path, value); err != nil {
		return 1, true, err
	}
	return output.Ok(out, map[string]any{
		"module":  areaengine.ConfigModule,
		"message": fmt.Sprintf("edited %s; it is not committed, and the next board sync commits it", path),
		"notice":  areaengine.SwitchNotice,
	}), true, nil
}

// namesGrants reports whether a pair of setPairs or a key of unsetKeys lies under the grant list.
func namesGrants(setPairs, unsetKeys []string) bool {
	for _, pair := range setPairs {
		if key, _, _ := strings.Cut(pair, "="); isGrantsKey(key) {
			return true
		}
	}
	return slices.ContainsFunc(unsetKeys, isGrantsKey)
}

// isGrantsKey reports whether key is the grant list's key or a dotted key under it.
func isGrantsKey(key string) bool {
	return key == areaengine.GrantsKey || strings.HasPrefix(key, areaengine.GrantsKey+".")
}

// configGrants writes the grant list of the working directory's hub.
// The list's file lies in the user's lym config directory, beside the hub's area file.
// It takes the grant list's `--set` pairs and `--unset` keys alone, with no other key or flag.
// It refuses inside every area.
// It refuses a key the grant list does not know, and a list the grant check refuses, and then writes nothing.
// The area takes the list at its next start.
func configGrants(ctx context.Context, out io.Writer, setPairs, unsetKeys []string, otherFlags bool) (int, error) {
	if _, inside, err := selfArea(); err != nil || inside {
		if err != nil {
			return 1, err
		}
		return 1, errors.New("area: the grant list is written only from a shell outside every area, so no area widens its own reach; " +
			hostShellWayForward)
	}
	pairs, err := grantPairs(setPairs, unsetKeys, otherFlags)
	if err != nil {
		return 1, err
	}
	hubPath, err := hubOfWorkingDir(ctx)
	if err != nil {
		return 1, err
	}
	p, err := placesOf(hubPath)
	if err != nil {
		return 1, err
	}
	if err := writeGrants(p, pairs, unsetKeys); err != nil {
		return 1, err
	}
	return output.Ok(out, map[string]any{
		"module":  areaengine.ConfigModule,
		"hub":     hubPath,
		"message": fmt.Sprintf("edited the grant list %s, outside the hub", p.grantsFile()),
		"notice":  areaengine.GrantsNotice,
	}), nil
}

// grantPairs answers setPairs as key-value pairs.
// It refuses a pair or a key outside the grant list, a pair with no value, and any other flag.
func grantPairs(setPairs, unsetKeys []string, otherFlags bool) ([]yamlengine.KV, error) {
	refusal := fmt.Errorf("area: a write of the grant list takes its own keys alone, with no other key or flag; %s", grantsWriteWayForward)
	if otherFlags {
		return nil, refusal
	}
	for _, key := range unsetKeys {
		if !isGrantsKey(key) {
			return nil, refusal
		}
	}
	var pairs []yamlengine.KV
	for _, pair := range setPairs {
		key, value, found := strings.Cut(pair, "=")
		if !found || !isGrantsKey(key) {
			return nil, refusal
		}
		pairs = append(pairs, yamlengine.KV{Key: key, Value: value})
	}
	return pairs, nil
}

// hubOfWorkingDir answers the hub that holds the invocation's working directory.
// Under an area hub it reads nothing in the hub but its area switch, since agents write the hub.
func hubOfWorkingDir(ctx context.Context) (string, error) {
	cwd, err := canonicalCwd(ctx)
	if err != nil {
		return "", err
	}
	hubPath, found, err := FindAreaHub(cwd)
	if err != nil || found {
		return hubPath, err
	}
	return hubOfWorktree(cwd)
}

// writeGrants applies pairs, then removes unsetKeys, in the grant list file of p, and writes the file whole.
// It writes only what the operator set, never lym's defaults, so a later template's defaults still reach the hub.
// It refuses a key the grant list does not know, the removal of a key the file does not hold,
// and a list ParseGrants refuses; a refused write leaves the file as it was.
func writeGrants(p places, pairs []yamlengine.KV, unsetKeys []string) error {
	path := p.grantsFile()
	updated, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("area: read the grant list %s: %w", path, err)
	}
	if len(pairs) > 0 {
		set, err := yamlengine.SetSparse([]byte(areaengine.GrantsTemplate()), updated, pairs, []string{areaengine.GrantsKey}, nil)
		if err != nil {
			return fmt.Errorf("area: set %s: %w; %s", path, err, grantsWriteWayForward)
		}
		if len(set.Unknown) > 0 {
			return fmt.Errorf("area: the grant list knows no key %s; a grant takes kind, path, access, prompt, history and names; %s",
				strings.Join(set.Unknown, ", "), grantsWriteWayForward)
		}
		updated = set.Merged
	}
	if len(unsetKeys) > 0 {
		if updated, err = yamlengine.RemoveKeys(updated, unsetKeys); err != nil {
			return fmt.Errorf("area: remove from %s: %w; %s", path, err, grantsWriteWayForward)
		}
	}
	if _, err := areaengine.ParseGrants(updated, path); err != nil {
		return err
	}
	if err := os.MkdirAll(p.configDir, configDirMode); err != nil {
		return fmt.Errorf("area: create the lym config directory %s: %w", p.configDir, err)
	}
	return areaengine.WriteGrantsFile(path, updated)
}

// switchValue answers the value a host shell may set the area switch of the hub at hubPath to.
// That is the value of a single `--set enabled=true` or `--set enabled=false` beside no other flag.
func switchValue(hubPath string, setPairs []string, otherFlags bool) (string, error) {
	accepted := []string{areaengine.EnabledKey + "=true", areaengine.EnabledKey + "=false"}
	if otherFlags || len(setPairs) != 1 || !slices.Contains(accepted, setPairs[0]) {
		return "", fmt.Errorf("area: %s is an area hub, over which a host shell sets %s alone, with a single --set %s=true or --set %s=false and no other flag, beside a write of the grant list; %s",
			hubPath, configengine.KeyName(areaengine.ConfigModule, areaengine.EnabledKey), areaengine.EnabledKey, areaengine.EnabledKey, configAreaWayForward)
	}
	return setPairs[0][len(areaengine.EnabledKey)+1:], nil
}

// writeSwitch sets the area switch in the file at path, under the hub at hubPath, to value.
// It keeps every other line of the file and adds none of the template's other keys,
// so the hub's file keeps only what the hub tuned.
// It follows no symbolic link on the way, since agents write the hub.
func writeSwitch(hubPath, path, value string) error {
	existing, err := readSwitchFile(hubPath, path)
	if err != nil {
		return err
	}
	set, err := yamlengine.SetSparse([]byte(areaengine.ConfigTemplate()), existing,
		[]yamlengine.KV{{Key: areaengine.EnabledKey, Value: value}}, nil, nil)
	if err != nil {
		return fmt.Errorf("area: set %s in %s: %w; way forward: fix or remove the file from a host shell",
			configengine.KeyName(areaengine.ConfigModule, areaengine.EnabledKey), path, err)
	}
	relative, err := filepath.Rel(hubPath, path)
	if err != nil {
		return fmt.Errorf("area: name %s under %s: %w", path, hubPath, err)
	}
	if err := mkdirBeneath(hubPath, filepath.Dir(relative)); err != nil {
		return fmt.Errorf("area: write %s: %w; %s", path, err, switchLinkWayForward)
	}
	if err := replaceBeneath(hubPath, relative, set.Merged, 0o644); err != nil {
		return fmt.Errorf("area: write %s: %w; %s", path, err, switchLinkWayForward)
	}
	return nil
}

// readSwitchFile reads the file at path, under the hub at hubPath, and answers nil for a file that is absent.
// It refuses a file longer than maxSwitchFileBytes.
func readSwitchFile(hubPath, path string) ([]byte, error) {
	file, err := areaengine.OpenRegularBeneath(hubPath, path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("area: read %s: %w; way forward: fix or remove the file from a host shell", path, err)
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxSwitchFileBytes+1))
	if err != nil {
		return nil, fmt.Errorf("area: read %s: %w", path, err)
	}
	if len(data) > maxSwitchFileBytes {
		return nil, fmt.Errorf("area: %s holds more than %d bytes; way forward: fix or remove the file from a host shell", path, maxSwitchFileBytes)
	}
	return data, nil
}
