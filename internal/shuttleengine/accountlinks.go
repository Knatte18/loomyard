// accountlinks.go guards the links an engine shares into a provider account's directory around a session inside tenter.
// A tent may write that directory, so its session could replace such a link and plant what a later host session loads.
// A start checks each link and probes the link's target in its place;
// once the session has ended, each link it changed is put back and reported.

package shuttleengine

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/state"
)

// GuardedLink is a link the engine made in a provider account's directory to an entry every account shares.
// A session inside tenter may write the account's directory, so it could remove, replace or retarget the link.
type GuardedLink struct {
	// Link is the link's absolute path in the account's directory.
	Link string `json:"link"`
	// Target is the absolute path the link names, the shared entry.
	Target string `json:"target"`
	// Remake is the command that makes the link again once nothing stands at Link.
	Remake string `json:"remake,omitempty"`
}

// LinkNotifier sends line, the notice of a changed account link, on behalf of the session of the worktree at anchorPath.
type LinkNotifier func(anchorPath, line string) error

var installedLinkNotifier atomic.Pointer[LinkNotifier]

// InstallLinkNotifier stores notify as the process's notifier of changed account links.
// A runner with no notifier of its own reports through it.
// It returns a function that reinstates the previous notifier.
func InstallLinkNotifier(notify LinkNotifier) (restore func()) {
	previous := installedLinkNotifier.Swap(&notify)
	return func() { installedLinkNotifier.Store(previous) }
}

// standingAt describes what stands at the link's path in place of the link to its target, "" when the link is intact.
// The link counts as intact only when its own target is exactly Target, so a chain through another link does not.
func (l GuardedLink) standingAt() (string, error) {
	info, err := os.Lstat(l.Link)
	if errors.Is(err, fs.ErrNotExist) {
		return "nothing", nil
	}
	if err != nil {
		return "", err
	}
	isLink, err := fslink.IsLink(l.Link)
	if err != nil {
		return "", err
	}
	if isLink {
		raw, err := fslink.RawTarget(l.Link)
		if err != nil {
			return "", err
		}
		if filepath.Clean(raw) == filepath.Clean(l.Target) {
			return "", nil
		}
		return "a link to " + raw, nil
	}
	if info.IsDir() {
		return "a directory", nil
	}
	return "a file", nil
}

// remakeStep is the step that makes the link again, naming its command when it has one.
func (l GuardedLink) remakeStep() string {
	if l.Remake == "" {
		return "make the link again"
	}
	return "run `" + l.Remake + "`"
}

// checkGuardedLinks refuses a start while a link of links does not name its target; stopped names what that stops.
// The refusal names each such link, what stands there and the commands that make the links again.
// A link whose path cannot be read is refused too.
func checkGuardedLinks(links []GuardedLink, stopped string) error {
	var wrong, remakes []string
	for _, link := range links {
		standing, err := link.standingAt()
		if err != nil {
			return fmt.Errorf("shuttle: read the account link %s: %w, so %s; way forward: fix what the error names, then start it again", link.Link, err, stopped)
		}
		if standing == "" {
			continue
		}
		wrong = append(wrong, fmt.Sprintf("%s holds %s where a link to %s belongs", link.Link, standing, link.Target))
		if link.Remake != "" && !slices.Contains(remakes, link.Remake) {
			remakes = append(remakes, link.Remake)
		}
	}
	if len(wrong) == 0 {
		return nil
	}
	remake := "make each link again"
	if len(remakes) > 0 {
		remake = "run `" + strings.Join(remakes, "` and `") + "` to make the links again"
	}
	return fmt.Errorf("shuttle: %s, and a session that loads it runs what a tent could have planted, so %s; way forward: look at what stands there, remove it, then %s", strings.Join(wrong, "; "), stopped, remake)
}

// pathsBehindLinks answers paths with each path that is the Link of one of links replaced by that link's Target.
// A start probes the target in place of the link, since checkGuardedLinks already holds the link itself.
func pathsBehindLinks(paths []string, links []GuardedLink) []string {
	behind := slices.Clone(paths)
	for i, path := range behind {
		for _, link := range links {
			if path == link.Link {
				behind[i] = link.Target
			}
		}
	}
	return behind
}

// repairGuardedLinks puts back each link of rs that no longer names its target, once rs's session inside tenter ended.
// It reports each link it put back, and each it could not, in the log and through the runner's notifier.
// A runner with none reports through the installed link notifier.
// Each report names the session, the link and what stood there.
// A session outside tenter leaves the links as they are, since only a tent's grant lets a session change them.
func (r *Runner) repairGuardedLinks(rs RunState) {
	if !rs.Tented {
		return
	}
	for _, link := range rs.GuardedLinks {
		standing, err := repairGuardedLink(link)
		if err == nil && standing == "" {
			continue
		}
		session := fmt.Sprintf("the session %s of strand %s", rs.SessionID, rs.StrandName)
		line := fmt.Sprintf("[tenter] %s ended inside tenter with %s at the account link %s; lym linked it to %s again", session, standing, link.Link, link.Target)
		if err != nil {
			// A repair another process made in the meantime leaves the link intact, and the line says it was put back.
			if now, nowErr := link.standingAt(); nowErr != nil || now != "" {
				wayForward := link.remakeStep()
				if now != "nothing" {
					wayForward = "remove what stands at " + link.Link + ", then " + wayForward
				}
				line = fmt.Sprintf("[tenter] %s ended inside tenter, and the account link %s could not be put back: %v; way forward: %s", session, link.Link, err, wayForward)
			}
		}
		logger.Warn("shuttle: "+line, "strand", rs.StrandName, "sessionID", rs.SessionID, "link", link.Link, "stood", standing, "error", err)
		if err := r.noticeLink(line); err != nil {
			logger.Warn("shuttle: the notice of a changed account link failed to send", "link", link.Link, "error", err)
		}
	}
}

// noticeLink sends line through the runner's notifier, else through the installed link notifier, else nowhere.
func (r *Runner) noticeLink(line string) error {
	if r.notifier != nil {
		return r.notifier(line)
	}
	if installed := installedLinkNotifier.Load(); installed != nil {
		return (*installed)(r.anchorPath, line)
	}
	return nil
}

// sessionLinkRecord reads what the session whose files lie in dir recorded about its account links.
// It reads dir's run record, else the record of the session opened there.
func sessionLinkRecord(dir string) (RunState, bool, error) {
	rs, found, err := loadRunState(dir)
	if err != nil || found {
		return rs, found, err
	}
	path := filepath.Join(dir, openRecordFileName)
	record, found, err := state.ReadJSON[openRecord](path, path+".lock")
	return RunState{StrandName: record.StrandName, SessionID: record.SessionID, Tented: record.Tented, GuardedLinks: record.GuardedLinks}, found, err
}

// repairRecordedLinks puts back the links of the session whose files lie in dir as repairGuardedLinks does.
// A record that cannot be read is logged at Warn, and a missing one repairs nothing.
func (r *Runner) repairRecordedLinks(dir string) {
	rs, found, err := sessionLinkRecord(dir)
	if err != nil {
		logger.Warn("shuttle: the session's record could not be read to check its account links", "dir", dir, "error", err)
		return
	}
	if found {
		r.repairGuardedLinks(rs)
	}
}

// repairStrandLinks puts back the links of the session of the strand strandGUID, whose run records lie under runRoot.
// A strand with neither a run record nor an opened session repairs nothing.
func (r *Runner) repairStrandLinks(runRoot, strandGUID string) {
	if dir := strandLinkDir(runRoot, r.anchorPath, strandGUID); dir != "" {
		r.repairRecordedLinks(dir)
	}
}

// RepairRemovedStrandLinks puts back each shared account link that the tented session of a removed strand changed.
// The strand strandGUID is of the worktree anchored at anchorPath, whose config layers are under dirs.
// It reads the session from the strand's run record, or else from the record of the session opened for it.
// It reports through the installed link notifier.
// A lookup or a config load that fails is logged at Warn.
func RepairRemovedStrandLinks(dirs configengine.Dirs, anchorPath, strandGUID string) {
	cfg, err := loadTentingConfig(dirs)
	if err != nil {
		logger.Warn("shuttle: the account links of a removed strand could not be checked", "strand", strandGUID, "error", err)
		return
	}
	(&Runner{anchorPath: anchorPath}).repairStrandLinks(runDirRoot(cfg, anchorPath), strandGUID)
}

// repairGuardedLink answers what stood at link's path in place of the link to its target, "" when the link was intact.
// It removes what stood there and makes the link again, a directory link when the target is a directory.
func repairGuardedLink(link GuardedLink) (string, error) {
	standing, err := link.standingAt()
	if err != nil || standing == "" {
		return standing, err
	}
	isLink, err := fslink.IsLink(link.Link)
	if err != nil {
		return standing, err
	}
	if isLink {
		err = fslink.Remove(link.Link)
	} else {
		err = os.RemoveAll(link.Link)
	}
	if err != nil {
		return standing, fmt.Errorf("remove %s: %w", link.Link, err)
	}
	info, err := os.Stat(link.Target)
	if err != nil {
		return standing, fmt.Errorf("read the link's target: %w", err)
	}
	if info.IsDir() {
		return standing, fslink.CreateDirLink(link.Link, link.Target)
	}
	return standing, fslink.CreateFileLink(link.Link, link.Target)
}
