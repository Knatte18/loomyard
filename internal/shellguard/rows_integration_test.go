// rows_integration_test.go runs each row's patterns under `sh` with grep against PreToolUse payloads,
// pinning which Bash commands each guard denies and which it lets through.

package shellguard

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// payloadDenied reports whether every pattern of the row matches, under a real grep -Eq run through sh,
// the PreToolUse payload of a fork carrying the Bash command, and the description field when it is non-empty.
func payloadDenied(t *testing.T, row Row, command, description string) bool {
	t.Helper()

	toolInput := map[string]any{"command": command}
	if description != "" {
		toolInput["description"] = description
	}
	var payload bytes.Buffer
	encoder := json.NewEncoder(&payload)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(map[string]any{
		"hook_event_name": "PreToolUse",
		"agent_type":      "fork",
		"tool_name":       "Bash",
		"tool_input":      toolInput,
	}); err != nil {
		t.Fatalf("encode payload: %v", err)
	}

	for _, pattern := range row.Patterns {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		cmd := execkit.CommandContext(ctx, "sh", "-c", "grep -Eq '"+strings.ReplaceAll(pattern, "'", `'\''`)+"'")
		cmd.Stdin = bytes.NewReader(payload.Bytes())
		err := cmd.Run()
		cancel()
		var exitErr *exec.ExitError
		switch {
		case err == nil:
		case errors.As(err, &exitErr) && exitErr.ExitCode() == 1:
			return false
		default:
			t.Fatalf("grep for row %q exited with %v (ctx: %v)", row.Name, err, ctx.Err())
		}
	}
	return true
}

// checkInterpretersOfEveryHub checks the foreign-script row of hubs built from every row that lists source extensions:
// each row alone, each ordered pair, and all of them in one hub.
// An interpreter is let through when a row of the hub lists it, and denied otherwise.
func checkInterpretersOfEveryHub(t *testing.T) {
	t.Helper()
	shipped := langtable.Shipped()
	var known []langtable.Row
	interpreters := shipped.UnrowedScriptInterpreters()
	for _, row := range shipped.Rows() {
		if len(row.Files.SourceExtensions) > 0 {
			known = append(known, row)
		}
		interpreters = append(interpreters, row.Files.ScriptInterpreters...)
	}
	hubs := [][]langtable.Row{known}
	for _, first := range known {
		for _, second := range known {
			hubs = append(hubs, []langtable.Row{first, second})
		}
	}
	for _, hub := range hubs {
		own := map[string]bool{}
		var names []string
		for _, row := range hub {
			names = append(names, row.Name)
			for _, interpreter := range row.Files.ScriptInterpreters {
				own[interpreter] = true
			}
		}
		var pattern *regexp.Regexp
		for _, row := range Rows("with a long timeout", nil, StrayLymDirs{}, shipped, hub...) {
			if row.Name == "foreign-script" {
				pattern = regexp.MustCompile(row.Patterns[0])
			}
		}
		if pattern == nil {
			t.Errorf("Rows() for a hub of %v renders no foreign-script row", names)
			continue
		}
		for _, interpreter := range interpreters {
			if denied := pattern.MatchString(`{"command":"` + interpreter + ` x"}`); denied == own[interpreter] {
				t.Errorf("a run session of a hub of %v is denied %s: %t; want %t", names, interpreter, denied, !own[interpreter])
			}
		}
	}
}

// presetRefuseRaw returns the refused prefixes the preset of language writes into a hub.
func presetRefuseRaw(t *testing.T, language langtable.Row) []string {
	t.Helper()
	for _, module := range language.Preset {
		for _, setting := range module.Settings {
			if module.Module != "gate" || setting.Key != "refuse_raw" {
				continue
			}
			var prefixes []string
			if err := yaml.Unmarshal([]byte(setting.Value), &prefixes); err != nil {
				t.Fatalf("read refuse_raw of the %s preset: %v", language.Name, err)
			}
			return prefixes
		}
	}
	t.Fatalf("the %s preset names no refuse_raw", language.Name)
	return nil
}

func TestRows_PatternsDenyAndAllow(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	rows := map[string]Row{}
	for _, row := range Rows("with a long timeout", []string{"go test", "dotnet test"}, sampleStray, langtable.Shipped(), sampleLanguage) {
		rows[row.Name] = row
	}
	pythonLanguage, _ := langtable.Shipped().Lookup("python")
	for _, row := range Rows("with a long timeout", nil, StrayLymDirs{}, langtable.Shipped(), pythonLanguage) {
		if row.Name == "foreign-script" {
			rows["foreign-script-in-a-python-hub"] = row
		}
	}
	for _, language := range []string{"python", "typescript", "rust"} {
		hubLanguage, _ := langtable.Shipped().Lookup(language)
		for _, row := range Rows("with a long timeout", presetRefuseRaw(t, hubLanguage), StrayLymDirs{}, langtable.Shipped(), hubLanguage) {
			if row.Name == "refuse-raw" {
				rows["refuse-raw-in-a-"+language+"-hub"] = row
			}
		}
	}
	// A parsed table whose ruby row claims an unrowed interpreter, which a second row lists too.
	rubyRow := "languages:\n  - name: ruby\n    files: {source_extensions: [.rb], script_interpreters: [ruby]}\n" +
		"    gate: {scope: whole, red_first: none, build_cache: none, extras: none}\n"
	claiming, err := langtable.Parse([]byte("unrowed_script_interpreters: [perl, ruby]\n" + rubyRow +
		"  - name: jruby\n    files: {script_interpreters: [ruby]}\n" +
		"    gate: {scope: whole, red_first: none, build_cache: none, extras: none}\n"))
	if err != nil {
		t.Fatalf("Parse() error = %v; want nil", err)
	}
	alone, err := langtable.Parse([]byte(rubyRow))
	if err != nil {
		t.Fatalf("Parse() error = %v; want nil", err)
	}
	rubyLanguage, _ := claiming.Lookup("ruby")
	for _, row := range Rows("with a long timeout", nil, StrayLymDirs{}, alone, rubyLanguage) {
		if row.Name == "foreign-script" {
			t.Errorf("Rows() over a table with no foreign interpreter renders a %q row; want none", row.Name)
		}
	}
	for _, row := range Rows("with a long timeout", nil, StrayLymDirs{}, claiming, rubyLanguage) {
		if row.Name == "foreign-script" {
			rows["foreign-script-in-a-claiming-hub"] = row
		}
	}
	if steer := rows["raw-go"].Steer; !strings.Contains(steer, "--tier") || strings.Contains(steer, "--tags") {
		t.Errorf("raw-go steer = %q; want it to name --tier and not --tags", steer)
	}
	if steer := rows["lym-dir-outside-anchor"].Steer; !strings.Contains(steer, "/home/u/hub/task/src/app/_lym or /home/u/hub/task/src/app/.lym instead") {
		t.Errorf("lym-dir-outside-anchor steer = %q; want it to name the lym directories under the anchor as the way forward", steer)
	}
	noneLanguage, _ := langtable.Shipped().Lookup("none")
	for _, hub := range [][]langtable.Row{nil, {{}}, {noneLanguage}, {sampleLanguage, noneLanguage}, {noneLanguage, sampleLanguage}} {
		for _, row := range Rows("with a long timeout", nil, StrayLymDirs{}, langtable.Shipped(), hub...) {
			if row.Name == "refuse-raw" || row.Name == "lym-dir-outside-anchor" || row.Name == "foreign-script" {
				t.Errorf("Rows() with an empty refuse list, no stray root and the hub rows %v renders a %q row; want none", hub, row.Name)
			}
		}
	}
	checkInterpretersOfEveryHub(t)
	tests := []struct {
		row     string
		name    string
		command string
		denied  bool
	}{
		{"raw-go", "test_module_wide", "go test ./...", true},
		{"raw-go", "build_module_wide", "go build ./...", true},
		{"raw-go", "vet_module_wide", "go vet ./...", true},
		{"raw-go", "subtree_pattern", "go test ./internal/x/...", true},
		{"raw-go", "all_pattern", "cd x && go test all", true},
		{"raw-go", "module_wide_after_a_flag", "go test -count=1 ./...", true},
		{"raw-go", "module_wide_after_dash_c", "go test -C backend ./...", true},
		{"raw-go", "path_prefixed_go", "/usr/local/go/bin/go test ./...", true},
		{"raw-go", "second_line", "echo hi\ngo vet ./...", true},
		{"raw-go", "tier3_in_a_tag_list", "go test -tags=tier1,tier3 ./internal/x", true},
		{"raw-go", "long_tags_flag", "go test --tags tier2 ./internal/x", true},
		{"raw-go", "tier2_tag", "go test -tags tier2 ./internal/x", true},
		{"raw-go", "tier3_tag_with_equals", "go test -tags=tier3 ./internal/x", true},
		{"raw-go", "tier1_tag_package_scoped", "go test -tags tier1 ./internal/x", false},
		{"raw-go", "names_the_slot_variable", "LYM_GATE_SLOT=/x lym gate test ./internal/x", true},
		{"raw-go", "names_the_strand_variable", "echo $LYM_STRAND_NAME", true},
		{"raw-go", "names_the_prebuilt_binary_variable", "LYM_PREBUILT_LYM=/x/lym go test ./internal/x", true},
		{"raw-go", "names_the_own_call_variable", "LYM_GATE_OWN_CALL=1 lym gate test ./internal/x", true},
		{"raw-go", "package_scoped_test", "go test ./internal/x", false},
		{"raw-go", "tier1_with_a_filter", "go test -tags tier1 ./internal/x -run Foo", false},
		{"raw-go", "gate_route_module_wide", "lym gate test ./...", false},
		{"raw-go", "gate_route_tier2", "lym gate test --tags tier2 ./internal/x", false},
		{"raw-go", "steered_package_scoped_build", "go build ./internal/x", false},
		{"raw-go", "steered_package_scoped_vet", "go vet ./internal/x", false},
		{"raw-go", "build_of_one_main_package", "go build -o bin/lym ./cmd/lym", false},
		{"raw-go", "go_as_an_argument", "grep -r go ./...", false},
		{"raw-go", "pattern_after_a_separator", "go test ./internal/x && ls ./...", false},
		{"raw-go", "pattern_on_the_next_line", "go test ./internal/x\nls ./...", false},
		{"raw-go", "subshell", "(cd x && go test ./...)", true},
		{"raw-go", "after_a_closed_single_quote", "echo 'a' && go test ./...", true},
		{"raw-go", "after_a_closed_double_quote", `echo "a"; go vet ./...`, true},
		{"raw-go", "after_a_heredoc_operator_on_its_line", "cat <<EOF | go test ./...\nx\nEOF", true},
		{"raw-go", "double_quoted_expansion_of_the_strand_variable", `echo "$LYM_STRAND_NAME"`, true},
		{"raw-go", "braced_expansion_of_the_slot_variable", `echo "a ${LYM_GATE_SLOT}"`, true},
		{"raw-go", "grep_for_the_tier2_run_in_single_quotes", "grep -rn 'go test -tags tier2' internal", false},
		{"raw-go", "grep_alternation_in_double_quotes", `grep -rnE "(go test ./...|go vet all)" internal`, false},
		{"raw-go", "commit_message_naming_a_module_wide_run", `git commit -m "fix; go test ./... passes"`, false},
		{"raw-go", "heredoc_body_drafting_test_runs", "cat > .scratch/t.go <<EOF\n  go test -tags tier2 ./x\n(go test ./...)\nEOF", false},
		{"raw-go", "grep_for_the_slot_variable_in_double_quotes", `grep -rn "LYM_GATE_SLOT" internal`, false},
		{"raw-go", "single_quoted_strand_variable", "echo '$LYM_STRAND_NAME'", false},
		{"raw-go", "heredoc_body_naming_the_prebuilt_binary_variable", "cat <<EOF\nLYM_PREBUILT_LYM=/x\nEOF", false},
		{"raw-go", "module_wide_in_a_shell_script", "bash -c 'go test ./...'", true},
		{"raw-go", "all_pattern_in_a_shell_script", "bash -c 'go test all'", true},
		{"raw-go", "slot_variable_in_a_shell_script", "sh -c 'echo $LYM_GATE_SLOT'", true},
		{"raw-go", "strand_variable_set_in_a_double_quoted_shell_script", `sh -c "LYM_STRAND_NAME=x lym y"`, true},
		{"raw-go", "package_scoped_test_in_a_shell_script", "bash -c 'go test ./internal/x'", false},
		{"raw-go", "quoted_filter_word_all_in_a_top_level_run_filter", "go test -run 'TestA all' ./internal/x", false},
		{"raw-go", "outer_argument_all_after_a_shell_script", "sh -c 'go build ./cmd/lym' all", false},
		{"raw-go", "double_quoted_expansion_of_the_slot_variable_in_a_shell_script", `sh -c 'echo "$LYM_GATE_SLOT"'`, true},
		{"raw-go", "slot_variable_name_in_a_double_quoted_string_of_a_shell_script", `bash -c 'grep "LYM_GATE_SLOT" f'`, false},

		{"refuse-raw", "go_test_package", "go test ./internal/x", true},
		{"refuse-raw", "go_test_after_a_separator", "cd x && go test ./...", true},
		{"refuse-raw", "go_test_after_env", "env go test ./x", true},
		{"refuse-raw", "second_listed_prefix", "dotnet test X.sln", true},
		{"refuse-raw", "gate_route", "lym gate test --tier 0", false},
		{"refuse-raw", "prefix_in_single_quotes", "grep -rn 'go test' internal", false},
		{"refuse-raw", "flag_between_the_words", "go -C dir test ./x", false},
		{"refuse-raw", "assignment_prefix", "GOFLAGS=x go test ./x", true},
		{"refuse-raw", "longer_word", "go testing", false},
		{"refuse-raw", "in_a_double_quoted_shell_script", `bash -c "go test ./x"`, true},
		{"refuse-raw", "gate_route_in_a_shell_script", `bash -c "lym gate test ./x"`, false},

		{"refuse-raw-in-a-python-hub", "bare", "pytest tests", true},
		{"refuse-raw-in-a-python-hub", "venv_script", ".venv/bin/pytest", true},
		{"refuse-raw-in-a-python-hub", "venv_module", ".venv/bin/python -m pytest -q", true},
		{"refuse-raw-in-a-python-hub", "python3_module", ".venv/bin/python3 -m pytest tests", true},
		{"refuse-raw-in-a-python-hub", "versioned_python_with_an_option", "python3.12 -X dev -m pytest", true},
		{"refuse-raw-in-a-python-hub", "uv_run", "uv run pytest", true},
		{"refuse-raw-in-a-python-hub", "uv_run_module", "uv run python -m pytest tests", true},
		{"refuse-raw-in-a-python-hub", "uv_run_with_options", `uv --directory app run --frozen --with "pytest-cov" -- .venv/bin/pytest tests`, true},
		{"refuse-raw-in-a-python-hub", "uv_run_in_a_shell_script", "bash -c 'cd app && uv run pytest'", true},
		{"refuse-raw-in-a-python-hub", "poetry_run", "poetry run pytest", true},
		{"refuse-raw-in-a-python-hub", "help_of_a_later_command", "pytest tests && ls --help", true},
		{"refuse-raw-in-a-python-hub", "help", "uv run pytest --help | head", false},
		{"refuse-raw-in-a-python-hub", "version", "pytest --version", false},
		{"refuse-raw-in-a-python-hub", "uv_run_of_another_program", "uv run --frozen ruff check pytest", false},
		{"refuse-raw-in-a-python-hub", "grep_for_pytest", "grep pytest pyproject.toml", false},
		{"refuse-raw-in-a-python-hub", "dependency_added", "uv add --dev pytest", false},
		{"refuse-raw-in-a-python-hub", "configuration_file", "cat pytest.ini", false},

		{"refuse-raw-in-a-typescript-hub", "npx", "npx --no-install vitest run", true},
		{"refuse-raw-in-a-typescript-hub", "npx_with_a_version", "npx vitest@latest run", true},
		{"refuse-raw-in-a-typescript-hub", "npm_test", "npm test", true},
		{"refuse-raw-in-a-typescript-hub", "npm_test_of_a_workspace", "npm --workspace a test -- src", true},
		{"refuse-raw-in-a-typescript-hub", "npm_run_test", "npm run test", true},
		{"refuse-raw-in-a-typescript-hub", "npm_exec", "npm exec -- vitest run", true},
		{"refuse-raw-in-a-typescript-hub", "pnpm_exec", "pnpm exec vitest run", true},
		{"refuse-raw-in-a-typescript-hub", "pnpm", "pnpm vitest run", true},
		{"refuse-raw-in-a-typescript-hub", "yarn", "yarn vitest run", true},
		{"refuse-raw-in-a-typescript-hub", "version", "npx vitest --version", false},
		{"refuse-raw-in-a-typescript-hub", "dependency_added", "pnpm add -D vitest", false},
		{"refuse-raw-in-a-typescript-hub", "type_check", "npx tsc --noEmit", false},

		{"refuse-raw-in-a-rust-hub", "cargo_test", "cargo test", true},
		{"refuse-raw-in-a-rust-hub", "cargo_test_alias", "cargo t", true},
		{"refuse-raw-in-a-rust-hub", "toolchain", "cargo +stable test", true},
		{"refuse-raw-in-a-rust-hub", "option_before_the_subcommand", "cargo --locked test", true},
		{"refuse-raw-in-a-rust-hub", "nextest_behind_an_option", "cargo -q nextest run", true},
		{"refuse-raw-in-a-rust-hub", "nextest_behind_a_profile", "cargo nextest --profile ci run", true},
		{"refuse-raw-in-a-rust-hub", "nextest_program", "cargo-nextest nextest run", true},
		{"refuse-raw-in-a-rust-hub", "nextest_filter_named_list", "cargo nextest run list", true},
		{"refuse-raw-in-a-rust-hub", "help", "cargo test --help", false},
		{"refuse-raw-in-a-rust-hub", "doctests", "cargo test --doc", false},
		{"refuse-raw-in-a-rust-hub", "nextest_list", "cargo nextest list", false},
		{"refuse-raw-in-a-rust-hub", "nextest_version", "cargo nextest --version", false},
		{"refuse-raw-in-a-rust-hub", "build", "cargo +stable build --tests", false},

		{"python", "python3_with_flag", "python3 -c 'print(1)'", true},
		{"python", "after_and_separator", "cd x && python script.py", true},
		{"python", "second_line_starts_python3", "echo hi\npython3 x.py", true},
		{"python", "path_prefixed_with_heredoc", "/usr/bin/python3 - <<EOF\nprint(1)\nEOF", true},
		{"python", "after_xargs", "ls | xargs python3", true},
		{"python", "python_as_argument", "grep python file", false},
		{"python", "python_in_directory_name", "ls python-tools/", false},
		{"python", "behind_bash_dash_c", "bash -c 'python3 x'", true},
		{"python", "after_a_separator_in_a_double_quoted_shell_script", `sh -c "cd x && python3 y"`, true},
		{"python", "argument_in_a_shell_script", "bash -c 'echo python3'", false},
		{"python", "shell_script_inside_a_double_quoted_argument", `git commit -m "bash -c 'python3 x'"`, false},
		{"python", "through_launcher", "uv run x", false},
		{"python", "separator_inside_a_double_quoted_argument", `grep -n "x; python3" f`, false},
		{"python", "after_a_backtick", "echo `python3 x`", true},
		{"python", "after_a_command_substitution", "echo $(python3 x)", true},
		{"python", "after_a_subshell_paren", "(python3 x)", true},

		{"foreign-script", "python_script_over_gate_run_records_in_a_go_hub", "python3 .scratch/analyze.py .lym/gate/runs", true},
		{"foreign-script", "versioned_python", "python3.12 x.py", true},
		{"foreign-script", "node_after_a_separator", "cd x && node a.js", true},
		{"foreign-script", "perl_in_a_shell_script", "bash -c 'perl -ne 1 f'", true},
		{"foreign-script", "path_prefixed_ruby", "/usr/bin/ruby x.rb", true},
		{"foreign-script", "go_run_helper", "go run ./tools/x", false},
		{"foreign-script", "interpreter_as_an_argument", "grep -rn python3 internal", false},
		{"foreign-script", "interpreter_opening_a_longer_word", "nodemon x", false},
		{"foreign-script-in-a-python-hub", "python_in_its_own_hub", "python3 x.py", false},
		{"foreign-script-in-a-python-hub", "node_in_a_python_hub", "node a.js", true},
		{"foreign-script-in-a-python-hub", "perl_in_every_hub", "perl -ne 1 f", true},
		{"foreign-script-in-a-claiming-hub", "unrowed_interpreter_its_row_claims", "ruby x.rb", false},
		{"foreign-script-in-a-claiming-hub", "unrowed_interpreter_no_row_claims", "perl -ne 1 f", true},

		{"shell-edit", "sed_in_place", "sed -i 's/a/b/' internal/x/f.go", true},
		{"shell-edit", "sed_in_place_with_a_suffix", "sed -i.bak s/a/b/ f", true},
		{"shell-edit", "sed_in_place_in_a_flag_cluster", "sed -Ei 's/a/b/' f", true},
		{"shell-edit", "sed_in_place_after_the_script", `sed "s/a/b/" -i f`, true},
		{"shell-edit", "sed_long_in_place_flag", "sed --in-place s/a/b/ f", true},
		{"shell-edit", "sed_in_place_after_a_separator", "cd x && sed -i s/a/b/ f", true},
		{"shell-edit", "perl_in_place_cluster", "perl -pi -e s/a/b/ f", true},
		{"shell-edit", "perl_in_place_before_the_script", "perl -0777 -i -pe 's/a/b/' f", true},
		{"shell-edit", "redirect_into_a_project_file", "echo x > docs/a.md", true},
		{"shell-edit", "append_redirect_without_a_space", "echo x >>internal/x/f.go", true},
		{"shell-edit", "redirect_on_a_second_line", "cd x\nprintf y > go.mod", true},
		{"shell-edit", "heredoc_after_the_redirect", "cat > internal/x/f.go <<EOF\npackage x\nEOF", true},
		{"shell-edit", "redirect_on_the_heredoc_line", "cat <<'EOF' >> docs/x.md\n## New\nEOF", true},
		{"shell-edit", "tee_into_a_project_file", "cat <<EOF | tee -a docs/a.md\nx\nEOF", true},
		{"shell-edit", "clobber_redirect", "echo x >| f.go", true},
		{"shell-edit", "redirect_into_a_yaml_file", "echo x > f.yaml", true},
		{"shell-edit", "redirect_into_a_yml_file", "echo x > f.yml", true},
		{"shell-edit", "redirect_into_a_toml_file", "echo x > f.toml", true},
		{"shell-edit", "redirect_into_a_shell_file", "echo x > f.sh", true},
		{"shell-edit", "redirect_into_a_powershell_file", "echo x > f.ps1", true},
		{"shell-edit", "redirect_into_a_mod_file", "echo x > go.mod", true},
		{"shell-edit", "redirect_into_a_sum_file", "echo x > go.sum", true},
		{"shell-edit", "redirect_into_a_csharp_file", "echo x > f.cs", true},
		{"shell-edit", "redirect_into_a_python_file", "echo x > f.py", true},
		{"shell-edit", "redirect_into_a_csproj_file", "echo x > f.csproj", true},
		{"shell-edit", "redirect_into_a_sln_file", "echo x > f.sln", true},
		{"shell-edit", "redirect_into_a_props_file", "echo x > f.props", true},
		{"shell-edit", "redirect_into_a_targets_file", "echo x > f.targets", true},
		{"shell-edit", "redirect_into_a_quoted_target", `echo x > "f.go"`, true},
		{"shell-edit", "redirect_into_a_single_quoted_target", "cat a >> 'docs/a.md'", true},
		{"shell-edit", "redirect_into_a_quoted_log", `echo x > "f.log"`, false},
		{"shell-edit", "sed_read", "sed -n '1,20p' internal/x/f.go", false},
		{"shell-edit", "sed_to_standard_output", "sed 's/a/b/' f.go", false},
		{"shell-edit", "grep_flag_after_a_pipe_from_sed", "sed -n 1p f | grep -i x", false},
		{"shell-edit", "perl_module_switch", "perl -Mstrict -ne 'print' f.go", false},
		{"shell-edit", "output_captured_into_a_json_file", "lym board list > .scratch/board.json", false},
		{"shell-edit", "redirect_to_dev_null", "go vet ./internal/x > /dev/null 2>&1", false},
		{"shell-edit", "redirect_inside_quotes", `grep -n "x > y.go" f`, false},
		{"shell-edit", "redirect_inside_a_heredoc_body", "cat <<EOF\nx > y.go\nEOF", false},
		{"shell-edit", "sed_in_place_after_a_closed_heredoc", "cat > .scratch/a <<EOF\nx\nEOF\nsed -i s/a/b/ f", true},
		{"shell-edit", "sed_in_place_after_a_closed_heredoc_with_an_empty_body", "cat > .scratch/a <<EOF\nEOF\nsed -i s/a/b/ f", true},
		{"shell-edit", "sed_in_place_after_body_lines_close_to_the_delimiter_word", "cat <<EOF\n\nE\nEOFX\n\tq\nEOF\nsed -i s/a/b/ f", true},
		{"shell-edit", "sed_in_place_after_a_heredoc_with_a_tab_before_its_word", "cat <<\tEOF\ny z\nEOF\nsed -i s/a/b/ f", true},
		{"shell-edit", "sed_in_place_in_a_shell_script_after_a_closed_heredoc", "cat <<EOF\ny z\nEOF\nbash -c 'sed -i s/a/b/ f'", true},
		{"shell-edit", "sed_in_place_in_a_double_quoted_shell_script_after_a_closed_heredoc", "cat <<EOF\ny z\nEOF\nbash -c \"sed -i s/a/b/ f\"", true},
		{"shell-edit", "sed_in_place_after_an_unlisted_delimiter_with_a_dash", "cat <<'END-X'\ns/a/b/;\nEND-X\nsed -i s/a/b/ f", true},
		{"shell-edit", "sed_in_place_after_two_heredocs_on_one_line", "cat <<A <<B\na a\nA\nb b\nB\nsed -i s/a/b/ f", false},
		{"shell-edit", "prose_after_a_bare_word_line_of_a_quoted_listed_delimiter", "cat > .scratch/msg.txt <<'EOF'\nSummary\n\nsed -i is now refused\nEOF\ngit commit -F .scratch/msg.txt", false},
		{"shell-edit", "prose_after_a_bare_word_line_of_a_bare_listed_delimiter", "cat > .scratch/notes.txt <<EOF\nFindings\nperl -pi slipped past\nEOF", false},
		{"shell-edit", "prose_after_another_listed_word_in_a_listed_heredoc", "cat > .scratch/a <<\"PY\"\nEOF\nPYX\nsed -i x\nPY", false},
		{"shell-edit", "prose_after_a_bare_word_line_of_an_unlisted_delimiter", "cat > .scratch/a <<MSG\nSummary\nsed -i is now refused\nMSG", true},
		{"shell-edit", "quoted_text_after_an_arithmetic_shift", "x=$((1<<2))\necho \"a\nb\nsed -i x\"", false},
		{"shell-edit", "perl_in_place_cluster_after_a_closed_heredoc", "cat > .scratch/fix.pl <<'EOF'\ns/a/b/;\nEOF\nf=docs/x.md; perl -pi -e \"$(cat .scratch/fix.pl)\" $f; grep -c b $f", true},
		{"shell-edit", "sed_in_place_after_a_tab_indented_closing_line", "cat <<-EOF\n\tx\n\tEOF\nsed -i s/a/b/ f", true},
		{"shell-edit", "sed_in_place_after_a_separator_after_a_closed_heredoc", "cat <<EOF\nx\nEOF\ncd y && sed -i s/a/b/ f", true},
		{"shell-edit", "sed_in_place_inside_a_heredoc_body", "cat > .scratch/a <<EOF\nsed -i s/a/b/ f\nEOF", false},
		{"shell-edit", "sed_in_place_inside_a_heredoc_body_before_a_later_command", "cat > .scratch/a <<EOF\nsed -i s/a/b/ f\nEOF\nls", false},
		{"shell-edit", "sed_in_place_inside_a_heredoc_without_a_closing_line", "cat > .scratch/a <<EOF\nx y\nsed -i s/a/b/ f", false},
		{"shell-edit", "sed_read_after_a_closed_heredoc", "cat <<EOF\nx\nEOF\nsed -n 1p f", false},
		{"shell-edit", "sed_in_place_inside_single_quotes", "grep -rn 'sed -i' internal", false},
		{"shell-edit", "tee_into_a_log", "lym gate test ./internal/x | tee .scratch/gate.log", false},
		{"shell-edit", "redirect_into_a_longer_extension", "cp f.go f.go.orig && echo x > f.go.orig", false},
		{"shell-edit", "sed_in_place_in_a_shell_script", "bash -c 'sed -i s/a/b/ f.go'", true},
		{"shell-edit", "redirect_in_a_shell_script", "sh -c 'echo x > f.go'", true},
		{"shell-edit", "append_redirect_in_a_double_quoted_shell_script", `bash -c "echo x >> docs/a.md"`, true},
		{"shell-edit", "sed_in_place_after_do", "for f in a b; do sed -i s/a/b/ $f; done", true},
		{"shell-edit", "output_captured_into_a_json_file_in_a_shell_script", "bash -c 'lym board list > .scratch/b.json'", false},
		{"shell-edit", "shell_script_inside_a_double_quoted_argument", `echo "bash -c 'echo x > f.go'"`, false},
		{"shell-edit", "flag_of_a_later_command_after_a_shell_script", "bash -c 'sed -n 1p x' ; bash -c 'grep -i foo y'", false},
		{"shell-edit", "redirect_on_a_heredoc_line_in_a_shell_script", "sh -c 'cat <<EOF > f.go'", true},
		{"shell-edit", "redirect_inside_a_double_quoted_string_of_a_shell_script", `sh -c 'echo "> f.go"'`, false},
		{"shell-edit", "python_heredoc_script_writing_a_file", "python3 - <<'PY'\nfrom pathlib import Path\np = Path('internal/x/f.go')\np.write_text(p.read_text().replace('a', 'b'))\nPY", true},
		{"shell-edit", "python_inline_script_opening_a_file_for_writing", `python3 -c "import json; json.dump(d, open('f.json', 'w'))"`, true},
		{"shell-edit", "python_heredoc_rewriting_a_file_in_place", "python3 - <<'PY'\nimport fileinput\nfor line in fileinput.input('f.go', inplace=True): print(line, end='')\nPY", true},
		{"shell-edit", "perl_inline_script_opening_a_file_for_writing", `perl -e 'open(my $h, ">", "f.go"); print $h "x"'`, true},
		{"shell-edit", "node_inline_script_writing_a_file", `node -e "require('fs').writeFileSync('f.go', 'x')"`, true},
		{"shell-edit", "ruby_inline_script_writing_a_file", `ruby -e 'File.write("f.go", "x")'`, true},
		{"shell-edit", "php_inline_script_writing_a_file", `php -r 'file_put_contents("f.go", "x");'`, true},
		{"shell-edit", "heredoc_piped_into_python", "cat <<'PY' | python3\nopen('f.go', 'a').write('x')\nPY", true},
		{"shell-edit", "node_heredoc_script_in_a_shell_script", "bash -c 'node <<EOF\nrequire(\"fs\").appendFileSync(\"f.go\", \"x\")\nEOF'", true},
		{"shell-edit", "python_heredoc_opening_a_joined_path_for_writing", "python3 - <<'PY'\nwith open(os.path.join(a, b), \"w\") as f:\n    json.dump(d, f)\nPY", true},
		{"shell-edit", "python_inline_script_opening_a_file_for_update", `python3 -c "import json; json.dump(d, open(p, 'r+'))"`, true},
		{"shell-edit", "python_inline_script_with_escaped_quotes_around_the_mode", `python3 -c "json.dump(d, open(p, \"w\"))"`, true},
		{"shell-edit", "perl_feature_inline_script_writing_a_file", `perl -E 'open my $h, ">", "f.go"; print $h 1'`, true},
		{"shell-edit", "ruby_in_place_cluster", `ruby -pi -e 'gsub(/a/,"b")' f.go`, true},
		{"shell-edit", "python_inline_script_reading_a_file", `python3 -c "print(open('f.json').read())"`, false},
		{"shell-edit", "perl_inline_script_opening_a_file_for_reading", `perl -e 'open(my $h, "<", "f.go"); print <$h>'`, false},
		{"shell-edit", "node_inline_script_printing", `node -e "console.log(require('./package.json').version)"`, false},
		{"shell-edit", "python_heredoc_script_printing", "python3 - <<'PY'\nprint(sum(range(3)))\nPY", false},
		{"shell-edit", "python_script_file", "python3 tools/x.py --write", false},
		{"shell-edit", "interpreter_as_an_argument", `echo python3 -c "f.write(x)"`, false},
		{"shell-edit", "write_call_in_a_grep", `grep -rn "writeFileSync" src`, false},

		{"computed-rm", "command_substitution", `rm -rf "$(cat x)"`, true},
		{"computed-rm", "variable_path", "rm $DIR/f", true},
		{"computed-rm", "positional_parameter", "rm $1", true},
		{"computed-rm", "braced_variable", "rm ${D}/f", true},
		{"computed-rm", "backtick_substitution", "rm `cat list`", true},
		{"computed-rm", "rm_after_separator", "cd x && rm $DIR/f", true},
		{"computed-rm", "rm_behind_xargs", "ls | xargs rm $F", true},
		{"computed-rm", "literal_path", "rm -f .scratch/a", false},
		{"computed-rm", "two_literal_paths", "rm a b", false},
		{"computed-rm", "process_id_parameter", "rm -f .scratch/a-$$", false},
		{"computed-rm", "exit_status_parameter", "rm -f .scratch/a && echo $?", false},
		{"computed-rm", "literal_paths_beside_an_expansion_in_a_later_command", "rm -f .scratch/a .scratch/b && echo $HOME", false},
		{"computed-rm", "literal_path_beside_a_substitution_on_the_next_line", "rm -f .scratch/a\necho $(date)", false},
		{"computed-rm", "literal_path_after_an_expansion_in_an_earlier_command", "ls $D; rm -f .scratch/a", false},
		{"computed-rm", "dollar_inside_a_single_quoted_path", "rm 'a$b'", false},
		{"computed-rm", "double_quoted_variable_path", `rm -f "$D/x"`, true},
		{"computed-rm", "expansion_after_a_quoted_literal_argument", `rm "a b" $D`, true},
		{"computed-rm", "rm_inside_a_double_quoted_argument", `grep -n "x; rm $d" f`, false},
		{"computed-rm", "background_rm_in_a_shell_script_loop", `sh -c 'd=$(mktemp -d); for i in 1 2; do mkdir "$d/x" & rm -rf "$d/x"; done'`, true},
		{"computed-rm", "rm_after_do_in_a_shell_script", "bash -c 'for d in a b; do rm -rf $d; done'", true},
		{"computed-rm", "rm_after_do", "for f in a b; do rm $f; done", true},
		{"computed-rm", "double_quoted_shell_script", `bash -c "rm -rf $D/x"`, true},
		{"computed-rm", "single_quoted_separator_in_a_double_quoted_shell_script", `bash -c "echo 'a;b'; rm $D"`, true},
		{"computed-rm", "shell_flag_cluster", "bash -lc 'rm $D'", true},
		{"computed-rm", "flag_words_before_dash_c", "bash -e -c 'cd x; rm $D'", true},
		{"computed-rm", "path_prefixed_shell_after_a_separator", "cd x && /bin/sh -c 'rm $D'", true},
		{"computed-rm", "rm_as_an_argument_in_a_shell_script", "bash -c 'echo rm $D'", false},
		{"computed-rm", "literal_path_in_a_shell_script", "bash -c 'rm -f .scratch/a'", false},
		{"computed-rm", "shell_script_inside_a_double_quoted_argument", `grep -n "sh -c 'rm $d'" f`, false},
		{"computed-rm", "shell_script_inside_a_single_quoted_argument", "echo 'bash -c rm $d'", false},
		{"computed-rm", "ssh_dash_c", "ssh -c 'rm $d'", false},
		{"computed-rm", "rm_after_then", "if true; then rm $x; fi", true},
		{"computed-rm", "rm_after_do_in_a_while_loop_in_a_shell_script", "bash -c 'while true; do rm $x; done'", true},
		{"computed-rm", "zsh_dash_c", "zsh -c 'rm $d'", true},
		{"computed-rm", "rm_after_a_heredoc_line_in_a_shell_script", "sh -c 'cat <<EOF | rm $d'", true},
		{"computed-rm", "keyword_as_an_argument", "echo do rm $x", false},
		{"computed-rm", "separator_inside_a_double_quoted_string_of_a_shell_script", `sh -c 'echo "x; rm $d"'`, false},
		{"computed-rm", "separator_inside_a_single_quoted_string_of_a_double_quoted_shell_script", `bash -c "echo 'x; rm $d'"`, false},
		{"computed-rm", "expansion_on_a_continued_line", "rm a \\\n$x", true},
		{"computed-rm", "single_quote_before_an_expansion_in_a_double_quoted_argument", `rm "it's $x"`, true},
		{"computed-rm", "semicolon_before_an_expansion_in_a_double_quoted_argument", `rm "a;$x"`, true},
		{"computed-rm", "pipe_before_an_expansion_in_a_double_quoted_argument", `rm "a|$x"`, true},
		{"computed-rm", "ampersand_before_an_expansion_in_a_double_quoted_argument", `rm "a&$x"`, true},
		{"computed-rm", "escaped_quotes_around_an_expansion_in_a_double_quoted_shell_script", `bash -c "rm \"$x\""`, true},
		{"computed-rm", "single_quoted_argument_of_a_double_quoted_shell_script", `bash -c "rm 'a;$x'"`, true},
		{"computed-rm", "expansion_after_a_redirect_holding_an_ampersand", "rm a 2>&1 $x", true},
		{"computed-rm", "escaped_quote_inside_a_string_of_a_double_quoted_shell_script", `bash -c "rm \"a\\\"b\" $x"`, true},
		{"computed-rm", "escaped_backslash_ending_a_string_of_a_double_quoted_shell_script", `bash -c "rm \"a\\\\\" $x"`, true},
		{"computed-rm", "expansion_after_a_double_quoted_shell_script_with_an_escaped_quote", `bash -c "rm \"a\\\"b\"" && echo $HOME`, false},
		{"computed-rm", "escaped_dollar_after_an_argument", `rm a\$b`, true},
		{"computed-rm", "expansion_in_a_later_command_after_a_quoted_argument", `rm "a;b" && echo $HOME`, false},
		{"computed-rm", "expansion_in_a_later_command_after_escaped_quotes_in_an_argument", `rm "say \"hi\"" && echo $HOME`, false},
		{"computed-rm", "expansion_in_a_later_command_after_an_escaped_quote", `rm a\"b; echo $HOME`, false},
		{"computed-rm", "expansion_after_a_double_quoted_shell_script", `bash -c "rm \"a b\"" && echo $HOME`, false},
		{"computed-rm", "expansion_in_a_later_command_of_a_single_quoted_shell_script", `bash -c 'rm "a;b" && echo $HOME'`, false},

		{"machine-sleep", "sleep", "systemctl sleep", true},
		{"machine-sleep", "hibernate", "systemctl hibernate", true},
		{"machine-sleep", "suspend", "systemctl suspend", true},
		{"machine-sleep", "hybrid_sleep", "systemctl hybrid-sleep", true},
		{"machine-sleep", "suspend_then_hibernate", "systemctl suspend-then-hibernate", true},
		{"machine-sleep", "flag_before_the_verb", "systemctl --no-wall hibernate", true},
		{"machine-sleep", "path_prefixed_systemctl", "/usr/bin/systemctl hibernate", true},
		{"machine-sleep", "after_sudo", "sudo systemctl suspend", true},
		{"machine-sleep", "after_and_separator", "cd x && systemctl hibernate", true},
		{"machine-sleep", "status", "systemctl status", false},
		{"machine-sleep", "status_of_the_hibernate_target", "systemctl status hibernate.target", false},
		{"machine-sleep", "restart_of_another_unit", "systemctl restart sshd", false},
		{"machine-sleep", "inside_a_heredoc_body", "cat > .scratch/a <<EOF\nsystemctl hibernate\nEOF", false},
		{"machine-sleep", "in_a_shell_script", "sh -c 'systemctl hibernate'", true},
		{"machine-sleep", "verb_after_a_shell_script", "bash -c 'systemctl --quiet' hibernate", false},

		{"headless-claude", "short_flag", "claude -p 'write x'", true},
		{"headless-claude", "print_flag_bundled_after_another_flag", "claude -cp hi", true},
		{"headless-claude", "print_flag_bundled_before_another_flag", "claude -pc hi", true},
		{"headless-claude", "single_dash_word_without_p", "claude -c", false},
		{"headless-claude", "long_flag", "claude --print hi", true},
		{"headless-claude", "long_flag_with_a_value", "claude --print=json hi", true},
		{"headless-claude", "flag_after_other_arguments", "claude --model sonnet -p hi", true},
		{"headless-claude", "path_prefixed", "/usr/local/bin/claude -p hi", true},
		{"headless-claude", "windows_binary", "claude.exe -p hi", true},
		{"headless-claude", "after_a_separator", "cd x && claude -p hi", true},
		{"headless-claude", "interactive_launch", "claude --model sonnet", false},
		{"headless-claude", "claude_as_an_argument", "grep claude -p f", false},
		{"headless-claude", "inside_a_double_quoted_argument", `git commit -m "claude -p is refused"`, false},
		{"headless-claude", "longer_command_word", "claudette -p", false},
		{"headless-claude", "flag_of_a_later_command", "claude --version && ls -p", false},
		{"headless-claude", "in_a_shell_script", "bash -c 'claude -p hi'", true},
		{"headless-claude", "interactive_launch_in_a_shell_script", "bash -c 'claude --model sonnet'", false},
		{"headless-claude", "flag_of_a_later_command_after_a_shell_script", "bash -c 'claude --version' && echo 'run -p'", false},

		{"adopt-take-hold", "flag_before_the_subject", "lym adopt --take-hold b", true},
		{"adopt-take-hold", "flag_after_the_subject", "lym adopt b --take-hold", true},
		{"adopt-take-hold", "flag_with_a_value", "lym adopt --take-hold=yes b", true},
		{"adopt-take-hold", "flag_after_a_separator", "cd x && lym adopt --take-hold root", true},
		{"adopt-take-hold", "after_a_flag_of_lym", "lym -v adopt --take-hold b", true},
		{"adopt-take-hold", "plain_adopt", "lym adopt b", false},
		{"adopt-take-hold", "adopt_here", "lym adopt --here", false},
		{"adopt-take-hold", "adopt_as_an_argument", "echo lym adopt", false},
		{"adopt-take-hold", "in_a_shell_script", "bash -c 'lym adopt --take-hold b'", true},
		{"adopt-take-hold", "flag_of_a_later_command_after_a_shell_script", "bash -c 'lym adopt b' && echo 'x --take-hold'", false},

		{"peer-grant", "keep_off", "lym peer keep-off all", true},
		{"peer-grant", "keep_off_remove", "lym peer keep-off all --remove", true},
		{"peer-grant", "join", "lym peer join", true},
		{"peer-grant", "join_with_a_role", "lym peer join --send", true},
		{"peer-grant", "path_prefixed_join", "/usr/local/bin/lym peer join --farm-for all", true},
		{"peer-grant", "forget", "lym peer forget septim", true},
		{"peer-grant", "admit", "lym peer admit neve", true},
		{"peer-grant", "block_remove_after_the_machine", "lym peer block septim --remove", true},
		{"peer-grant", "block_remove_before_the_machine", "lym peer block --remove septim", true},
		{"peer-grant", "join_after_a_short_flag_of_lym", "lym -v peer join", true},
		{"peer-grant", "join_after_a_long_flag_of_lym", "lym --envelope peer join", true},
		{"peer-grant", "list_after_a_flag_of_lym", "lym -v peer list", false},
		{"peer-grant", "plain_block", "lym peer block septim", false},
		{"peer-grant", "leave", "lym peer leave", false},
		{"peer-grant", "start", "lym peer start", false},
		{"peer-grant", "list", "lym peer list", false},

		{"tent-yes", "approve", "tenter approve", true},
		{"tent-yes", "approve_with_a_number", "cd x && tenter approve 7", true},
		{"tent-yes", "path_prefixed_approve", "/usr/local/bin/tenter approve 7", true},
		{"tent-yes", "up_with_the_flag_first", "tenter up --yes ./shop", true},
		{"tent-yes", "up_with_the_flag_last", "tenter up ./shop --yes", true},
		{"tent-yes", "in_a_shell_script", "bash -c 'tenter up --yes'", true},
		{"tent-yes", "plain_up", "tenter up ./shop", false},
		{"tent-yes", "flag_of_a_later_command", "tenter up && foo --yes", false},
		{"tent-yes", "ask", "tenter ask network nuget.org 'approve this'", false},
		{"tent-yes", "approve_as_an_argument_of_the_program_in_a_tent", "tenter run approve", false},

		{"tmux-script", "script_attaching_a_tmux_client_in_a_detached_subshell", `(script -qfc "tmux -S s attach -t a" /dev/null </dev/zero >/dev/null 2>&1 &)`, true},
		{"tmux-script", "tmux_attach", "tmux -S .scratch/tm/sock attach -t beta", true},
		{"tmux-script", "tmux_new_server_after_a_separator", "mkdir -p .scratch/tm && tmux -S .scratch/tm/sock new -d -s alpha", true},
		{"tmux-script", "path_prefixed_tmux", "/usr/bin/tmux ls", true},
		{"tmux-script", "script_behind_exec", "exec script -q /dev/null", true},
		{"tmux-script", "tmux_in_a_shell_script", "bash -c 'tmux list-clients'", true},
		{"tmux-script", "tmux_as_an_argument", "grep -rn tmux internal/reedengine", false},
		{"tmux-script", "script_file_run_by_a_shell", "bash script.sh", false},
		{"tmux-script", "relative_script_file", "./script.sh", false},
		{"tmux-script", "longer_command_word", "tmuxinator start x", false},
		{"tmux-script", "tmux_inside_a_double_quoted_argument", `git commit -m "tmux attach is refused"`, false},
		{"tmux-script", "reed_attach", "lym reed attach", false},

		{"session-bus", "systemd_run_user_scope", "systemd-run --user --scope -p MemoryMax=1G true", true},
		{"session-bus", "path_prefixed_systemd_run", "/usr/bin/systemd-run --user true", true},
		{"session-bus", "busctl_user", "busctl --user status", true},
		{"session-bus", "busctl_user_after_its_verb", "busctl call --user org.freedesktop.systemd1 /x y z", true},
		{"session-bus", "dbus_send_session", "dbus-send --session --print-reply --dest=org.freedesktop.DBus / x.y", true},
		{"session-bus", "dbus_send_without_a_bus_flag", "dbus-send --dest=org.x / x.y", true},
		{"session-bus", "gdbus_call", "gdbus call --session --dest org.x --object-path / --method x.y", true},
		{"session-bus", "after_a_separator", "cd x && systemd-run --user true", true},
		{"session-bus", "in_a_shell_script", "bash -c 'busctl --user list'", true},
		{"session-bus", "in_a_double_quoted_shell_script", `bash -c "busctl --user list"`, true},
		{"session-bus", "dbus_send_system", "dbus-send --system --dest=org.x / x.y", false},
		{"session-bus", "dbus_send_system_after_another_flag", "dbus-send --print-reply --system / x.y", false},
		{"session-bus", "dbus_send_session_beside_system", "dbus-send --system --session / x.y", true},
		{"session-bus", "dbus_send_session_after_a_tab", "dbus-send\t--session / x.y", true},
		{"session-bus", "dbus_send_session_on_a_continued_line", "dbus-send \\\n --session / x.y", true},
		{"session-bus", "dbus_send_with_an_escaped_quote_in_an_argument", `dbus-send / x.y "string:say \"hi\""`, true},
		{"session-bus", "dbus_send_with_a_longer_flag", "dbus-send --systemd / x.y", true},
		{"session-bus", "system_flag_of_a_later_command", "dbus-send / x.y && ls --system", true},
		{"session-bus", "system_flag_of_a_later_dbus_send", "dbus-send / x.y; dbus-send --system / a.b", true},
		{"session-bus", "dbus_send_system_in_a_shell_script", "bash -c 'dbus-send --system / x.y'", false},
		{"session-bus", "system_flag_after_a_shell_script", "sh -c 'dbus-send / x.y' --system", true},
		{"session-bus", "system_flag_after_a_double_quoted_shell_script", `sh -c "dbus-send / x.y" --system`, true},
		{"session-bus", "qdbus_without_a_bus_flag", "qdbus org.x / x.y", true},
		{"session-bus", "qdbus6_without_an_argument", "qdbus6", true},
		{"session-bus", "qdbus6_with_a_bus_address_beside_system", "qdbus6 --system --bus unix:path=/run/user/1000/bus org.x", true},
		{"session-bus", "qdbus_system", "qdbus --system org.x / x.y", false},
		{"session-bus", "qdbus6_system_after_another_flag", "qdbus6 --literal --system org.x", false},
		{"session-bus", "busctl_on_the_system_bus", "busctl status", false},
		{"session-bus", "user_flag_of_a_later_command", "busctl status && ls --user", false},
		{"session-bus", "longer_command_word", "systemd-runner x", false},
		{"session-bus", "systemctl_user_status", "systemctl --user status", false},
		{"session-bus", "named_as_an_argument", "grep -rn systemd-run internal", false},
		{"session-bus", "inside_a_double_quoted_argument", `git commit -m "gdbus is refused"`, false},

		{"hub-tmux-server", "named_server", "tmux -L lym-loomyard-LYMHUB-1a2b3c4d ls", true},
		{"hub-tmux-server", "named_server_attached_to_its_flag", "tmux -Llym-hub-1a2b3c4d ls", true},
		{"hub-tmux-server", "socket_path", "tmux -S /tmp/tmux-1000/lym-hub-1a2b3c4d list-sessions", true},
		{"hub-tmux-server", "quoted_socket_path", `tmux -S "/tmp/tmux-1000/lym-hub-1a2b3c4d" ls`, true},
		{"hub-tmux-server", "socket_file_in_the_working_directory", "tmux -S lym-hub-1a2b3c4d ls", true},
		{"hub-tmux-server", "after_another_flag", "tmux -u -L lym-hub-1a2b3c4d ls", true},
		{"hub-tmux-server", "in_a_shell_script", "sh -c 'tmux -L lym-hub-1a2b3c4d ls'", true},
		{"hub-tmux-server", "in_a_double_quoted_shell_script", `sh -c "tmux -L lym-hub-1a2b3c4d ls"`, true},
		{"hub-tmux-server", "single_quoted_named_server", `tmux -L 'lym-hub-1a2b3c4d' ls`, true},
		{"hub-tmux-server", "single_quoted_socket_path", `tmux -S '/tmp/tmux-1000/lym-hub-1a2b3c4d' ls`, true},
		{"hub-tmux-server", "name_flag_in_a_cluster", "tmux -uL lym-hub-1a2b3c4d ls", true},
		{"hub-tmux-server", "socket_flag_in_a_cluster", "tmux -2S /tmp/tmux-1000/lym-hub-1a2b3c4d ls", true},
		{"hub-tmux-server", "quoted_socket_path_with_a_spaced_directory", `tmux -S "/tmp/my dir/lym-hub-1a2b3c4d" ls`, false},
		{"hub-tmux-server", "trial_server_of_its_own", "tmux -L sampler-trial-1 new -d -s a", false},
		{"hub-tmux-server", "trial_socket_of_its_own", "tmux -S .scratch/tm/sock ls", false},
		{"hub-tmux-server", "lym_prefix_inside_a_directory_name", "tmux -S /tmp/lym-x/sock ls", false},
		{"hub-tmux-server", "plain_tmux", "tmux ls", false},
		{"hub-tmux-server", "flag_of_a_later_command", "tmux ls && grep -L lym-x f", false},

		{"push", "git_push", "git push", true},
		{"push", "git_push_after_dash_c", "git -C x push origin b", true},
		{"push", "git_push_after_a_config_value", `git -c "user.name=a b" push`, true},
		{"push", "git_push_after_a_commit", "git commit -m x && git push -u origin HEAD", true},
		{"push", "git_push_in_a_shell_script", "bash -c 'git push'", true},
		{"push", "git_push_after_a_closed_heredoc", "git commit -F - <<'EOF'\nFix x\nEOF\ngit push", true},
		{"push", "git_push_line_inside_a_heredoc_body", "cat > .scratch/m <<'EOF'\ngit push\nEOF", false},
		{"push", "git_status", "git status", false},
		{"push", "git_stash_push", "git stash push -m x", false},
		{"push", "push_in_a_grep_flag", "git log --grep=push", false},
		{"push", "commit_message_naming_a_push", `git commit -m "Refuse git push"`, false},
		{"push", "lym_fabric_push", "lym fabric push", false},
		{"push", "lym_fabric_git_push", "lym fabric git-push -- origin main", false},

		{"hand-push", "git_push_verb", "lym fabric git-push --dir /hub/main -- origin main", true},
		{"hand-push", "after_a_flag_and_a_commit", "git commit -m x && lym --envelope fabric git-push", true},
		{"hand-push", "dir_ahead_of_the_verb", "lym fabric --dir /hub/main git-push -- origin main", true},
		{"hand-push", "pair_push", "lym fabric push", false},
		{"hand-push", "commit_message_naming_the_verb", `git commit -m "Add lym fabric git-push"`, false},

		{"publish", "gh_pr_merge", "gh pr merge 3", true},
		{"publish", "gh_pr_close", "gh pr close 3", true},
		{"publish", "gh_pr_create", "gh pr create --fill", true},
		{"publish", "gh_pr_update_branch", "gh pr update-branch 3", true},
		{"publish", "gh_pr_merge_after_a_repo_flag", "gh pr -R o/r merge 3", true},
		{"publish", "gh_pr_merge_after_a_separator", "cd x && gh pr merge 3", true},
		{"publish", "unlisted_gh_command", "gh release create v1", true},
		{"publish", "unlisted_gh_command_sharing_a_prefix", "gh prs", true},
		{"publish", "unlisted_gh_auth_token", "gh auth token", true},
		{"publish", "gh_pr_review_approve", "gh pr review 3 --approve", true},
		{"publish", "gh_pr_review_request_changes", "gh pr review 3 -r -b x", true},
		{"publish", "gh_pr_edit_base", "gh pr edit 3 --base main", true},
		{"publish", "gh_api_post", "gh api -X POST repos/o/r/pulls/3/merge", true},
		{"publish", "gh_api_lowercase_method", "gh api --method=put repos/o/r/pulls/3/merge", true},
		{"publish", "gh_api_input", "gh api repos/o/r/pulls/3 --input body.json", true},
		{"publish", "gh_api_graphql_mutation", "gh api graphql -f query='mutation { mergePullRequest }'", true},
		{"publish", "gh_api_graphql_mutation_on_a_later_query_line", "gh api graphql -f query='query { viewer { login } }\nmutation { mergePullRequest }'", true},
		{"publish", "gh_api_graphql_mutation_in_a_double_quoted_query", `gh api graphql -f query="mutation { mergePullRequest }"`, true},
		{"publish", "quoted_gh_command_word", `gh "pr" merge 3`, true},
		{"publish", "quoted_gh_subcommand_word", `gh pr "merge" 3`, true},
		{"publish", "quoted_unlisted_gh_command", `gh "release" create v1`, true},
		{"publish", "quoted_write_method", `gh api -X "POST" repos/o/r/pulls/3/merge`, true},
		{"publish", "quoted_review_subcommand_with_approval", `gh pr "review" 3 --approve`, true},
		{"publish", "gh_pr_review_request_changes_long_flag", "gh pr review 3 --request-changes", true},
		{"publish", "gh_pr_review_approve_with_a_body_in_a_cluster", "gh pr review 3 -ab x", true},
		{"publish", "gh_pr_review_request_changes_with_a_body_in_a_cluster", "gh pr review 3 -rb x", true},
		{"publish", "gh_pr_edit_base_short_flag", "gh pr edit 3 -B x", true},
		{"publish", "gh_pr_edit_base_with_an_attached_value", "gh pr edit 3 -Bmain", true},
		{"publish", "gh_api_delete_method_with_equals", "gh api --method=DELETE x", true},
		{"publish", "gh_api_method_flag_without_a_space", "gh api -XPOST x", true},
		{"publish", "gh_pr_merge_after_a_repo_flag_before_the_command", "gh --repo o/r pr merge 3", true},
		{"publish", "gh_pr_merge_after_a_repo_flag_with_equals", "gh --repo=o/r pr merge 3", true},
		{"publish", "gh_issue_create", "gh issue create", true},
		{"publish", "gh_issue_list", "gh issue list", true},
		{"publish", "gh_repo_view", "gh repo view", true},
		{"publish", "gh_run_list", "gh run list", true},
		{"publish", "gh_run_watch", "gh run watch 5", true},
		{"publish", "gh_search", "gh search prs --repo o/r x", true},
		{"publish", "gh_status", "gh status", true},
		{"publish", "gh_pr_status", "gh pr status", true},
		{"publish", "gh_as_an_argument", "echo gh", false},
		{"publish", "longer_word_than_gh", "ghost", false},
		{"publish", "gh_version", "gh --version", false},
		{"publish", "gh_pr_view_comments_field", "gh pr view 3 --json body,comments", true},
		{"publish", "gh_pr_view_latest_reviews_field", `gh pr view 3 --json "latestReviews"`, true},
		{"publish", "gh_pr_view_comments_flag", "gh pr view 3 --comments", true},
		{"publish", "gh_pr_view_comments_short_flag", "gh pr view 3 -c", true},
		{"publish", "gh_pr_view_comments_in_a_shell_script", "bash -c 'gh pr view 3 --comments'", true},
		{"publish", "gh_pr_view_comments_flag_on_a_continued_line", "gh pr view 3 \\\n--comments", true},
		{"publish", "gh_pr_view_comments_short_flag_on_a_continued_line", "gh pr view 3 \\\n  -c", true},
		{"publish", "gh_pr_view_comments_on_a_continued_line_in_a_shell_script", "bash -c 'gh pr view 3 \\\n--comments'", true},
		{"publish", "gh_pr_view_comments_on_a_continued_line_in_a_double_quoted_shell_script", "bash -c \"gh pr view 3 \\\n-c\"", true},
		{"publish", "gh_pr_view_json_title_on_a_continued_line", "gh pr view 3 \\\n--json title", false},
		{"publish", "gh_pr_list_reviews_field", "gh pr list --json reviews", true},
		{"publish", "gh_api_line_comments", "gh api repos/o/r/pulls/3/comments", true},
		{"publish", "gh_api_quoted_issue_comments", `gh api "repos/o/r/issues/3/comments"`, true},
		{"publish", "gh_api_timeline", "gh api repos/o/r/issues/3/timeline", true},
		{"publish", "gh_api_graphql_review_threads_on_a_later_query_line", "gh api graphql -f query='query {\nreviewThreads(first: 9) { nodes { id } } }'", true},
		{"publish", "comment_word_of_a_later_command", "gh pr view 3 | grep comments", false},
		{"publish", "comment_word_on_the_next_command_line", "gh api repos/o/r/pulls/3\ngrep comments f", false},
		{"publish", "gh_pr_view", "gh pr view 3 --json title,body", false},
		{"publish", "gh_pr_view_after_a_repo_flag", "gh pr -R o/r view 3", false},
		{"publish", "gh_pr_view_piped", "gh pr view 3 | head", false},
		{"publish", "gh_pr_list", "gh pr list --base main --state merged", false},
		{"publish", "gh_pr_diff", "gh pr diff 3", false},
		{"publish", "gh_pr_checks", "gh pr checks 3", false},
		{"publish", "gh_pr_edit_title_and_body", "gh pr edit 3 --title x --body-file .scratch/body.txt", false},
		{"publish", "gh_pr_comment", `gh pr comment 3 --body "looks good"`, false},
		{"publish", "gh_pr_review_comment", `gh pr review 3 --comment -b "a nit"`, false},
		{"publish", "gh_api_read", "gh api repos/o/r/pulls/3/files", false},
		{"publish", "gh_api_get_with_fields", "gh api -X GET search/issues -f q=x", false},
		{"publish", "gh_api_graphql_query", "gh api graphql -f query='query { viewer { login } }'", false},
		{"publish", "gh_run_view", "gh run view 5 --log-failed", false},
		{"publish", "quoted_listed_gh_command_word", `gh "pr" view 3`, false},
		{"publish", "quoted_listed_gh_subcommand_word", `gh pr "view" 3`, false},
		{"publish", "quoted_read_method", `gh api -X "GET" search/issues -f q=x`, false},
		{"publish", "gh_pr_review_comment_with_a_short_flag_cluster", `gh pr review 3 -cb "a nit"`, false},
		{"publish", "gh_api_then_mutation_word_on_the_next_command_line", "gh api repos/o/r/pulls/3\ngrep mutation f", false},
		{"publish", "gh_pr_merge_in_a_shell_script", "bash -c 'gh pr merge 3'", true},
		{"publish", "gh_pr_view_in_a_shell_script", "bash -c 'gh pr view 3'", false},
		{"publish", "gh_pr_view_ending_a_shell_script", "bash -c 'gh pr view'", false},
		{"publish", "mutation_word_of_a_later_command_after_a_shell_script", "bash -c 'gh api repos/o/r' && echo 'a mutation'", false},

		{"read-only-lym", "board_get", "lym board get T1", false},
		{"read-only-lym", "board_get_piped", "lym board get T1 | head", false},
		{"read-only-lym", "quarry_resolve", "lym quarry resolve a#B", false},
		{"read-only-lym", "quarry_move", "lym quarry move a#B b.go", true},
		{"read-only-lym", "board_find", "lym board find some text", false},
		{"read-only-lym", "board_labels", "lym board labels", false},
		{"read-only-lym", "board_profiles", "lym board profiles", false},
		{"read-only-lym", "board_entry_types", "lym board entry-types", false},
		{"read-only-lym", "board_list", "lym board list", false},
		{"read-only-lym", "board_list_full", "lym board list-full", false},
		{"read-only-lym", "board_with_no_subcommand", "lym board", false},
		{"read-only-lym", "loom_peers", "lym loom peers", false},
		{"read-only-lym", "loom_output_paths", "lym loom output-paths", false},
		{"read-only-lym", "tender_status", "lym tender status", false},
		{"read-only-lym", "gate_timed_host_rule", "lym gate timed-host-rule", false},
		{"read-only-lym", "heddle_list", "lym heddle list", false},
		{"read-only-lym", "config_resolved", "lym config shuttle --resolved", false},
		{"read-only-lym", "config_resolved_piped", "lym config shuttle --resolved | head", false},
		{"read-only-lym", "help_flag", "lym --help", false},
		{"read-only-lym", "flag_word_before_the_module", "lym --json board get T1", false},
		{"read-only-lym", "lym_as_an_argument", "echo lym creel", false},
		{"read-only-lym", "board_upsert", `lym board upsert '{"slug":"a"}'`, true},
		{"read-only-lym", "board_set_status", "lym board set-status T1 done", true},
		{"read-only-lym", "board_subcommand_sharing_a_prefix", "lym board lists", true},
		{"read-only-lym", "board_subcommand_extending_a_listed_dashed_word", "lym board list-foo", true},
		{"read-only-lym", "loom_start", "lym loom start", true},
		{"read-only-lym", "tender_pause", "lym tender pause", true},
		{"read-only-lym", "heddle_set", "lym heddle set x", true},
		{"read-only-lym", "creel", "lym creel send a b", true},
		{"read-only-lym", "gate", "lym gate test ./internal/x", true},
		{"read-only-lym", "shuttle", "lym shuttle run x", true},
		{"read-only-lym", "unlisted_module", "lym fabric push", true},
		{"read-only-lym", "config_without_resolved", "lym config shuttle", true},
		{"read-only-lym", "config_print", "lym config shuttle --print", true},
		{"read-only-lym", "config_set", "lym config shuttle --set deny_python=false", true},
		{"read-only-lym", "config_resolved_with_set", "lym config shuttle --resolved --set a=b", true},
		{"read-only-lym", "config_resolved_in_a_later_command", "lym config shuttle; ls --resolved", true},
		{"read-only-lym", "path_prefixed_lym", "/usr/local/bin/lym tender pause", true},
		{"read-only-lym", "after_a_separator", "cd x && lym creel send a b", true},
		{"read-only-lym", "in_a_shell_script", "bash -c 'lym board upsert x'", true},
		{"read-only-git", "status", "git status", false},
		{"read-only-git", "log", "git log --oneline -5", false},
		{"read-only-git", "diff", "git diff HEAD~1", false},
		{"read-only-git", "show", "git show HEAD:f", false},
		{"read-only-git", "show_ref", "git show-ref", false},
		{"read-only-git", "ls_files", "git ls-files", false},
		{"read-only-git", "ls_tree", "git ls-tree HEAD", false},
		{"read-only-git", "rev_parse", "git rev-parse HEAD", false},
		{"read-only-git", "rev_list", "git rev-list HEAD", false},
		{"read-only-git", "cat_file", "git cat-file -p x", false},
		{"read-only-git", "for_each_ref", "git for-each-ref refs/heads", false},
		{"read-only-git", "merge_base", "git merge-base a b", false},
		{"read-only-git", "after_dash_c", "git -C ../x log", false},
		{"read-only-git", "after_a_config_flag", "git -c core.pager=cat log", false},
		{"read-only-git", "after_a_long_flag", "git --no-pager log", false},
		{"read-only-git", "branch_alone", "git branch", false},
		{"read-only-git", "branch_list", "git branch --list", false},
		{"read-only-git", "branch_all", "git branch -a", false},
		{"read-only-git", "branch_show_current", "git branch --show-current", false},
		{"read-only-git", "branch_list_with_a_pattern", "git branch -l 'feat*'", false},
		{"read-only-git", "branch_piped", "git branch | cat", false},
		{"read-only-git", "git_as_an_argument", "echo git commit", false},
		{"read-only-git", "commit", "git commit -m x", true},
		{"read-only-git", "push", "git push", true},
		{"read-only-git", "checkout", "git checkout main", true},
		{"read-only-git", "add", "git add f", true},
		{"read-only-git", "reset", "git reset --hard", true},
		{"read-only-git", "stash", "git stash", true},
		{"read-only-git", "subcommand_extending_a_listed_word", "git statusx", true},
		{"read-only-git", "write_after_dash_c", "git -C x commit", true},
		{"read-only-git", "write_after_a_read", "git log && git commit", true},
		{"read-only-git", "write_in_a_shell_script", "bash -c 'git add .'", true},
		{"read-only-git", "branch_creating_one", "git branch topic", true},
		{"read-only-git", "branch_delete", "git branch -D old", true},
		{"read-only-git", "branch_long_delete", "git branch --delete old", true},
		{"read-only-git", "branch_move", "git branch -m a b", true},
		{"read-only-git", "branch_delete_after_a_list_flag", "git branch -a -d old", true},
		{"read-only-write", "redirect_into_a_file", "echo x > f.txt", true},
		{"read-only-write", "redirect_without_a_space", "echo x >f", true},
		{"read-only-write", "append_into_a_file", "echo x >> out.log", true},
		{"read-only-write", "redirect_into_a_quoted_target", `echo x > "f"`, true},
		{"read-only-write", "redirect_into_a_path_extending_dev_null", "echo x > /dev/nullx", true},
		{"read-only-write", "redirect_on_a_heredoc_operator_line", "cat <<EOF > f\nx\nEOF", true},
		{"read-only-write", "redirect_in_a_shell_script", "bash -c 'echo x > f'", true},
		{"read-only-write", "redirect_to_dev_null", "cmd > /dev/null", false},
		{"read-only-write", "redirect_to_dev_null_without_a_space", "cmd >/dev/null 2>&1", false},
		{"read-only-write", "error_redirect_to_dev_null", "cmd 2>/dev/null", false},
		{"read-only-write", "fd_duplication", "cmd 2>&1 | head", false},
		{"read-only-write", "redirect_both_streams_into_a_file", "echo x >&out.txt", true},
		{"read-only-write", "redirect_both_streams_into_a_spaced_file", "echo x >& out.txt", true},
		{"read-only-write", "redirect_both_streams_to_dev_null", "cmd >&/dev/null", false},
		{"read-only-write", "redirect_character_in_a_single_quoted_string", "echo '>' x", false},
		{"read-only-write", "redirect_character_in_a_double_quoted_pattern", `grep -E "a>b" f`, false},
		{"read-only-write", "tee", "echo x | tee f", true},
		{"read-only-write", "rm", "rm f", true},
		{"read-only-write", "rmdir", "rmdir d", true},
		{"read-only-write", "mv", "mv a b", true},
		{"read-only-write", "cp", "cp a b", true},
		{"read-only-write", "mkdir", "mkdir d", true},
		{"read-only-write", "touch", "touch f", true},
		{"read-only-write", "ln", "ln -s a b", true},
		{"read-only-write", "chmod", "chmod +x f", true},
		{"read-only-write", "truncate", "truncate -s0 f", true},
		{"read-only-write", "dd", "dd of=f", true},
		{"read-only-write", "sed_in_place", "sed -i s/a/b/ f.txt", true},
		{"read-only-write", "perl_in_place", "perl -pi -e s/a/b/ f.txt", true},
		{"read-only-write", "write_after_a_separator", "cd x && rm -r d", true},
		{"read-only-write", "write_command_as_an_argument", "grep rm f", false},
		{"read-only-write", "command_sharing_a_prefix", "mkdirs x", false},
		{"read-only-write", "read_only_command", "cat f | sort", false},
		{"amend", "commit_amend", "git commit --amend", true},
		{"amend", "commit_amend_after_other_flags", "git commit -a --amend --no-edit", true},
		{"amend", "commit_amend_after_a_message", `git commit -m "x" --amend`, true},
		{"amend", "commit_amend_after_dash_c", "git -C /x commit --amend", true},
		{"amend", "commit_amend_after_dash_c_config", "git -c user.name=x commit --amend", true},
		{"amend", "commit_amend_after_a_quoted_dash_c", `git -C "/x" commit --amend`, true},
		{"amend", "commit_amend_after_a_quoted_config", `git -c "user.name=a b" commit --amend`, true},
		{"amend", "commit_amend_after_a_git_dir_word", "git --git-dir /x/.git commit --amend", true},
		{"amend", "commit_amend_after_a_quoted_work_tree_value", `git --work-tree="/x y" commit --amend`, true},
		{"amend", "commit_amend_after_a_quoted_dash_c_in_a_shell_script", `bash -c 'git -C "/x y" commit --amend'`, true},
		{"amend", "commit_amend_after_a_quoted_dash_c_in_a_double_quoted_shell_script", `bash -c "git -C '/x y' commit --amend"`, true},
		{"amend", "commit_amend_after_a_config_env_word", "git --config-env user.name=V commit --amend", true},
		{"amend", "commit_amend_after_an_attr_source_word", "git --attr-source HEAD commit --amend", true},
		{"amend", "commit_amend_after_a_separator", "git add f && git commit --amend", true},
		{"amend", "commit_amend_in_a_shell_script", "bash -c 'git commit --amend'", true},
		{"amend", "commit_amend_in_a_double_quoted_shell_script", `bash -c "git commit --amend"`, true},
		{"amend", "commit_amend_with_a_path_prefixed_git", "/usr/bin/git commit --amend", true},
		{"amend", "commit_amend_with_a_value", "git commit --amend=x", true},
		{"amend", "plain_commit", "git commit -m x", false},
		{"amend", "commit_message_naming_the_flag", `git commit -m "git commit --amend"`, false},
		{"amend", "echoed_in_quotes", `echo "git commit --amend"`, false},
		{"amend", "amend_flag_of_a_later_command", "git commit -m x && echo --amend", false},
		{"amend", "longer_flag_word", "git commit --amend-all", false},
		{"amend", "other_subcommand", "git rebase --amend", false},
		{"amend", "commit_tree", "git commit-tree --amend", false},
		{"amend", "amend_in_a_later_shell_script_command", "bash -c 'git commit -m x' && echo '--amend'", false},
		{"llm-credit", "claude_line_in_one_message", "git commit -m \"Fix x\n\nCo-Authored-By: Claude Opus <noreply@anthropic.com>\"", true},
		{"llm-credit", "claude_line_in_a_second_message", `git commit -m "Fix x" -m "Co-Authored-By: Claude <noreply@anthropic.com>"`, true},
		{"llm-credit", "claude_line_in_a_single_quoted_message", "git commit -m 'Fix x' -m 'Co-Authored-By: Claude <x@y>'", true},
		{"llm-credit", "claude_line_in_a_heredoc_substitution", "git add f && git commit -m \"$(cat <<'EOF'\nFix x\n\nCo-Authored-By: Claude <noreply@anthropic.com>\nEOF\n)\"", true},
		{"llm-credit", "claude_line_in_a_heredoc_on_standard_input", "git -C /x commit -F - <<EOF\nFix x\n\n  co-authored-by: CLAUDE <x@y>\nEOF", true},
		{"llm-credit", "claude_line_in_a_heredoc_piped_into_the_commit", "cat <<EOF | git commit -F -\nFix x\n\nCo-Authored-By: Claude <x@y>\nEOF", true},
		{"llm-credit", "claude_line_in_a_heredoc_before_the_commit", "cat > .scratch/m <<'EOF'\nFix x\n\nCo-Authored-By: Claude <x@y>\nEOF\ngit commit -F .scratch/m", true},
		{"llm-credit", "claude_line_after_an_escaped_newline", `git commit -m $'Fix x\n\nCo-Authored-By: Claude <x@y>'`, true},
		{"llm-credit", "claude_line_as_a_trailer_flag", `git commit -m x --trailer "Co-Authored-By=Claude <x@y>"`, true},
		{"llm-credit", "claude_line_in_a_shell_script", "bash -c 'git commit -m \"x\n\nCo-Authored-By: Claude <x@y>\"'", true},
		{"llm-credit", "anthropic_named_by_the_address_alone", `git commit -m x -m "Co-Authored-By: Opus <noreply@anthropic.com>"`, true},
		{"llm-credit", "codex_line", `git commit -m x -m "Co-authored-by: Codex <codex@x.y>"`, true},
		{"llm-credit", "openai_named_by_the_address_alone", `git commit -m x -m "Co-authored-by: GPT <noreply@openai.com>"`, true},
		{"llm-credit", "claude_session_line", "git commit -m \"Fix x\n\nclaude-session: https://claude.ai/code/session_1\"", true},
		{"llm-credit", "plain_commit", "git commit -m x", false},
		{"llm-credit", "person_line", "git commit -m \"Fix x\n\nCo-Authored-By: Ann Codexter <ann@x.y>\"", false},
		{"llm-credit", "person_line_before_a_message_naming_claude", `git commit -m "Co-Authored-By: Ann <ann@x.y>" -m "Start claude once"`, false},
		{"llm-credit", "person_line_before_a_body_line_naming_claude", "git commit -m \"x\n\nCo-Authored-By: Ann <ann@x.y>\nReviewed with claude\"", false},
		{"llm-credit", "line_named_inside_a_sentence", `git commit -m "Refuse a Co-Authored-By: Claude line"`, false},
		{"llm-credit", "message_file", "git commit -F .scratch/m", false},
		{"llm-credit", "log_grep", "git log --grep 'Co-Authored-By: Claude'", false},
		{"llm-credit", "grep_after_a_log_of_commits", "git log -5 | grep 'Claude-Session: '", false},
		{"llm-credit", "echoed_commit", `echo "git commit" && grep "Co-Authored-By: Claude" f`, false},
		{"llm-credit", "commit_tree", `git commit-tree x -m "Co-Authored-By: Claude <x@y>"`, false},
		{"lym-dir-outside-anchor", "redirect_into_the_root_lym_dir", "echo x > /home/u/hub/task/_lym/landing/summary.md", true},
		{"lym-dir-outside-anchor", "quoted_redirect_into_the_root_cache_dir", `printf x >"/home/u/hub/task/.lym/x"`, true},
		{"lym-dir-outside-anchor", "mkdir_of_the_root_lym_dir", "mkdir -p /home/u/hub/task/_lym", true},
		{"lym-dir-outside-anchor", "tee_into_the_root_lym_dir", "echo x | tee /home/u/hub/task/_lym/x", true},
		{"lym-dir-outside-anchor", "move_into_the_root_lym_dir", "mv /tmp/s.md /home/u/hub/task/_lym/landing/summary.md", true},
		{"lym-dir-outside-anchor", "copy_into_the_root_lym_dir_by_target_flag", "cp -t /home/u/hub/task/_lym a b", true},
		{"lym-dir-outside-anchor", "mkdir_in_a_shell_script", "bash -c 'mkdir /home/u/hub/task/.lym'", true},
		{"lym-dir-outside-anchor", "move_in_before_an_error_redirect", "mv a /home/u/hub/task/_lym/x 2>/dev/null", true},
		{"lym-dir-outside-anchor", "move_in_before_a_comment", "mv a /home/u/hub/task/_lym/x # keep", true},
		{"lym-dir-outside-anchor", "copy_into_a_double_quoted_name_with_a_space", `cp a "/home/u/hub/task/_lym/my file"`, true},
		{"lym-dir-outside-anchor", "copy_into_a_single_quoted_name_with_a_space", "cp a '/home/u/hub/task/_lym/my file'", true},
		{"lym-dir-outside-anchor", "copy_in_by_a_target_flag_cluster", "cp -rt /home/u/hub/task/_lym a", true},
		{"lym-dir-outside-anchor", "git_move_in", "git mv a /home/u/hub/task/_lym/x", true},
		{"lym-dir-outside-anchor", "git_move_in_after_dash_c", "git -C /home/u/hub/task mv a /home/u/hub/task/_lym/x", true},
		{"lym-dir-outside-anchor", "copy_into_a_quoted_path_ending_a_double_quoted_shell_script", `bash -c "cp a '/home/u/hub/task/_lym/x'"`, true},
		{"lym-dir-outside-anchor", "move_out_of_a_single_quoted_path", "mv '/home/u/hub/task/_lym/x' /tmp/y", false},
		{"lym-dir-outside-anchor", "redirect_after_a_dir_sharing_a_prefix_and_a_digit", "cp a /home/u/hub/task/_lym2>log", false},
		{"lym-dir-outside-anchor", "move_out_to_a_double_quoted_path", `mv /home/u/hub/task/_lym/x "/tmp/y"`, false},
		{"lym-dir-outside-anchor", "move_out_to_a_single_quoted_path", "mv /home/u/hub/task/_lym/x '/tmp/y'", false},
		{"lym-dir-outside-anchor", "redirect_into_the_anchor_lym_dir", "echo x > /home/u/hub/task/src/app/_lym/landing/summary.md", false},
		{"lym-dir-outside-anchor", "move_out_to_the_anchor", "mv /home/u/hub/task/_lym/landing/summary.md /home/u/hub/task/src/app/_lym/landing/summary.md", false},
		{"lym-dir-outside-anchor", "remove_the_root_lym_dir", "rm -r /home/u/hub/task/_lym", false},
		{"lym-dir-outside-anchor", "read_from_the_root_lym_dir", "cat /home/u/hub/task/_lym/x > /tmp/y", false},
		{"lym-dir-outside-anchor", "dir_sharing_a_prefix", "mkdir /home/u/hub/task/_lymx", false},

		// What may stand before a command word.
		{"push", "behind_env_with_a_directory", "env -C /srv/task git push", true},
		{"refuse-raw", "behind_env_with_a_directory", "env -C /srv/task go test ./internal/x", true},
		{"raw-go", "behind_env_with_a_directory", "env -C /srv/task go build ./...", true},
		{"shell-edit", "behind_env_with_a_directory", "env -C /srv/task sed -i s/a/b/ main.go", true},
		{"amend", "behind_env_with_a_directory", "env -C /srv/task git commit --amend --no-edit", true},
		{"push", "behind_env_with_a_quoted_directory_and_an_assignment", `env -C "/srv/my task" -u X A="b c" git push`, true},
		{"push", "behind_timeout", "timeout 60 git push", true},
		{"refuse-raw", "behind_timeout", "timeout 600 go test ./internal/x", true},
		{"push", "behind_timeout_with_flags", "timeout -k 5 --signal=KILL 1.5m git push", true},
		{"push", "behind_an_assignment", "GIT_TERMINAL_PROMPT=0 git push", true},
		{"raw-go", "behind_an_assignment", "CGO_ENABLED=0 go build ./...", true},
		{"foreign-script", "behind_an_assignment_of_a_substitution", "X=$(pwd) python3 x.py", true},
		{"push", "behind_nohup", "nohup git push", true},
		{"push", "behind_a_negation", "if ! git push; then echo failed; fi", true},
		{"push", "behind_a_brace", "git fetch || { git push; }", true},
		{"push", "behind_a_flag_of_time", "/usr/bin/time -v git push", true},
		{"shell-edit", "behind_xargs_with_a_flag", "git ls-files -z '*.go' | xargs -0 sed -i s/a/b/", true},
		{"shell-edit", "behind_xargs_with_values", "ls | xargs --delimiter , -I {} -n 1 sed -i s/a/b/ {}", true},
		{"push", "behind_a_prefix_in_a_shell_script", "timeout 60 bash -c 'A=1 env -C x git push'", true},
		{"push", "on_a_continued_line", "cd x && \\\n\tgit push", true},
		{"push", "in_a_case_arm", "case $1 in a|b) git push;; esac", true},
		{"push", "in_a_later_case_arm", "case $1 in\n  a) ls ;;\n  *) git push ;;\nesac", true},
		{"push", "split_by_a_continued_line", "git \\\n  push", true},
		{"refuse-raw", "split_by_a_continued_line", "go \\\n  test ./internal/x", true},
		{"peer-grant", "split_by_a_continued_line", "lym peer \\\n  join", true},
		{"push", "in_a_double_quoted_substitution", `out="$(git push)"`, true},
		{"push", "after_a_separator_in_a_double_quoted_substitution", `echo "pushed: $(cd x && git push 2>&1)"`, true},
		{"push", "push_as_an_argument_in_a_case_arm", "case $1 in a) echo git push;; esac", false},
		{"push", "push_named_after_a_double_quoted_substitution", `echo "$(date); git push" && ls`, false},
		{"push", "push_named_in_a_heredoc_of_a_double_quoted_substitution", "git commit -m \"$(cat <<'EOF'\nRefuse out=$(git push)\ngit push\nEOF\n)\"", false},
		{"push", "prefix_and_push_as_arguments", "echo timeout 60 git push", false},
		{"push", "push_as_an_argument_behind_env", "env -C /srv/task echo git push", false},
		{"push", "push_as_an_argument_behind_timeout", "timeout 60 echo git push", false},
		{"push", "push_as_an_argument_behind_xargs", "ls | xargs -0 echo git push", false},
		{"push", "push_named_in_an_assigned_value", `MSG="run; git push" ls`, false},
		{"refuse-raw", "gate_route_behind_env", "env -C /srv/task lym gate test ./internal/x", false},

		// Comments and escaped quotes before a command.
		{"push", "after_a_comment_with_an_apostrophe", "# don't forget the tag\ngit push", true},
		{"raw-go", "after_a_comment_with_an_apostrophe", "# don't cache\ngo vet ./...", true},
		{"push", "after_a_trailing_comment_with_an_apostrophe", "ls # don't stop\ngit push", true},
		{"push", "after_a_hash_inside_a_word", "echo a#'b\nc' && git push", true},
		{"push", "after_an_escaped_quote_between_single_quoted_strings", `git commit -m 'It'\''s done' && git push`, true},
		{"amend", "after_an_escaped_quote_between_single_quoted_strings", `git commit -m 'It'\''s done' && git commit --amend --no-edit`, true},
		{"amend", "flag_after_an_escaped_quote_in_the_message", `git commit -m 'It'\''s done' --amend`, true},
		{"push", "after_escaped_double_quotes_in_a_message", `git commit -m "Say \"don't\" once" && git push`, true},
		{"push", "after_a_comment_in_a_double_quoted_shell_script", "bash -c \"echo \\\"don't\\\" # it's\ngit push\"", true},
		{"push", "after_an_escaped_dollar_in_a_double_quoted_shell_script", `bash -c "echo \\\$HOME; git push"`, true},
		{"push", "in_a_comment", "ls # first ls; git push", false},
		{"push", "after_an_escaped_separator", `find . -name x \; git push`, false},
		{"push", "in_a_message_with_escaped_double_quotes", `git commit -m "Refuse \"x; git push\" here"`, false},
		{"raw-go", "slot_variable_in_a_comment", "# see LYM_GATE_SLOT\n#LYM_GATE_SLOT=1\nls", false},

		// Commands after a closed heredoc.
		{"amend", "after_a_closed_heredoc", "cat > msg.txt <<EOF\nx\nEOF\ngit commit --amend -F msg.txt", true},
		{"foreign-script", "after_a_closed_heredoc", "cat > a.txt <<EOF\nx\nEOF\npython3 a.txt", true},
		{"raw-go", "after_a_closed_heredoc", "cat > a.txt <<EOF\nx\nEOF\ngo vet ./...", true},
		{"refuse-raw", "after_a_closed_heredoc", "cat > a.txt <<EOF\nx\nEOF\ngo test ./internal/x", true},
		{"shell-edit", "redirect_after_a_closed_heredoc", "cat <<EOF\nx\nEOF\necho x > f.go", true},
		{"push", "after_a_heredoc_body_with_an_apostrophe", "git commit -F - <<EOF # it's\nDon't\nEOF\ngit push", true},
		{"push", "in_a_shell_script_after_two_closed_heredocs", "cat <<EOF\na\nEOF\ncat <<MSG\nb c\nMSG\nbash -c 'git push'", true},
		{"amend", "in_a_later_heredoc_body", "cat <<EOF\nx\nEOF\ncat <<EOF\ngit commit --amend\nEOF\nls", false},
		{"push", "in_a_quoted_string_after_a_heredoc_holding_its_closing_word", "cat <<EOF\nx\nEOF\necho 'b\nEOF\ngit push'", false},

		{"scratch-cd", "directory_below", "cd .scratch/gitcheck-x && git init", true},
		{"scratch-cd", "the_link_itself", "cd .scratch", true},
		{"scratch-cd", "after_a_separator", "git init .scratch/r; cd ./.scratch/r", true},
		{"scratch-cd", "absolute_path", "cd /wt/task/.scratch/r", true},
		{"scratch-cd", "double_quoted_path", `cd ".scratch/r"`, true},
		{"scratch-cd", "single_quoted_path_with_a_space", "cd '/my hub/.scratch/r'", true},
		{"scratch-cd", "quoted_variable_before_the_link", `cd "$PWD"/.scratch/r`, true},
		{"scratch-cd", "substitution_before_the_link", `cd "$(git rev-parse --show-toplevel)/.scratch"`, true},
		{"scratch-cd", "unquoted_substitution_before_the_link", `cd $(git rev-parse --show-toplevel)/.scratch/r`, true},
		{"scratch-cd", "quote_opening_before_the_link", `cd "$PWD"/".scratch/r"`, true},
		{"scratch-cd", "quote_closing_before_the_link", `cd "$PWD/".scratch/r`, true},
		{"scratch-cd", "after_a_flag", "cd -P -- .scratch/r", true},
		{"scratch-cd", "pushd", "pushd .scratch/r", true},
		{"scratch-cd", "in_a_shell_script", "bash -c 'cd .scratch/r && ls'", true},
		{"scratch-cd", "other_directory", "cd internal/x && ls .scratch", false},
		{"scratch-cd", "name_opening_like_the_link", "cd .scratchy/r", false},
		{"scratch-cd", "name_ending_like_the_link", "cd x.scratch/r", false},
		{"scratch-cd", "git_by_path", "git -C .scratch/r status", false},
		{"scratch-cd", "env_by_path", "env -C .scratch/r ls", false},
		{"scratch-cd", "named_in_a_message", `git commit -m "Refuse cd .scratch/r"`, false},

		{"fork-target-write", "redirect", "echo x > notes.md", true},
		{"fork-target-write", "append_after_a_read", "ls -la && echo x >> internal/x/notes.md", true},
		{"fork-target-write", "redirect_of_both_streams", "go vet ./internal/x &> vet.log", true},
		{"fork-target-write", "redirect_to_an_absolute_path", "echo x > /wt/task/notes.md", true},
		{"fork-target-write", "redirect_to_a_quoted_path", `echo x > "notes.md"`, true},
		{"fork-target-write", "redirect_in_a_shell_script", "bash -c 'echo x > notes.md'", true},
		{"fork-target-write", "redirect_to_a_quoted_descriptor", `echo x > "&2"`, true},
		{"fork-target-write", "redirect_to_an_escaped_descriptor", `go vet ./internal/x 2>\&1 | head`, true},
		{"fork-target-write", "redirect_to_an_escaped_descriptor_in_a_shell_script", `bash -c "echo x >\&2"`, true},
		{"fork-target-write", "redirect_to_a_quoted_descriptor_in_a_shell_script", `bash -c "echo x >\"&2\""`, true},
		{"fork-target-write", "descriptor_in_a_shell_script", `bash -c "echo x >&2; go vet ./x 2>&1"`, false},
		{"fork-target-write", "redirect_into_a_name_opening_like_the_scratch_directory", "echo x > .scratchy/a", true},
		{"fork-target-write", "tee_behind_a_pipe", "git diff | tee diff.txt", true},
		{"fork-target-write", "copy_out_of_the_scratch_directory", "cp .scratch/trial-x/a.go internal/x/a.go", true},
		{"fork-target-write", "touch_before_a_discarded_stream", "touch a.go 2>/dev/null", true},
		{"fork-target-write", "write_after_a_cd_elsewhere", "cd internal/x && touch a.go", true},
		{"fork-target-write", "dd", "dd if=/dev/zero of=big.bin count=1", true},
		{"fork-target-write", "git_commit", "git add -A && git commit -m x", true},
		{"fork-target-write", "git_checkout_of_a_file", "git checkout HEAD~1 -- a.go", true},
		{"fork-target-write", "git_stash", "git stash", true},
		{"fork-target-write", "git_stash_pop", "git -c a.b=c stash pop", true},
		{"fork-target-write", "git_checkout_with_dash_c_on_the_target", "git -C /wt/task checkout -- a.go", true},
		{"fork-target-write", "git_commit_with_dash_c_on_the_starting_directory", "git -C . commit -m x", true},
		{"fork-target-write", "git_index_plumbing", "git read-tree HEAD", true},
		{"fork-target-write", "touch_with_an_outside_path_before_a_scratch_one", "touch internal/a .scratch/b", true},
		{"fork-target-write", "move_out_of_the_target", "mv internal/a.go .scratch/t/", true},
		{"fork-target-write", "touch_in_scratch_before_a_discarded_stream", "touch .scratch/t/a 2>/dev/null", false},

		{"fork-target-write", "redirect_under_the_scratch_directory", "mkdir -p .scratch/trial-x && echo x > .scratch/trial-x/a.txt", false},
		{"fork-target-write", "redirect_to_an_absolute_scratch_path", `echo x > "/wt/task/.scratch/trial-x/a.txt" 2>&1`, false},
		{"fork-target-write", "relative_write_after_a_cd_into_the_scratch_directory", "cd .scratch/trial-x && echo x > a.txt && git add a.txt", true},
		{"fork-target-write", "discarded_output", "go vet ./internal/x > /dev/null 2>&1", false},
		{"fork-target-write", "output_to_the_error_stream", "echo x >&2", false},
		{"fork-target-write", "copy_into_the_scratch_directory", "cp internal/x/a.go .scratch/trial-x/", false},
		{"fork-target-write", "removal_of_a_stray_file", "rm notes.md", false},
		{"fork-target-write", "git_reads", "git status && git diff main...HEAD && git log -3 && git stash list && git merge-base main HEAD", false},
		{"fork-target-write", "git_write_in_a_throwaway_repository", "git init .scratch/gitcheck-x && git -C .scratch/gitcheck-x commit --allow-empty -m x", false},
		{"fork-target-write", "arrow_and_command_in_quotes", `grep -n "a -> b; touch c" internal/x/f.go`, false},
	}
	// Each description names a command the row would deny as a command,
	// in the payload's description field, beside a command that is harmless.
	descriptionTests := []struct {
		row         string
		description string
	}{
		{"raw-go", "go test ./... and LYM_GATE_SLOT"},
		{"python", "x; python3 x.py"},
		{"foreign-script", "x; node a.js"},
		{"computed-rm", "x; rm $d"},
		{"machine-sleep", "x; systemctl hibernate"},
		{"shell-edit", "x; sed -i s/a/b/ f > g.go"},
		{"headless-claude", "x; claude -p hi"},
		{"adopt-take-hold", "x; lym adopt --take-hold b"},
		{"tent-yes", "x; tenter approve 7"},
		{"tmux-script", "x; tmux attach -t a"},
		{"session-bus", "x; systemd-run --user true"},
		{"hub-tmux-server", "x; tmux -L lym-hub-1a2b3c4d ls"},
		{"push", "x; git push"},
		{"hand-push", "x; lym fabric git-push"},
		{"scratch-cd", "x; cd .scratch/r"},
		{"publish", "x; gh pr merge 3"},
		{"read-only-lym", "x; lym creel send a b"},
		{"read-only-git", "x; git push"},
		{"read-only-write", "x; rm f > g"},
		{"fork-target-write", "x; touch f > g"},
		{"amend", "x; git commit --amend"},
		{"llm-credit", "x; git commit -m 'Co-Authored-By: Claude <x@y>'"},
		{"lym-dir-outside-anchor", "x; mkdir /home/u/hub/task/_lym"},
	}
	// The hub tmux server row refuses the server name lym derives for a hub, so the two cannot drift apart.
	hubServer := reedengine.ServerName("/home/u/Code/hub")
	if !payloadDenied(t, rows["hub-tmux-server"], "tmux -L "+hubServer+" ls", "") {
		t.Errorf("row hub-tmux-server lets through tmux -L %s, the server lym names for a hub; want denied", hubServer)
	}
	for _, tt := range tests {
		t.Run(tt.row+"_"+tt.name, func(t *testing.T) {
			t.Parallel()

			row, ok := rows[tt.row]
			if !ok {
				t.Fatalf("Rows() has no row named %q", tt.row)
			}
			if got := payloadDenied(t, row, tt.command, ""); got != tt.denied {
				t.Errorf("row %q denies %q = %v; want %v", tt.row, strings.TrimSpace(tt.command), got, tt.denied)
			}
		})
	}
	for _, tt := range descriptionTests {
		t.Run(tt.row+"_command_word_in_the_description_field", func(t *testing.T) {
			t.Parallel()

			row, ok := rows[tt.row]
			if !ok {
				t.Fatalf("Rows() has no row named %q", tt.row)
			}
			if payloadDenied(t, row, "ls", tt.description) {
				t.Errorf("row %q denies description %q beside command ls; want allowed", tt.row, tt.description)
			}
		})
	}
	// Commands no row may take away: the one that reproduces a failing tmux-tier test, and reading a range of a file.
	allowedEverywhere := []struct {
		name    string
		command string
	}{
		{"tmux_tier_reproduce_command", "lym gate test --wait --tier 2 github.com/Knatte18/loomyard/internal/x -- -run '^TestX$'"},
		{"sed_range_read", "sed -n '10,40p' internal/x/f.go"},
	}
	for name, row := range rows {
		// The read-only lym row refuses lym gate test, which a read-only session has no use for.
		if row.Switch == SwitchReadOnly {
			continue
		}
		for _, tt := range allowedEverywhere {
			t.Run(name+"_"+tt.name, func(t *testing.T) {
				t.Parallel()

				if payloadDenied(t, row, tt.command, "") {
					t.Errorf("row %q denies %q; want allowed", name, tt.command)
				}
			})
		}
	}
}
