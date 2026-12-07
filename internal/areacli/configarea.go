// configarea.go runs `lym config area` over an area hub from a host shell.
// It sets the area switch with no git, since the Bolt checkout holds files agents write.

package areacli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"runtime"
	"slices"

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

// ConfigAreaFromHost sets the area switch of the area hub that holds the invocation's working directory.
// setPairs are the `--set` values of the invocation, and otherFlags reports whether it carries any other flag.
// ran is false, and nothing is written, in three cases.
// They are off Linux, inside the area of that hub, and where no area hub holds the directory.
// It refuses from inside another area.
// Over an area hub it takes a single `--set enabled=true` or `--set enabled=false` alone, and refuses every other form.
// It rewrites the switch's file under the hub with no symbolic link followed, keeping any other line the file holds.
// It runs no git, so the file stays uncommitted until the next board sync.
// It writes the envelope of the write to out and answers 0, or 1 when the write is refused.
func ConfigAreaFromHost(ctx context.Context, out io.Writer, setPairs []string, otherFlags bool) (exitCode int, ran bool, err error) {
	if runtime.GOOS != "linux" {
		return 0, false, nil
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
	value, err := switchValue(hubPath, setPairs, otherFlags)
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

// switchValue answers the value a host shell may set the area switch of the hub at hubPath to.
// That is the value of a single `--set enabled=true` or `--set enabled=false` beside no other flag.
func switchValue(hubPath string, setPairs []string, otherFlags bool) (string, error) {
	accepted := []string{areaengine.EnabledKey + "=true", areaengine.EnabledKey + "=false"}
	if otherFlags || len(setPairs) != 1 || !slices.Contains(accepted, setPairs[0]) {
		return "", fmt.Errorf("area: %s is an area hub, over which a host shell sets %s alone, with a single --set %s=true or --set %s=false and no other flag; %s",
			hubPath, configengine.KeyName(areaengine.ConfigModule, areaengine.EnabledKey), areaengine.EnabledKey, areaengine.EnabledKey, configAreaWayForward)
	}
	return setPairs[0][len(areaengine.EnabledKey)+1:], nil
}

// writeSwitch sets the area switch in the file at path, under the hub at hubPath, to value.
// It keeps every other line of the file and adds none of the template's other keys,
// so the hub's file keeps only what the hub tuned, and the grants of a later template reach it.
// It follows no symbolic link on the way, since agents write the hub.
func writeSwitch(hubPath, path, value string) error {
	existing, err := readSwitchFile(hubPath, path)
	if err != nil {
		return err
	}
	set, err := yamlengine.SetSparse([]byte(areaengine.ConfigTemplate()), existing,
		[]yamlengine.KV{{Key: areaengine.EnabledKey, Value: value}}, areaengine.ConfigPerNameMaps(), nil)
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
