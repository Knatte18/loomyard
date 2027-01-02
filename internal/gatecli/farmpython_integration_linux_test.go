// farmpython_integration_linux_test.go runs a Python fixture's test tier on a farm and on this machine, to compare.
// The fixture's uv.lock names pytest, its dependencies and one small wheel the test builds.
// A local package index the test serves holds them all, so neither the lock, the builds nor the farm reach PyPI.

package gatecli

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	// farmPythonRequirement is the CPython version the fixture's lock is made for, written as a uv version request.
	farmPythonRequirement = ">=3.11"
	// pythonHubDoc is the path to the guide whose fenced build block gives the build command the fixture's hub runs.
	pythonHubDoc = "../../docs/languages/python-hub.md"
	// farmHalfWheel is the file name of the small wheel the test builds, which the fixture's project depends on.
	farmHalfWheel = "farmhalf-1.0.0-py3-none-any.whl"
)

// farmPythonPackages are the names of the packages an install of the fixture on the farm reaches, sorted.
var farmPythonPackages = []string{"farmhalf", "iniconfig", "packaging", "pluggy", "pygments", "pytest"}

// farmPythonFixture returns the files of the Python fixture by slash path.
// A virtual project depends on farmhalf, and on pytest in its development group, for Linux alone.
// It also depends on farmmember, a workspace member whose build backend no index of the test serves.
// Its one test module holds a test that passes through farmhalf and farmmember, and a test that fails.
// The passing test also expects the LANG nb_NO.UTF-8.
// It expects tests/golden.txt to have LF line endings too, although .gitattributes asks for CRLF.
func farmPythonFixture() map[string]string {
	return map[string]string{
		".gitignore": ".venv/\n__pycache__/\n.pytest_cache/\n",
		"pyproject.toml": `[project]
name = "farmfixture"
version = "0.1.0"
requires-python = "` + farmPythonRequirement + `"
dependencies = ["farmhalf==1.0.0", "farmmember"]

[dependency-groups]
dev = ["pytest==9.1.1"]

[tool.uv]
environments = ["sys_platform == 'linux'"]

[tool.uv.sources]
farmmember = { workspace = true }

[tool.uv.workspace]
members = ["packages/*"]

[tool.pytest.ini_options]
pythonpath = ["src", "packages/farmmember/src"]
`,
		"packages/farmmember/pyproject.toml": `[project]
name = "farmmember"
version = "0.1.0"
requires-python = "` + farmPythonRequirement + `"

[build-system]
requires = ["hatchling"]
build-backend = "hatchling.build"
`,
		"packages/farmmember/src/farmmember/__init__.py": "def each(function, values):\n    return [function(value) for value in values]\n",
		"src/halving.py": "from farmhalf import half\nfrom farmmember import each\n\n\ndef halve_all(values):\n    return each(half, values)\n",
		"tests/test_halving.py": "import os\nimport pathlib\n\nfrom halving import halve_all\n\n\n" +
			"def test_halves_each_value():\n    assert halve_all([2, 4]) == [1, 2]\n" +
			"    assert pathlib.Path(__file__).with_name(\"golden.txt\").read_bytes() == b\"first\\nsecond\\n\"\n" +
			"    assert os.environ[\"LANG\"] == \"nb_NO.UTF-8\"\n\n\n" +
			"def test_breaks():\n    assert halve_all([2]) == [2]\n",
		"tests/golden.txt": "first\nsecond\n",
		".gitattributes":   "tests/golden.txt text eol=crlf\n",
	}
}

// buildFarmHalfWheel returns the bytes of the pure-Python wheel farmHalfWheel, whose module halves an integer.
func buildFarmHalfWheel(t *testing.T) []byte {
	t.Helper()
	files := []struct{ name, content string }{
		{"farmhalf/__init__.py", "def half(value):\n    return value // 2\n"},
		{"farmhalf-1.0.0.dist-info/METADATA", "Metadata-Version: 2.1\nName: farmhalf\nVersion: 1.0.0\n"},
		{"farmhalf-1.0.0.dist-info/WHEEL", "Wheel-Version: 1.0\nGenerator: loomyard-test\nRoot-Is-Purelib: true\nTag: py3-none-any\n"},
	}
	var record strings.Builder
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	add := func(name, content string) {
		entry, err := writer.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Deflate, Modified: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range files {
		sum := sha256.Sum256([]byte(file.content))
		fmt.Fprintf(&record, "%s,sha256=%s,%d\n", file.name, base64.RawURLEncoding.EncodeToString(sum[:]), len(file.content))
		add(file.name, file.content)
	}
	record.WriteString("farmhalf-1.0.0.dist-info/RECORD,,\n")
	add("farmhalf-1.0.0.dist-info/RECORD", record.String())
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return archive.Bytes()
}

// servePythonIndex serves a simple package index of wheels, each a wheel's bytes by its file name, until the test ends.
// It returns the index's URL, under which each project's page lists the project's wheels with their SHA-256.
func servePythonIndex(t *testing.T, wheels map[string][]byte) string {
	t.Helper()
	const filesPath = "/files/"
	mux := http.NewServeMux()
	mux.HandleFunc("/simple/{project}/", func(w http.ResponseWriter, r *http.Request) {
		var page strings.Builder
		for name, data := range wheels {
			project, _, _ := strings.Cut(name, "-")
			if normalizedProject(project) != normalizedProject(r.PathValue("project")) {
				continue
			}
			sum := sha256.Sum256(data)
			fmt.Fprintf(&page, "<a href=\"%s%s#sha256=%s\">%s</a>\n", filesPath, name, hex.EncodeToString(sum[:]), name)
		}
		if page.Len() == 0 {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, "<!DOCTYPE html>\n<html><body>\n%s</body></html>\n", page.String())
	})
	mux.HandleFunc(filesPath+"{file}", func(w http.ResponseWriter, r *http.Request) {
		data, found := wheels[r.PathValue("file")]
		if !found {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, r.PathValue("file"), time.Time{}, bytes.NewReader(data))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server.URL + "/simple"
}

// normalizedProject returns a Python project name as an index compares it: lower-case, with each run of -, _ and . one -.
func normalizedProject(name string) string {
	return strings.Join(strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return r == '-' || r == '_' || r == '.' }), "-")
}

// farmPythonWheels returns the wheels the local index serves: those under pythonWheelsDir and farmHalfWheel.
func farmPythonWheels(t *testing.T) map[string][]byte {
	t.Helper()
	wheels := map[string][]byte{farmHalfWheel: buildFarmHalfWheel(t)}
	names, err := filepath.Glob(filepath.Join(pythonWheelsDir, "*.whl"))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range names {
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		wheels[filepath.Base(name)] = data
	}
	return wheels
}

// pythonHubBuildCommand returns the command of the build step pythonHubDoc documents, from its fenced build block.
func pythonHubBuildCommand(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(pythonHubDoc)
	if err != nil {
		t.Fatal(err)
	}
	const first = "languages:\n"
	_, block, found := strings.Cut(string(data), "```yaml\n"+first)
	block, _, closed := strings.Cut(block, "```")
	if !found || !closed {
		t.Fatalf("%s holds no fenced yaml block that opens with languages:", pythonHubDoc)
	}
	var doc struct {
		Languages map[string]struct {
			Build struct {
				Command string `yaml:"command"`
			} `yaml:"build"`
		} `yaml:"languages"`
	}
	if err := yaml.Unmarshal([]byte(first+block), &doc); err != nil || doc.Languages["python"].Build.Command == "" {
		t.Fatalf("the languages block of %s names no build command of python: %v", pythonHubDoc, err)
	}
	return doc.Languages["python"].Build.Command
}

// requireManagedPython returns the interpreter of a uv-managed CPython that meets farmPythonRequirement.
func requireManagedPython(t *testing.T, uv string) string {
	t.Helper()
	cmd := execkit.Command(uv, "python", "find", "--managed-python", "--no-project", farmPythonRequirement)
	var stderr bytes.Buffer
	cmd.Env, cmd.Stderr = append(os.Environ(), "UV_PYTHON_DOWNLOADS=never"), &stderr
	out, err := cmd.Output()
	if err != nil {
		if strings.Contains(stderr.String(), "No interpreter found") {
			t.Logf("uv said: %s", stderr.String())
			t.Skipf("this machine has no uv-managed CPython %s; `uv python install` installs one", farmPythonRequirement)
		}
		t.Fatalf("%q: %v\n%s", cmd.Args, err, stderr.String())
	}
	return strings.TrimSpace(string(out))
}

// checkPythonBuildFollowsTheLock runs build, a hub's build command, over the fixture in a directory of its own.
// The .venv must hold farmhalf and not the workspace member, and lose farmhalf once the lock names no package.
// runUV runs uv in a directory, and env is the environment build runs in.
func checkPythonBuildFollowsTheLock(t *testing.T, build string, env []string, runUV func(dir string, args ...string) string) {
	t.Helper()
	root := t.TempDir()
	write := func(name, content string) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	lockAndBuild := func() {
		t.Helper()
		runUV(root, "lock")
		cmd := execkit.Command("sh", "-c", build)
		cmd.Dir, cmd.Env = root, env
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("the build %q: %v\n%s", build, err, out)
		}
	}
	imports := func(module string) bool {
		cmd := execkit.Command(filepath.Join(root, ".venv", "bin", "python"), "-c", "import "+module)
		cmd.Dir = t.TempDir()
		return cmd.Run() == nil
	}
	for name, content := range farmPythonFixture() {
		write(name, content)
	}

	lockAndBuild()
	if !imports("farmhalf") || imports("farmmember") {
		t.Errorf("the .venv imports farmhalf = %t and farmmember = %t; want the locked package alone", imports("farmhalf"), imports("farmmember"))
	}

	write("pyproject.toml", "[project]\nname = \"farmfixture\"\nversion = \"0.1.0\"\nrequires-python = \""+farmPythonRequirement+"\"\ndependencies = []\n")
	lockAndBuild()
	if imports("farmhalf") {
		t.Error("farmhalf still imports after it left the lock and the build ran again; want it uninstalled")
	}
}

//lym:only finalize
//lym:watch internal/gatecli/farm*.go internal/gatecli/junit*.go internal/gatecli/counter*.go internal/langtable/*
//lym:watch internal/gatecli/testdata/pythonwheels/* lymnet/farm*/*.go docs/languages/python-hub.md
func TestFarmRunOfAPythonFixtureReadsTheJUnitFileTheFarmReturns(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	uv, err := exec.LookPath("uv")
	if err != nil {
		t.Skip("uv is not on PATH")
	}
	python := requireManagedPython(t, uv)
	index := servePythonIndex(t, farmPythonWheels(t))
	rig := newFarmRig(t)
	// Wheels left in shared caches would hide what the farm is sent, so the test keeps its own caches.
	rig.ownCaches = true
	for name, content := range farmPythonFixture() {
		rig.write(t, name, content)
	}
	// Only a committed file goes through the farm's checkout, which could convert it.
	gitkit.Git(t, rig.prime, "add", "tests/golden.txt", ".gitattributes")
	gitkit.Git(t, rig.prime, "commit", "-m", "fixture golden file")
	uvEnv := []string{
		"UV_PYTHON=" + python, "UV_PYTHON_DOWNLOADS=never", "UV_NO_CONFIG=1", "UV_DEFAULT_INDEX=" + index, "UV_CACHE_DIR=" + t.TempDir(),
	}
	runUV := func(dir string, args ...string) string {
		t.Helper()
		cmd := execkit.Command(uv, args...)
		var stderr bytes.Buffer
		cmd.Dir, cmd.Env, cmd.Stderr = dir, append(os.Environ(), uvEnv...), &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("uv %q in %s: %v\n%s%s", args, dir, err, out, stderr.String())
		}
		return strings.TrimSpace(string(out))
	}
	checkPythonBuildFollowsTheLock(t, pythonHubBuildCommand(t), append(os.Environ(), uvEnv...), runUV)
	runUV(rig.prime, "lock")
	// The listener reads the CPython of the venv at the anchor path as it starts, so the venv is made first.
	runUV(rig.hub.Location.AnchorPath(), "venv", "--relocatable", "--allow-existing", ".venv")
	// The listener is told where this machine's uv keeps its CPython installs.
	rig.listenerEnv = append(slices.Clone(uvEnv), "UV_PYTHON_INSTALL_DIR="+runUV(rig.prime, "python", "dir"))
	setGateKey(t, rig.hub, configengine.LayerDefault, gateslot.LanguagesKey, `{python: {build: {command: "`+pythonHubBuildCommand(t)+`", timeout_min: 10}}}`)
	setGateKey(t, rig.hub, configengine.LayerDefault, "tiers.tier0",
		`{command: ".venv/bin/python -m pytest {targets} {args}", all_targets: tests, counter: pytest, results: junit, shared_build: true, timeout_min: 5}`)
	gate := func(t *testing.T, args ...string) (string, gateslot.RunRecord) {
		t.Helper()
		env := append(slices.Clone(uvEnv), "LANG=nb_NO.UTF-8")
		out, code, err := rig.gate(callEnv(env...), append([]string{"--tier", "0"}, args...)...)
		// The fixture's one failing test fails the tier.
		if err != nil || code != 1 {
			t.Fatalf("gate test %q = exit %d, %v, %s; want exit 1; the run records are %+v", args, code, err, out, rig.records(t))
		}
		records := rig.records(t)
		if len(records) == 0 {
			t.Fatalf("gate test %q exited 1 and left no run record; it printed:\n%s", args, out)
		}
		return out, records[len(records)-1]
	}
	failedTests := func(record gateslot.RunRecord) []string {
		var tests []string
		for _, failure := range record.Failures {
			tests = append(tests, failure.Test)
		}
		return tests
	}
	wantFailed := []string{"tests.test_halving.test_breaks"}

	_, local := gate(t)
	if local.Host != "" || local.Discovered != 2 || local.Passed != 1 || local.Failed != 1 || !slices.Equal(failedTests(local), wantFailed) {
		t.Fatalf("local record = %+v; want one test passed and %q failed on this machine", local, wantFailed)
	}
	rig.startFarm(t)
	rig.awaitProvisioned(t)
	// The test plants a stale wheel under the retired fetch root, which the farm run must remove.
	fetchRoot := farmFetchRoot(rig.hub.Location)
	retiredWheel := filepath.Join(filepath.Dir(fetchRoot), "wheels", "wheels", farmHalfWheel)
	if err := os.MkdirAll(filepath.Dir(retiredWheel), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(retiredWheel, []byte("stale"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, farm := gate(t, "--host", beamsetting.GateHostFarm)

	if farm.Host != rig.machine {
		t.Errorf("the run went to %q; want the farm %s; the gate call printed:\n%s", farm.Host, rig.machine, out)
	}
	if _, err := os.Stat(filepath.Dir(filepath.Dir(retiredWheel))); !os.IsNotExist(err) {
		t.Errorf("stat of the retired fetch root after the farm run = %v; want it removed", err)
	}
	// The sent wheels must stay in the hub's uv-lock wheels directory and in the farm's copy under its disk root.
	// uv-lock's settings name that directory as uv's find-links directory.
	for _, wheels := range []string{
		filepath.Join(fetchRoot, "uv-lock", "wheels"),
		filepath.Join(rig.diskPeers, "*", "deps", "uv-lock", "wheels"),
	} {
		if held, err := filepath.Glob(filepath.Join(wheels, "*.whl")); err != nil || len(held) == 0 {
			t.Errorf("wheels in %s after the farm run = %q, %v; want the sent packages' wheels", wheels, held, err)
		}
	}
	var sent []string
	for _, dependency := range farm.SentDependencies {
		name, _, _ := strings.Cut(dependency, "@")
		sent = append(sent, name)
	}
	slices.Sort(sent)
	if !slices.Equal(sent, farmPythonPackages) {
		t.Errorf("the farm run sent %q; want the packages %q", farm.SentDependencies, farmPythonPackages)
	}
	// The commands differ: the farm's holds the build step and names its own JUnit file, so the comparison leaves them out.
	if farm.RunDir != local.RunDir || farm.Discovered != local.Discovered ||
		farm.Passed != local.Passed || farm.Failed != local.Failed || !slices.Equal(failedTests(farm), wantFailed) {
		t.Errorf("record on the farm = %+v; want the results of the local %+v", farm, local)
	}

	// The console scripts of a .venv that is not relocatable name its interpreter by an absolute path,
	// so a second tier that starts one from the kept build finds it only at the path the build ran at.
	rig.write(t, "tests/test_halving.py", "from halving import halve_all\n\n\ndef test_halves_each_value():\n    assert halve_all([2, 4]) == [1, 2]\n")
	setGateKey(t, rig.hub, configengine.LayerDefault, gateslot.LanguagesKey,
		`{python: {build: {command: "`+strings.Replace(pythonHubBuildCommand(t), " --relocatable", "", 1)+`", timeout_min: 10}}}`)
	setGateKey(t, rig.hub, configengine.LayerDefault, "tiers.tier1",
		`{command: ".venv/bin/pytest {targets} {args}", all_targets: tests, counter: pytest, results: junit, shared_build: true, timeout_min: 5}`)
	rig.awaitIdleFarm(t)

	out, code, err := rig.gate(callEnv(uvEnv...), "--tier", "0", "--tier", "1", "--host", beamsetting.GateHostFarm)

	if err != nil || code != 0 {
		t.Fatalf("gate test of two shared-build tiers = exit %d, %v, %s; want exit 0", code, err, out)
	}
	requireReusedBuild(t, out, 1)
}
