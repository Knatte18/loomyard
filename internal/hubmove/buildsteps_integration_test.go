// buildsteps_integration_test.go moves a hub that holds what uv and cargo built, and follows the way forward of each.

package hubmove_test

import (
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubmove"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// builtProject is a project whose tool builds a program that stops working when its folder is moved.
type builtProject struct {
	// folder is the project's path in the prime worktree.
	folder string
	files  map[string]string
	// build is the command that builds the project, its tool first.
	build []string
	// output is the folder the tool builds, in the project.
	output string
	// program is the command that runs what was built, run in the project.
	program []string
	// remake is the command the way forward must name after the output is deleted.
	remake []string
}

// builtProjects returns the projects whose tool this machine has, and the tools it does not have.
func builtProjects() (present []builtProject, missing []string) {
	projects := []builtProject{
		{
			folder: "service",
			files: map[string]string{
				"pyproject.toml": "[project]\nname = \"app\"\nversion = \"0.1.0\"\nrequires-python = \">=3.9\"\n\n[project.scripts]\napp = \"app:main\"\n\n" +
					"[build-system]\nrequires = [\"uv_build\"]\nbuild-backend = \"uv_build\"\n",
				"src/app/__init__.py": "def main():\n    print('hello')\n",
			},
			build: []string{"uv", "sync"}, output: ".venv", program: []string{".venv/bin/app"}, remake: []string{"uv", "sync"},
		},
		{
			folder: "engine",
			files: map[string]string{
				"Cargo.toml":  "[package]\nname = \"app\"\nversion = \"0.1.0\"\nedition = \"2021\"\n",
				"src/main.rs": "fn main() { assert!(std::path::Path::new(env!(\"CARGO_MANIFEST_DIR\")).is_dir()); }\n",
			},
			build: []string{"cargo", "build"}, output: "target", program: []string{"target/debug/app"}, remake: []string{"cargo", "build"},
		},
		{
			// Its integration test keeps the program's path, and no code keeps the project's.
			folder: "runner",
			files: map[string]string{
				"Cargo.toml":   "[package]\nname = \"app\"\nversion = \"0.1.0\"\nedition = \"2021\"\n",
				"src/main.rs":  "fn main() {}\n",
				"tests/run.rs": "#[test]\nfn the_program_starts() {\n    assert!(std::process::Command::new(env!(\"CARGO_BIN_EXE_app\")).status().unwrap().success());\n}\n",
			},
			build: []string{"cargo", "test"}, output: "target", program: []string{"cargo", "test"}, remake: []string{"cargo", "build"},
		},
	}
	for _, project := range projects {
		tool := project.build[0]
		if _, err := exec.LookPath(tool); err == nil {
			present = append(present, project)
		} else if !slices.Contains(missing, tool) {
			missing = append(missing, tool)
		}
	}
	return present, missing
}

//lym:watch internal/hubmove/*.go internal/langtable/*
func TestMove_NamesEachBuildFolderThatWorksOnlyInTheOldPlace(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	projects, missing := builtProjects()
	if len(projects) == 0 {
		t.Skip("neither uv nor cargo is on PATH")
	}
	// Each tool has a subtest on every machine, which is skipped where the projects of the tool are left out.
	// The test's own body checks the projects, so a run of one such subtest covers them.
	for _, tool := range []string{"uv", "cargo"} {
		t.Run(tool, func(t *testing.T) {
			t.Parallel()
			if slices.Contains(missing, tool) {
				t.Skipf("%s is not on PATH", tool)
			}
		})
	}
	account, err := user.Current()
	if err != nil {
		t.Fatalf("read this machine's user: %v", err)
	}
	// The test home holds no Rust toolchain, so rustup is told where the user's are.
	env := append(os.Environ(), "UV_OFFLINE=1", "UV_NO_CONFIG=1", "UV_PYTHON_DOWNLOADS=never", "UV_CACHE_DIR="+t.TempDir(),
		"RUSTUP_HOME="+filepath.Join(account.HomeDir, ".rustup"), "CARGO_HOME="+t.TempDir(), "CARGO_NET_OFFLINE=true")
	run := func(dir string, command ...string) error {
		cmd := execkit.Command(command[0], command[1:]...)
		cmd.Dir, cmd.Env = dir, env
		out, err := cmd.CombinedOutput()
		t.Logf("%q in %s: %v\n%s", command, dir, err, out)
		return err
	}

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	prime := filepath.Base(h.PrimeWorktree())
	// docs is an environment that the way forward's command does not make, and empty where uv is missing.
	docs := ""
	for _, project := range projects {
		dir := filepath.Join(h.PrimeWorktree(), project.folder)
		for name, content := range project.files {
			filekit.Write(t, filepath.Join(dir, name), content)
		}
		if err := run(dir, project.build...); err != nil {
			t.Fatalf("build %s: %v", project.folder, err)
		}
		if err := run(dir, project.program...); err != nil {
			t.Fatalf("the program of %s before the move: %v", project.folder, err)
		}
		if project.build[0] == "uv" {
			docs = filepath.Join(project.folder, "venv-docs")
			if err := run(dir, "uv", "venv", "venv-docs"); err != nil {
				t.Fatalf("make a second environment: %v", err)
			}
			// A relocatable environment without a package of the project works in any place, so no move names it.
			if err := run(dir, "uv", "venv", "--relocatable", "relocatable"); err != nil {
				t.Fatalf("make a relocatable environment: %v", err)
			}
		}
	}
	parent, outside := realTempDir(t), realTempDir(t)
	moved := filepath.Join(parent, filepath.Base(h.Path))
	hubforge.RegisterTeardown(t, moved)
	deps := hubmove.Deps{ServerAnswers: func(string, string) (bool, error) { return false, nil }, Steps: hubmove.Steps()}
	request := hubmove.Request{Hub: h.Path, NewParent: parent, Cwd: outside}

	report, err := hubmove.Move(request, deps)

	if err != nil {
		t.Fatalf("Move() = %v; want the stopped hub moved", err)
	}
	wayForward := map[string]string{}
	for _, left := range report.Left {
		wayForward[left.What] = left.WayForward
	}
	wantLeft := len(projects)
	if docs != "" {
		wantLeft++
		folder := filepath.Join(moved, prime, docs)
		want := "remove what was built in the folder " + folder + ", the whole folder only when it holds nothing else, " +
			"then make it anew the way the project makes it"
		if got := wayForward[folder]; got != want {
			t.Errorf("way forward of %s = %q; want %q", folder, got, want)
		}
		if err := run(filepath.Dir(folder), "uv", "venv", "--clear", "venv-docs"); err != nil {
			t.Fatalf("make the second environment anew: %v", err)
		}
	}
	if len(report.Left) != wantLeft {
		t.Errorf("left = %+v; want %d entries", report.Left, wantLeft)
	}
	for _, project := range projects {
		dir := filepath.Join(moved, prime, project.folder)
		output := filepath.Join(dir, project.output)
		if err := run(dir, project.program...); err == nil {
			t.Errorf("the program of %s works after the move; want this test to hold a project that a move breaks", project.folder)
		}
		want := "delete the folder " + output + ", then run `" + project.remake[0] + " " + project.remake[1] + "` in " + dir +
			", with the options the folder was built with, or run the project's own build step for it"
		if got := wayForward[output]; got != want {
			t.Errorf("way forward of %s = %q; want %q", output, got, want)
		}
		if err := os.RemoveAll(output); err != nil {
			t.Fatalf("delete %s: %v", output, err)
		}
		if err := run(dir, project.remake...); err != nil {
			t.Errorf("the way forward of %s: %v", project.folder, err)
		}
		if err := run(dir, project.program...); err != nil {
			t.Errorf("the program of %s after its way forward: %v; want it to work", project.folder, err)
		}
	}
	again, err := hubmove.Move(request, deps)
	if err != nil {
		t.Fatalf("the same Move() again = %v; want the mended hub accepted", err)
	}
	requireChanged(t, again, nil)
}
