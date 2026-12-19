// trackingwrites.go writes a recorded push into the repository in process, as git's own commands write it:
// a remote-tracking ref with its reflog entry, and a branch's new upstream section in the repository's config file.
// Each write takes git's own lock file for what it changes, so it and a git writing the same file exclude each other.
// Each leaves the write to git wherever git could write otherwise.

package gitrepo

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/plumbing"

	"github.com/Knatte18/loomyard/internal/dotgit"
)

// gitLockSuffix is the suffix of the lock file git creates beside a file it rewrites.
// git renames the lock file over the file to commit the rewrite.
const gitLockSuffix = ".lock"

// packedRefsFileName names the file in the common git dir that holds the packed refs.
const packedRefsFileName = "packed-refs"

// localConfigFileName names the repository's own config file in the common git dir.
const localConfigFileName = "config"

// remoteTrackingRefPrefix begins the name of every remote-tracking ref, each a ref all worktrees share.
const remoteTrackingRefPrefix = "refs/remotes/"

// zeroSHA1 is the SHA-1 object name a reflog entry gives the old value of a ref that did not exist.
const zeroSHA1 = "0000000000000000000000000000000000000000"

// Config keys, spelt lower-cased as a config listing holds them, that change how git writes a ref and its reflog.
const (
	logAllRefUpdatesKey = "core.logallrefupdates"
	sharedRepositoryKey = "core.sharedrepository"
	bareRepositoryKey   = "core.bare"
	objectFormatKey     = "extensions.objectformat"
	userNameKey         = "user.name"
	userEmailKey        = "user.email"
	committerNameKey    = "committer.name"
	committerEmailKey   = "committer.email"
)

// fsyncKeyPrefix begins every config key that makes git flush a file it writes to disk.
const fsyncKeyPrefix = "core.fsync"

// logAllRefUpdatesAlways is the core.logAllRefUpdates value that makes git create a reflog for every ref.
const logAllRefUpdatesAlways = "always"

// sha1ObjectFormat is the object format of a repository whose object names are SHA-1, git's default.
const sha1ObjectFormat = "sha1"

// Environment variables that decide the committer identity and time git writes into a reflog entry.
const (
	committerNameEnv  = "GIT_COMMITTER_NAME"
	committerEmailEnv = "GIT_COMMITTER_EMAIL"
	committerDateEnv  = "GIT_COMMITTER_DATE"
	fallbackEmailEnv  = "EMAIL"
)

// refWriteSettings is what decides, in one repository, whether git logs a ref's update and under which identity.
// logRefs is set where git creates a remote-tracking ref's missing reflog.
// identity is the committer, as `Name <email>`.
type refWriteSettings struct {
	logRefs  bool
	identity string
}

// refWriteSettingsInProcess reads, in process, how git would write a ref and its reflog in this repository.
// answered is false wherever a ref write in process could differ from git's.
// That covers a handle whose reads go through git or that names its git dir,
// and a config that sets shared permissions, any fsync, a bare repository, or an object format other than SHA-1.
// It also covers a committer time from the environment, and a committer identity git would make up or clean.
func (r *Repo) refWriteSettingsInProcess() (settings refWriteSettings, answered bool) {
	if len(r.gitDirArgs) > 0 || !r.readsInProcess() {
		return refWriteSettings{}, false
	}
	if _, set := os.LookupEnv(committerDateEnv); set {
		return refWriteSettings{}, false
	}
	listing, answered := r.configListingInProcess()
	if !answered {
		return refWriteSettings{}, false
	}
	entries := map[string]dotgit.ConfigEntry{}
	for _, entry := range listing {
		switch {
		case entry.Key == sharedRepositoryKey, strings.HasPrefix(entry.Key, fsyncKeyPrefix):
			return refWriteSettings{}, false
		case entry.Key == objectFormatKey && !strings.EqualFold(entry.Value, sha1ObjectFormat):
			return refWriteSettings{}, false
		}
		entries[entry.Key] = entry
	}
	if bare, set := entries[bareRepositoryKey]; set {
		if isBare, err := dotgit.ParseConfigBool(bare.Value, bare.HasValue); err != nil || isBare {
			return refWriteSettings{}, false
		}
	}

	settings.logRefs = true
	if logAll, set := entries[logAllRefUpdatesKey]; set && !strings.EqualFold(logAll.Value, logAllRefUpdatesAlways) {
		logs, err := dotgit.ParseConfigBool(logAll.Value, logAll.HasValue)
		if err != nil {
			return refWriteSettings{}, false
		}
		settings.logRefs = logs
	}

	name, nameSet := identityPart(committerNameEnv, entries, committerNameKey, userNameKey)
	email, emailSet := identityPart(committerEmailEnv, entries, committerEmailKey, userEmailKey)
	if !emailSet {
		email, emailSet = os.LookupEnv(fallbackEmailEnv)
	}
	if !nameSet || !emailSet || !cleanIdentityPart(name) || !cleanIdentityPart(email) {
		return refWriteSettings{}, false
	}
	settings.identity = name + " <" + email + ">"
	return settings, true
}

// identityPart returns the identity part git takes from the environment variable env, else from the first of keys set.
// set is false when neither gives one, and for a key written with no value, which git refuses as an identity.
func identityPart(env string, entries map[string]dotgit.ConfigEntry, keys ...string) (value string, set bool) {
	if value, set := os.LookupEnv(env); set {
		return value, true
	}
	for _, key := range keys {
		if entry, found := entries[key]; found {
			return entry.Value, entry.HasValue
		}
	}
	return "", false
}

// cleanIdentityPart reports whether git writes part into an identity unchanged:
// it is not empty, holds no angle bracket or newline, and neither starts nor ends with a byte git trims.
func cleanIdentityPart(part string) bool {
	if part == "" || strings.ContainsAny(part, "<>\n") {
		return false
	}
	return !identityTrimmed(part[0]) && !identityTrimmed(part[len(part)-1])
}

// identityTrimmed reports whether git trims c from either end of an identity's name or email.
func identityTrimmed(c byte) bool {
	return c <= ' ' || strings.IndexByte(".,:;<>\"\\'", c) >= 0
}

// updateTrackingRefInProcess moves the remote-tracking ref trackingRef to sha in process.
// It writes what `git update-ref -m` writes with PushReflogSubject as the message.
// It takes the ref's lock file and writes sha into it.
// It then appends the reflog entry where git logs the ref, and renames the lock file over the loose ref.
// written is false, with the ref unchanged, wherever git could write otherwise, and while another process holds the lock;
// the caller then runs git, which waits out or reports what stopped the write here.
// The error reports a failure after the reflog entry was written, which leaves the ref unmoved:
// the reflog failing to close, or the lock file failing to rename.
func (r *Repo) updateTrackingRefInProcess(trackingRef, sha string) (written bool, err error) {
	if !strings.HasPrefix(trackingRef, remoteTrackingRefPrefix) || !plainRefPath(trackingRef) ||
		plumbing.ReferenceName(trackingRef).Validate() != nil || len(sha) != len(zeroSHA1) || !lowerHex(sha) || sha == zeroSHA1 {
		return false, nil
	}
	settings, answered := r.refWriteSettingsInProcess()
	if !answered {
		return false, nil
	}
	commonDir, err := r.CommonDir()
	if err != nil {
		return false, nil
	}
	refPath := filepath.Join(commonDir, filepath.FromSlash(trackingRef))
	// git makes the ref's leading directories before it takes the lock, and fails where a ref stands in their place.
	if os.MkdirAll(filepath.Dir(refPath), 0o777) != nil {
		return false, nil
	}
	lockPath := refPath + gitLockSuffix
	lock, err := os.OpenFile(lockPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return false, nil
	}
	renamed := false
	// The lock is removed only while this call still owns it: once renamed, the path may be another writer's lock.
	defer func() {
		if !renamed {
			_ = os.Remove(lockPath)
		}
	}()

	old, readable := lockedRefValue(commonDir, refPath, trackingRef)
	_, writeErr := lock.WriteString(sha + "\n")
	if closeErr := lock.Close(); !readable || writeErr != nil || closeErr != nil {
		return false, nil
	}
	logged, err := appendReflogEntry(commonDir, trackingRef, old+" "+sha+" "+settings.identity, settings.logRefs, time.Now())
	// Once the entry is written, git would log the move a second time, so the failure is returned instead.
	if logged && err != nil {
		return false, fmt.Errorf("gitrepo: close the reflog of %s after writing its entry: %w", trackingRef, err)
	}
	if err != nil {
		return false, nil
	}
	if err := os.Rename(lockPath, refPath); err != nil {
		return false, fmt.Errorf("gitrepo: commit the lock of %s after writing its reflog entry: %w", trackingRef, err)
	}
	renamed = true
	return true, nil
}

// lockedRefValue reads the object name the ref at refPath holds, its lock held: the loose ref's, else the packed ref's.
// A ref in neither place holds zeroSHA1.
// readable is false where git would read or write otherwise.
// That covers a loose ref that is no plain object name, as a symbolic ref, and a directory standing at refPath.
// It also covers a packed-refs file that holds a ref a directory of trackingRef clashes with, or a line of another shape.
func lockedRefValue(commonDir, refPath, trackingRef string) (old string, readable bool) {
	old = zeroSHA1
	loose, err := os.ReadFile(refPath)
	looseFound := err == nil
	switch {
	case looseFound:
		name, plain := strings.CutSuffix(string(loose), "\n")
		if !plain || len(name) != len(zeroSHA1) || !lowerHex(name) {
			return "", false
		}
		old = name
	case !errors.Is(err, fs.ErrNotExist):
		return "", false
	}

	packed, err := os.ReadFile(filepath.Join(commonDir, packedRefsFileName))
	if errors.Is(err, fs.ErrNotExist) {
		return old, true
	}
	if err != nil {
		return "", false
	}
	for _, line := range strings.Split(strings.TrimSuffix(string(packed), "\n"), "\n") {
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, "^") {
			continue
		}
		name, ref, found := strings.Cut(line, " ")
		if !found || len(name) != len(zeroSHA1) || !lowerHex(name) {
			return "", false
		}
		switch {
		case strings.HasPrefix(ref, trackingRef+"/"), strings.HasPrefix(trackingRef, ref+"/"):
			return "", false
		case ref == trackingRef && !looseFound:
			old = name
		}
	}
	return old, true
}

// appendReflogEntry appends to trackingRef's reflog the entry git writes for an update by push.
// move is the entry's `<old> <new> <identity>` head, and now the time of the update.
// With create unset, a missing reflog stays missing, as git leaves it under core.logAllRefUpdates=false.
// logged reports that the whole entry was written, which holds with an error when the reflog then fails to close.
func appendReflogEntry(commonDir, trackingRef, move string, create bool, now time.Time) (logged bool, err error) {
	logPath := filepath.Join(commonDir, reflogDirName, filepath.FromSlash(trackingRef))
	flags := os.O_WRONLY | os.O_APPEND
	if create {
		if err := os.MkdirAll(filepath.Dir(logPath), 0o777); err != nil {
			return false, err
		}
		flags |= os.O_CREATE
	}
	file, err := os.OpenFile(logPath, flags, 0o666)
	if !create && errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, writeErr := fmt.Fprintf(file, "%s %d %s\t%s\n", move, now.Unix(), now.Format("-0700"), PushReflogSubject)
	closeErr := file.Close()
	return writeErr == nil, errors.Join(writeErr, closeErr)
}

// setUpstreamInProcess writes branch's upstream into the repository's own config file, as two `git config` calls would.
// The calls set branch.<branch>.remote to remote and branch.<branch>.merge to mergeRef.
// The file holds no section for the branch before them.
// It takes the config file's lock file and writes the file's content and the new section into it.
// It then renames the lock file over the config file.
// It reports false, with the file unchanged, wherever git could write otherwise.
// It reports false too while another process holds the lock.
// That covers a name or value git would quote or escape, and a file that may already hold a section for the branch.
func (r *Repo) setUpstreamInProcess(branch, remote, mergeRef string) bool {
	if r.wrapped != nil || len(r.gitDirArgs) > 0 || !plainConfigWord(branch) || !plainConfigWord(remote) || !plainConfigWord(mergeRef) {
		return false
	}
	// A config that does not list in process may come from where the environment points git, so git writes it.
	if _, answered := r.configListingInProcess(); !answered {
		return false
	}
	commonDir, err := r.CommonDir()
	if err != nil {
		return false
	}
	configPath := filepath.Join(commonDir, localConfigFileName)
	info, err := os.Lstat(configPath)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	lockPath := configPath + gitLockSuffix
	lock, err := os.OpenFile(lockPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
	if err != nil {
		return false
	}
	renamed := false
	// The lock is removed only while this call still owns it: once renamed, the path may be another writer's lock.
	defer func() {
		if !renamed {
			_ = os.Remove(lockPath)
		}
	}()

	content, err := os.ReadFile(configPath)
	if err != nil || mayHoldBranchSection(content, branch) {
		lock.Close()
		return false
	}
	var written bytes.Buffer
	written.Write(content)
	if len(content) > 0 && content[len(content)-1] != '\n' {
		written.WriteByte('\n')
	}
	fmt.Fprintf(&written, "[branch \"%s\"]\n\tremote = %s\n\tmerge = %s\n", branch, remote, mergeRef)
	// git gives the new file the old one's permission bits.
	modeBits := info.Mode() & (fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky)
	_, writeErr := lock.Write(written.Bytes())
	chmodErr := lock.Chmod(modeBits)
	if closeErr := lock.Close(); writeErr != nil || chmodErr != nil || closeErr != nil {
		return false
	}
	if os.Rename(lockPath, configPath) != nil {
		return false
	}
	renamed = true
	return true
}

// plainConfigWord reports whether git writes word into a config file as it is, as a subsection or a value:
// it is not empty and holds only ASCII letters, digits, `-`, `_`, `.` and `/`.
func plainConfigWord(word string) bool {
	if word == "" {
		return false
	}
	for _, c := range []byte(word) {
		if !isASCIIAlnum(c) && strings.IndexByte("-_./", c) < 0 {
			return false
		}
	}
	return true
}

// isASCIIAlnum reports whether c is an ASCII letter or digit.
func isASCIIAlnum(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9'
}

// mayHoldBranchSection reports whether the config file content may hold a section git reads as branch's.
// It errs towards true.
// It holds for content naming the branch, in any case, as a quoted subsection or after `branch.`.
// It also holds for a section header holding a backslash, which may escape the branch's name into another spelling.
func mayHoldBranchSection(content []byte, branch string) bool {
	lower := bytes.ToLower(content)
	name := strings.ToLower(branch)
	if bytes.Contains(lower, []byte("\""+name+"\"")) || bytes.Contains(lower, []byte("branch."+name)) {
		return true
	}
	for _, line := range bytes.Split(content, []byte("\n")) {
		if trimmed := bytes.TrimLeft(line, " \t"); bytes.HasPrefix(trimmed, []byte("[")) && bytes.IndexByte(trimmed, '\\') >= 0 {
			return true
		}
	}
	return false
}
