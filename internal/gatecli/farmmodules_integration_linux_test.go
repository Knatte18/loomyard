// farmmodules_integration_linux_test.go runs `lym gate test` on a farm that lacks the modules of the fixture's go.sum.
// The modules come from a module proxy the test lays out in a directory.

package gatecli

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/mod/sumdb/dirhash"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/farmkit"
)

// proxyVersion is the one version of each module the test's proxy serves.
const proxyVersion = "v1.0.0"

// writeProxyModule lays out the module at path, whose one package returns value, in the module proxy directory proxy.
// It returns the module's two go.sum lines.
func writeProxyModule(t *testing.T, proxy, path, value string) string {
	t.Helper()
	dir := filepath.Join(proxy, filepath.FromSlash(path), "@v")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	name := filepath.Base(path)
	goMod := "module " + path + "\n\ngo 1.24\n"
	files := map[string]string{
		"go.mod":     goMod,
		name + ".go": "package " + name + "\n\nfunc Value() string { return \"" + value + "\" }\n",
	}
	archivePath := filepath.Join(dir, proxyVersion+".zip")
	archiveFile, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(archiveFile)
	for file, content := range files {
		entry, err := archive.Create(path + "@" + proxyVersion + "/" + file)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, content); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := archiveFile.Close(); err != nil {
		t.Fatal(err)
	}
	for file, content := range map[string]string{
		"list":                 proxyVersion + "\n",
		proxyVersion + ".info": `{"Version":"` + proxyVersion + `","Time":"2026-01-01T00:00:00Z"}`,
		proxyVersion + ".mod":  goMod,
	} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	zipHash, err := dirhash.HashZip(archivePath, dirhash.Hash1)
	if err != nil {
		t.Fatal(err)
	}
	modHash, err := dirhash.Hash1([]string{"go.mod"}, func(string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(goMod)), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return path + " " + proxyVersion + " " + zipHash + "\n" + path + " " + proxyVersion + "/go.mod " + modHash + "\n"
}

// moduleCacheDir returns a new module cache directory, removed with the test once its read-only modules are opened.
func moduleCacheDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	// Registered after TempDir, so it runs before TempDir's removal.
	t.Cleanup(func() {
		_ = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				_ = os.Chmod(path, 0o755)
			}
			return nil
		})
	})
	return dir
}

// getTheModulesItLacks runs tier0 on the rig's live farm over a fixture that requires a module from the test's proxy.
// It checks that a module this machine can get is sent to the farm, and that one it cannot get keeps the run here.
// Once it ends, the fixture's module requires nothing and its one package's one test passes again.
func getTheModulesItLacks(t *testing.T, rig *farmRig) {
	t.Helper()
	t.Cleanup(func() {
		rig.write(t, "go.mod", farmFixtureModule)
		rig.write(t, "pkg/p_test.go", farmPassingTest)
		if err := os.Remove(filepath.Join(rig.prime, "go.sum")); err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Error(err)
		}
	})
	proxy := t.TempDir()
	oneSums, twoSums := writeProxyModule(t, proxy, "example.com/one", "one"), writeProxyModule(t, proxy, "example.com/two", "two")
	// uses makes the fixture's one test depend on the module example.com/<name>, whose go.sum lines are sums.
	uses := func(name, sums string) {
		rig.write(t, "go.mod", farmFixtureModule+"\nrequire example.com/"+name+" "+proxyVersion+"\n")
		rig.write(t, "go.sum", sums)
		rig.write(t, "pkg/p_test.go", `package pkg

import (
	"testing"

	"example.com/`+name+`"
)

func TestUses(t *testing.T) {
	if `+name+`.Value() != "`+name+`" {
		t.Error("the module gave the wrong value")
	}
}
`)
	}
	// recordKey names a run record by what no two runs share.
	recordKey := func(r gateslot.RunRecord) string { return fmt.Sprint(r.Start.UnixNano(), r.Tier, r.Host) }
	// seen holds the records on disk before the latest gate call.
	seen := map[string]bool{}
	// gate runs a tier0 call that waits until the farm is idle, so a run already on record still goes to the farm.
	gate := func(t *testing.T, want int, env ...string) string {
		t.Helper()
		waitFarmStatus(t, rig.lym, rig.prime, func(s farmStatusDoc) bool { return len(s.Holders) == 0 && s.Queue == 0 })
		clear(seen)
		for _, r := range rig.records(t) {
			seen[recordKey(r)] = true
		}
		out, code, err := rig.gate(callEnv(append(env, "GOSUMDB=off", "GOFLAGS=")...), "--tier", "0")
		if err != nil || code != want {
			t.Fatalf("gate test = exit %d, %v, %s; want exit %d", code, err, out, want)
		}
		return out
	}
	// lastRecordHost returns the host of the record the latest gate call wrote, whatever order the records are listed in.
	lastRecordHost := func(t *testing.T, out string) string {
		t.Helper()
		var fresh []gateslot.RunRecord
		for _, r := range rig.records(t) {
			if !seen[recordKey(r)] {
				fresh = append(fresh, r)
			}
		}
		if len(fresh) == 0 {
			t.Fatalf("the gate call wrote no run record; it printed:\n%s", out)
		}
		last := slices.MaxFunc(fresh, func(a, b gateslot.RunRecord) int { return a.Start.Compare(b.Start) })
		if last.Outcome != "passed" || last.Passed != 1 {
			t.Errorf("last record = %+v; want a passing run of its one test; the gate call printed:\n%s", last, out)
		}
		return last.Host
	}

	// The subtests share the rig's one farm and run in order.
	t.Run("AModuleTheCallerLacksIsDownloadedAndSent", func(t *testing.T) {
		uses("two", twoSums)
		cache := moduleCacheDir(t)

		out := gate(t, 0, "GOMODCACHE="+cache, "GOPROXY=file://"+proxy)

		if host := lastRecordHost(t, out); host != rig.machine {
			t.Errorf("the run went to %q; want the farm %s; the gate call printed:\n%s", host, rig.machine, out)
		}
		if _, err := os.Stat(filepath.Join(cache, "cache", "download", "example.com", "two", "@v", proxyVersion+".zip")); err != nil {
			t.Errorf("stat of the downloaded module in this machine's cache: %v; want it there", err)
		}
	})

	t.Run("AModuleTheCallerCannotGetRunsTheTierHere", func(t *testing.T) {
		farmkit.SkipInsideFarmRun(t, "the farm run's module settings and offline sandbox replace the caller's module setup this case models")
		// The go.sum names a version the proxy does not serve, which the build itself never needs.
		uses("two", oneSums+twoSums+"example.com/ghost "+proxyVersion+"/go.mod h1:AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=\n")
		cache := moduleCacheDir(t)

		out := gate(t, 0, "GOMODCACHE="+cache, "GOPROXY=file://"+proxy)

		if host := lastRecordHost(t, out); host != "" {
			t.Errorf("the run went to %q; want this machine; the gate call printed:\n%s", host, out)
		}
		if want := "runs on this machine, not the farm: the farm lacks dependencies this machine cannot send it"; !strings.Contains(out, want) {
			t.Errorf("gate test = %s; want it to hold %q", out, want)
		}
	})
}
