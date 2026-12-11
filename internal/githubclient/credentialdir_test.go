// credentialdir_test.go covers the credential directory's resolution and the move of token files into it.
// The files move from the per-user config directory, the old place, outside a tent, and nothing moves inside one.
// No test here calls t.Parallel, since t.Setenv edits the process-global environment.

package githubclient

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/permkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// setCredentialPlaces points the variables of the per-user config and state directories into a fresh temp directory.
// It returns the old place and the credential directory they resolve to.
// Off Windows the config base is the temp directory and the state base its `state` directory;
// on Windows both resolve under LOCALAPPDATA, so the credential directory lies inside the old place.
func setCredentialPlaces(t *testing.T) (oldDir, newDir string) {
	t.Helper()
	root := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", root)
	t.Setenv("XDG_STATE_HOME", filepath.Join(root, "state"))
	t.Setenv("HOME", root)
	t.Setenv("LOCALAPPDATA", root)
	oldDir = filepath.Join(root, "lym")
	if runtime.GOOS == "windows" {
		return oldDir, filepath.Join(oldDir, "lym-credentials")
	}
	return oldDir, filepath.Join(root, "state", "lym", "lym-credentials")
}

// writeFileAt writes content to path, creating its directory, and sets the file's modification time to modTime.
func writeFileAt(t *testing.T, path, content string, modTime time.Time) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("MkdirAll(%s): %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("WriteFile(%s): %v", path, err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatalf("Chtimes(%s): %v", path, err)
	}
}

// assertFileContent fails the test unless path holds exactly want.
func assertFileContent(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Errorf("ReadFile(%s): %v; want content %q", path, err, want)
		return
	}
	if string(got) != want {
		t.Errorf("content of %s = %q; want %q", path, got, want)
	}
}

// assertAbsent fails the test when path exists.
func assertAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Lstat(%s) error = %v; want it to be absent", path, err)
	}
}

// TestCredentialDir_MovesOldPlaceTokens pins the move of token files from the old place into the credential directory.
// A file the credential directory lacks moves with its content intact.
// A newer old-place file replaces the credential directory's.
// An old-place file not newer than the credential directory's is removed, and an emptied area token directory with it.
func TestCredentialDir_MovesOldPlaceTokens(t *testing.T) {
	tiergate.Require(t, 0)
	oldDir, newDir := setCredentialPlaces(t)
	t.Setenv(tenting.InsideEnv, "")
	older := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
	newer := older.Add(time.Hour)

	writeFileAt(t, filepath.Join(oldDir, "credentials.json"), "old-credentials", older)
	writeFileAt(t, filepath.Join(oldDir, "slack.json"), "old-slack", newer)
	writeFileAt(t, filepath.Join(newDir, "slack.json"), "new-slack", older)
	writeFileAt(t, filepath.Join(oldDir, "area-token-k", "token"), "old-area", older)
	writeFileAt(t, filepath.Join(newDir, "area-token-k", "token"), "new-area", newer)

	got, err := CredentialDir()
	if err != nil || got != newDir {
		t.Fatalf("CredentialDir() = (%q, %v); want (%q, nil)", got, err, newDir)
	}

	assertFileContent(t, filepath.Join(newDir, "credentials.json"), "old-credentials")
	assertAbsent(t, filepath.Join(oldDir, "credentials.json"))
	assertFileContent(t, filepath.Join(newDir, "slack.json"), "old-slack")
	assertAbsent(t, filepath.Join(oldDir, "slack.json"))
	assertFileContent(t, filepath.Join(newDir, "area-token-k", "token"), "new-area")
	assertAbsent(t, filepath.Join(oldDir, "area-token-k", "token"))
	assertAbsent(t, filepath.Join(oldDir, "area-token-k"))

	files, err := OldPlaceTokenFiles()
	if err != nil || len(files) != 0 {
		t.Errorf("OldPlaceTokenFiles() = (%q, %v) after the move; want none", files, err)
	}
}

// TestCredentialDir_UnreadableOldPlace pins what an old place that cannot be read does.
// Inside a tent CredentialDir touches neither place.
// It returns the directory with no error, creates nothing, and OldPlaceTokenFiles lists none.
// Outside a tent CredentialDir moves nothing from it and returns no error.
// OldPlaceTokenFiles then fails outside a closed area, and inside one lists the two token files of fixed name.
func TestCredentialDir_UnreadableOldPlace(t *testing.T) {
	tiergate.Require(t, 0)
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a directory with mode 0o000 stays readable on Windows and to root")
	}
	oldDir, newDir := setCredentialPlaces(t)
	writeFileAt(t, filepath.Join(oldDir, "credentials.json"), "old-credentials", time.Now())
	permkit.Chmod(t, oldDir, 0o000)

	t.Setenv(tenting.InsideEnv, "1")
	got, err := CredentialDir()
	if err != nil || got != newDir {
		t.Fatalf("CredentialDir() inside a tent = (%q, %v); want (%q, nil)", got, err, newDir)
	}
	assertAbsent(t, newDir)
	files, err := OldPlaceTokenFiles()
	if err != nil || len(files) != 0 {
		t.Errorf("OldPlaceTokenFiles() inside a tent = (%q, %v); want none", files, err)
	}

	t.Setenv(tenting.InsideEnv, "")
	got, err = CredentialDir()
	if err != nil || got != newDir {
		t.Errorf("CredentialDir() outside a tent = (%q, %v); want (%q, nil)", got, err, newDir)
	}
	files, err = OldPlaceTokenFiles()
	if !errors.Is(err, fs.ErrPermission) {
		t.Errorf("OldPlaceTokenFiles() outside an area = (%q, %v); want an error matching fs.ErrPermission", files, err)
	}

	InstallAreaToken(filepath.Join(newDir, "area-token-k", "token"))
	t.Cleanup(func() { InstallAreaToken("") })
	files, err = OldPlaceTokenFiles()
	want := []string{filepath.Join(oldDir, "credentials.json"), filepath.Join(oldDir, "slack.json")}
	if err != nil || !slices.Equal(files, want) {
		t.Errorf("OldPlaceTokenFiles() inside an area = (%q, %v); want (%q, nil)", files, err, want)
	}
}

// TestCredentialDir_LinkedOldPlaceTokens pins what links at the old place do.
// A link named as an area token directory is taken as one, and the token beneath it moves.
// A token file that is a link stays, listed among the old-place files, and the move reports ErrCredentialMigration;
// the other token files still move.
func TestCredentialDir_LinkedOldPlaceTokens(t *testing.T) {
	tiergate.Require(t, 0)
	if runtime.GOOS == "windows" {
		t.Skip("making a link on Windows needs a privilege a test user may lack")
	}
	oldDir, newDir := setCredentialPlaces(t)
	t.Setenv(tenting.InsideEnv, "")
	elsewhere := t.TempDir()
	now := time.Now()
	writeFileAt(t, filepath.Join(elsewhere, "area", "token"), "linked-area", now)
	writeFileAt(t, filepath.Join(elsewhere, "credentials.json"), "linked-credentials", now)
	writeFileAt(t, filepath.Join(oldDir, "slack.json"), "old-slack", now)
	linkedArea := filepath.Join(oldDir, "area-token-l")
	linkedCredentials := filepath.Join(oldDir, "credentials.json")
	for link, target := range map[string]string{
		linkedArea:        filepath.Join(elsewhere, "area"),
		linkedCredentials: filepath.Join(elsewhere, "credentials.json"),
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatalf("link %s: %v", link, err)
		}
	}

	got, err := CredentialDir()
	if !errors.Is(err, ErrCredentialMigration) || got != newDir {
		t.Errorf("CredentialDir() = (%q, %v); want (%q, an error matching ErrCredentialMigration)", got, err, newDir)
	}

	assertFileContent(t, filepath.Join(newDir, "area-token-l", "token"), "linked-area")
	assertAbsent(t, linkedArea)
	assertFileContent(t, filepath.Join(newDir, "slack.json"), "old-slack")
	assertAbsent(t, filepath.Join(newDir, "credentials.json"))
	files, err := OldPlaceTokenFiles()
	if want := []string{linkedCredentials}; err != nil || !slices.Equal(files, want) {
		t.Errorf("OldPlaceTokenFiles() = (%q, %v); want (%q, nil)", files, err, want)
	}
}
