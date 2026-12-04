// apt.go hands tests the directory of apt-get's recorded answers and a stand-in for apt-get that answers with them.
// A farm server under test installs packages with the stand-in.

package farmkit

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
)

// aptRecordingsDir holds apt-get's recorded answers, a directory each, module-relative.
// The SOURCES.md beside them names their source.
const aptRecordingsDir = "internal/farmserve/testdata/apt-get"

// aptStandInScript answers each run of apt-get with the next recorded answer of its kind, an update or an install.
// The last answer of a kind answers every later run of it.
// It logs each run's arguments and DEBIAN_FRONTEND, a bar between them.
// @DIR@ is the stand-in's own directory.
const aptStandInScript = `#!/bin/sh
dir='@DIR@'
printf '%s|%s\n' "$*" "$DEBIAN_FRONTEND" >>"$dir/log"
case "$1" in update) kind=update ;; *) kind=install ;; esac
n=$(cat "$dir/$kind.count" 2>/dev/null || echo 0)
n=$((n + 1))
echo "$n" >"$dir/$kind.count"
answer=$(sed -n "${n}p" "$dir/$kind.answers")
[ -n "$answer" ] || answer=$(tail -n 1 "$dir/$kind.answers")
cat "$answer/stdout"
cat "$answer/stderr" >&2
exit "$(cat "$answer/exit")"
`

// AptRecordingsDir returns the absolute path of the directory of apt-get's recorded answers.
// It holds a directory per answer, with the files "stdout", "stderr" and "exit".
func AptRecordingsDir(t testing.TB) string {
	t.Helper()
	root, err := scankit.ModuleRoot()
	if err != nil {
		t.Fatalf("farmkit: %v", err)
	}
	return filepath.Join(root, filepath.FromSlash(aptRecordingsDir))
}

// AptStandIn writes a stand-in for apt-get that answers updates with the recorded answers updates names, in order.
// It answers installs with those installs names.
// A recorded answer is named by its directory, such as "update", "install" or "held-install".
// It returns the stand-in's program and the log of its runs, a line per run, which exists once the program has run.
// The program and its files belong to the test's user alone.
// A farm server reaches them when it runs as that user, or as root of a user namespace that maps root to that user.
func AptStandIn(t testing.TB, updates, installs []string) (program, log string) {
	t.Helper()
	recordings := AptRecordingsDir(t)
	dir := t.TempDir()
	answers := func(names []string) []byte {
		var lines strings.Builder
		for _, name := range names {
			lines.WriteString(filepath.Join(recordings, name) + "\n")
		}
		return []byte(lines.String())
	}
	for name, content := range map[string][]byte{"update.answers": answers(updates), "install.answers": answers(installs)} {
		if err := os.WriteFile(filepath.Join(dir, name), content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	program = filepath.Join(dir, "apt-get")
	if err := os.WriteFile(program, []byte(strings.ReplaceAll(aptStandInScript, "@DIR@", dir)), 0o700); err != nil {
		t.Fatal(err)
	}
	return program, filepath.Join(dir, "log")
}
