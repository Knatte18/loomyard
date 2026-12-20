package tenting_test

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

func TestPolicyFingerprint(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	// writePolicy writes files, by slash path, into a fresh config directory and answers its path.
	// Nil files leave the directory absent.
	writePolicy := func(t *testing.T, files map[string]string) string {
		t.Helper()
		dir := filepath.Join(t.TempDir(), lymdirs.TenterConfigDirName)
		if files != nil {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatalf("create the config directory: %v", err)
			}
		}
		for name, content := range files {
			path := filepath.Join(dir, filepath.FromSlash(name))
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatalf("create the directory of %s: %v", name, err)
			}
			if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
				t.Fatalf("write %s: %v", name, err)
			}
		}
		return dir
	}
	digestOf := func(t *testing.T, dir string) string {
		t.Helper()
		got, err := tenting.PolicyFingerprint(dir)
		if err != nil {
			t.Fatalf("PolicyFingerprint() error = %v", err)
		}
		return got
	}
	fingerprintOf := func(t *testing.T, files map[string]string) string {
		t.Helper()
		return digestOf(t, writePolicy(t, files))
	}
	base := map[string]string{"grants.yaml": "grants: {}\n", "rules/net.yaml": "allow: []\n"}
	tests := []struct {
		name     string
		files    map[string]string
		wantSame bool
	}{
		{"TheSameContentInAnotherDirectory", maps.Clone(base), true},
		{"AChangedFile", map[string]string{"grants.yaml": "grants: {web: true}\n", "rules/net.yaml": "allow: []\n"}, false},
		{"AnAddedFile", map[string]string{"grants.yaml": "grants: {}\n", "rules/net.yaml": "allow: []\n", "notes.md": ""}, false},
		{"ARemovedFile", map[string]string{"grants.yaml": "grants: {}\n"}, false},
		{"ARenamedFile", map[string]string{"grants.yaml": "grants: {}\n", "rules/web.yaml": "allow: []\n"}, false},
	}
	want := fingerprintOf(t, base)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fingerprintOf(t, tt.files); (got == want) != tt.wantSame {
				t.Errorf("PolicyFingerprint() = %s against %s for the base; want the same digest: %v", got, want, tt.wantSame)
			}
		})
	}

	t.Run("ALinkToTheConfigDirectoryIsFollowed", func(t *testing.T) {
		t.Parallel()
		link := filepath.Join(t.TempDir(), lymdirs.TenterConfigDirName)
		if err := os.Symlink(writePolicy(t, base), link); err != nil {
			t.Fatalf("link the config directory: %v", err)
		}
		if got := digestOf(t, link); got != want {
			t.Errorf("PolicyFingerprint() of a link to the base = %s; want %s", got, want)
		}
	})

	t.Run("AMissingDirectoryReadsAsAnEmptyOne", func(t *testing.T) {
		t.Parallel()
		// The SHA-256 digest of no bytes.
		const emptyDigest = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
		for _, files := range []map[string]string{nil, {}} {
			if got := fingerprintOf(t, files); got != emptyDigest {
				t.Errorf("PolicyFingerprint() of %v = %s; want %s", files, got, emptyDigest)
			}
		}
	})
}

func TestConfinement_OutdatedAgentPolicyWayForward(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const hubFile = "the hub's _tenter/grants.yaml"
	tests := []struct {
		name      string
		configDir string
		wantHub   bool
	}{
		{"InAHubItNamesTheHubsGrantsFile", "/hub/_board/_tenter", true},
		{"OutsideAHubItNamesNoHubFile", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			confinement := tenting.Confinement{ConfigDir: tt.configDir}

			got := confinement.OutdatedAgentPolicyWayForward()

			if strings.Contains(got, hubFile) != tt.wantHub {
				t.Errorf("OutdatedAgentPolicyWayForward() = %q; want it to name %q: %v", got, hubFile, tt.wantHub)
			}
			for _, part := range []string{confinement.GrantsFile(), confinement.ApproveLine()} {
				if !strings.Contains(got, part) {
					t.Errorf("OutdatedAgentPolicyWayForward() = %q; want it to hold %q", got, part)
				}
			}
		})
	}
}

func TestConfinement_Line(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		confinement tenting.Confinement
		line        string
		env         []string
		want        string
	}{
		{"ZeroLeavesTheLineAlone", tenting.Confinement{}, "go test ./x", []string{"A=1"}, "go test ./x"},
		{"RunsTheLineThroughShInsideTenter", tenting.Confinement{Tenter: "/opt/bin/lym"}, "A=1 claude 'go'", nil, `'/opt/bin/lym' tenter run -- 'sh' -c 'A=1 claude '\''go'\'''`},
		{
			"SetsTheEntriesInsideTenterByNameAlone",
			tenting.Confinement{Tenter: "/opt/bin/lym"},
			"go test ./x",
			[]string{"FEED_TOKEN=secret", "EMPTY=", "a;b=1"},
			`'/opt/bin/lym' tenter run -- 'env' FEED_TOKEN="$FEED_TOKEN" EMPTY="$EMPTY" 'sh' -c 'go test ./x'`,
		},
		{
			"SetsTheConfigDirForTenterAlone",
			tenting.Confinement{Tenter: "/opt/bin/lym", ConfigDir: "/srv/policy/gate"},
			"go test ./x",
			nil,
			`TENTER_CONFIG_DIR='/srv/policy/gate' '/opt/bin/lym' tenter run -- 'sh' -c 'go test ./x'`,
		},
		{
			"SetsEachPlaceholderInNameOrder",
			tenting.Confinement{Tenter: "/opt/bin/lym", Values: map[string]string{"worktree": "/w/it's", "bolt": "/h/checkout"}},
			"claude",
			nil,
			`'/opt/bin/lym' tenter run --set 'bolt=/h/checkout' --set 'worktree=/w/it'\''s' -- 'sh' -c 'claude'`,
		},
		{"LabelsTheStart", tenting.Confinement{Tenter: "/opt/bin/lym", Label: "hub/w"}, "claude", nil, `'/opt/bin/lym' tenter run --label 'hub/w' -- 'sh' -c 'claude'`},
		{
			"LabelsAPaneStartWithTheStrandItsShellHolds",
			tenting.Confinement{Tenter: "/opt/bin/lym", Values: map[string]string{"bolt": "/h"}, Label: "hub/w", PaneStrand: true},
			"claude",
			nil,
			`'/opt/bin/lym' tenter run --set 'bolt=/h' --label 'hub/'"${LYM_STRAND_NAME}" -- 'sh' -c 'claude'`,
		},
		{
			"LabelsAPaneStartOfALongHubNameWithoutItsStrand",
			tenting.Confinement{Tenter: "/opt/bin/lym", Label: strings.Repeat("h", 128) + "/w", PaneStrand: true},
			"claude",
			nil,
			`'/opt/bin/lym' tenter run --label '` + strings.Repeat("h", 128) + `/w' -- 'sh' -c 'claude'`,
		},
		{"MarksASessionInsideTenter", tenting.Confinement{Tenter: "/opt/bin/lym", Session: true}, "claude", nil, `'/opt/bin/lym' tenter run -- 'env' 'LYM_TENTED=1' 'sh' -c 'claude'`},
		{
			"MarksASessionBeforeItsEntries",
			tenting.Confinement{Tenter: "/opt/bin/lym", Session: true},
			"claude",
			[]string{"FEED_TOKEN=secret"},
			`'/opt/bin/lym' tenter run -- 'env' 'LYM_TENTED=1' FEED_TOKEN="$FEED_TOKEN" 'sh' -c 'claude'`,
		},
		{
			"SetsItsOwnVariablesWithTheirValuesAndRemovesEmptyOnesFirst",
			tenting.Confinement{Tenter: "/opt/bin/lym", Session: true, Env: map[string]string{"QUIET": "1", "HOME_DIR": ""}},
			"claude",
			[]string{"FEED_TOKEN=secret"},
			`'/opt/bin/lym' tenter run -- 'env' '-u' 'HOME_DIR' 'LYM_TENTED=1' 'QUIET=1' FEED_TOKEN="$FEED_TOKEN" 'sh' -c 'claude'`,
		},
		{
			"DropsAnEntryATentSettingSets",
			tenting.Confinement{Tenter: "/opt/bin/lym", Env: map[string]string{"GOCACHE": "/c"}, TentNames: []string{"GOCACHE"}},
			"go test ./x",
			[]string{"GOCACHE=/host", "A=1"},
			`'/opt/bin/lym' tenter run -- 'env' 'GOCACHE=/c' A="$A" 'sh' -c 'go test ./x'`,
		},
		{
			"WritesALiteralPathInPlaceOfTheShells",
			tenting.Confinement{Tenter: "/opt/bin/lym", PathPrefix: "/shim/x", OuterPath: "/usr/bin"},
			"go test ./x",
			nil,
			`'/opt/bin/lym' tenter run -- 'env' 'PATH=/shim/x:/usr/bin' 'sh' -c 'go test ./x'`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.confinement.LineWithEnv(shell.Posix(), tt.line, tt.env); got != tt.want {
				t.Errorf("LineWithEnv(%q, %q) = %q; want %q", tt.line, tt.env, got, tt.want)
			}
		})
	}
}

// TestShimLine pins the pane line of a session with the git shim and no tenter.
func TestShimLine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	env := map[string]string{"LYM_WORKTREE": "/w/it's", "LYM_GIT_SHIM_DIR": "/shim/x"}
	const line = "claude --resume 's1'"
	const want = `'env' 'LYM_GIT_SHIM_DIR=/shim/x' 'LYM_WORKTREE=/w/it'\''s' 'PATH=/shim/x':"$PATH" 'sh' -c 'claude --resume '\''s1'\'''`

	got := tenting.ShimLine(shell.Posix(), env, "/shim/x", line)

	if got != want {
		t.Errorf("ShimLine(%q) = %q; want %q", line, got, want)
	}
}

func TestUnwrap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		line        string
		want        string
		wantWrapped bool
	}{
		{"ALineWithNoStartIsUnchanged", "claude --resume 's1'", "claude --resume 's1'", false},
		{"ReadsTheQuotedLine", `'/opt/bin/lym' tenter run -- 'sh' -c 'A=1 claude '\''go'\'''`, "A=1 claude 'go'", true},
		{"ReadsTheShapeWithoutTheVerb", `'/opt/bin/tenter' run -- 'sh' -c 'A=1 claude '\''go'\'''`, "A=1 claude 'go'", true},
		{
			"SkipsTheConfigDirAndThePlaceholders",
			`TENTER_CONFIG_DIR='/srv/policy' '/opt/bin/lym' tenter run --set 'bolt=/h' --set 'worktree=/w/it'\''s' -- 'sh' -c 'claude'`,
			"claude",
			true,
		},
		{
			"SkipsTheConfigDirAndThePlaceholdersWithoutTheVerb",
			`TENTER_CONFIG_DIR='/srv/policy' '/opt/bin/tenter' run --set 'bolt=/h' --set 'worktree=/w/it'\''s' -- 'sh' -c 'claude'`,
			"claude",
			true,
		},
		{
			"SkipsThePlaceholdersAndThePaneLabel",
			`'/opt/bin/lym' tenter run --set 'bolt=/h' --label 'hub/'"${LYM_STRAND_NAME}" -- 'sh' -c 'claude'; exit`,
			`claude; exit`,
			true,
		},
		{
			"ReadsPastTheVariablesSetInside",
			`'/opt/bin/lym' tenter run --set 'worktree=/w' -- 'env' 'LYM_TENTED=1' 'GOFLAGS=-mod=mod' 'sh' -c 'claude'`,
			"claude",
			true,
		},
		{
			"ReadsPastTheVariablesRemovedInside",
			`'/opt/bin/lym' tenter run --set 'account_dir=/h/.claude' -- 'env' '-u' 'HOME_DIR' 'LYM_TENTED=1' 'QUIET=1' 'sh' -c 'claude'`,
			"claude",
			true,
		},
		{
			"KeepsWhatRunsAfterTenter",
			`'/opt/bin/lym' tenter run -- 'sh' -c 'claude'; : > '/r/m'; 'lym' reed remove --name "$LYM_STRAND_NAME" --detach; exit`,
			`claude; : > '/r/m'; 'lym' reed remove --name "$LYM_STRAND_NAME" --detach; exit`,
			true,
		},
		{
			"ReadsTheShimShapeAndKeepsWhatRunsAfterIt",
			`'env' 'LYM_GIT_SHIM_DIR=/shim/x' 'LYM_WORKTREE=/w/it'\''s' 'PATH=/shim/x':"$PATH" 'sh' -c 'claude --resume '\''s1'\'''; exit`,
			`claude --resume 's1'; exit`,
			true,
		},
		{"AnEnvLineWithNoInnerShellIsNoStart", `'env' 'A=1' claude`, `'env' 'A=1' claude`, false},
		{"AnUnclosedQuoteIsNoStart", `'/opt/bin/lym' tenter run -- 'sh' -c 'claude`, `'/opt/bin/lym' tenter run -- 'sh' -c 'claude`, false},
		{
			"AStartAfterAnotherCommandIsNoStart",
			`touch x; '/opt/bin/lym' tenter run -- 'sh' -c 'claude'`,
			`touch x; '/opt/bin/lym' tenter run -- 'sh' -c 'claude'`,
			false,
		},
		{
			"AnotherVerbIsNoStart",
			`'/opt/bin/lym' reed run -- 'sh' -c 'claude'`,
			`'/opt/bin/lym' reed run -- 'sh' -c 'claude'`,
			false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, wrapped := tenting.Unwrap(tt.line)
			if got != tt.want || wrapped != tt.wantWrapped {
				t.Errorf("Unwrap(%q) = %q, %v; want %q, %v", tt.line, got, wrapped, tt.want, tt.wantWrapped)
			}
		})
	}
}

func TestConfinement_Argv(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		confinement tenting.Confinement
		env         map[string]string
		wantProgram string
		wantArgs    []string
	}{
		{"ZeroLeavesTheProgramAlone", tenting.Confinement{}, map[string]string{"CLAUDE_CONFIG_DIR": "/a"}, "/usr/bin/claude", []string{"--continue"}},
		{"RunsTheProgramUnderTenterRun", tenting.Confinement{Tenter: "/opt/bin/lym"}, nil, "/opt/bin/lym", []string{"tenter", "run", "--", "/usr/bin/claude", "--continue"}},
		{
			"SetsTheEnvironmentInsideTenter",
			tenting.Confinement{Tenter: "/opt/bin/lym"},
			map[string]string{"CLAUDE_CONFIG_DIR": "/a", "X": ""},
			"/opt/bin/lym",
			[]string{"tenter", "run", "--", "env", "-u", "X", "CLAUDE_CONFIG_DIR=/a", "/usr/bin/claude", "--continue"},
		},
		{
			"SetsEachPlaceholder",
			tenting.Confinement{Tenter: "/opt/bin/lym", Values: map[string]string{"worktree": "/w"}},
			nil,
			"/opt/bin/lym",
			[]string{"tenter", "run", "--set", "worktree=/w", "--", "/usr/bin/claude", "--continue"},
		},
		{
			"LabelsTheStartWithTheLabelAsItStands",
			tenting.Confinement{Tenter: "/opt/bin/lym", Values: map[string]string{"worktree": "/w"}, Label: "hub/w", PaneStrand: true},
			nil,
			"/opt/bin/lym",
			[]string{"tenter", "run", "--set", "worktree=/w", "--label", "hub/w", "--", "/usr/bin/claude", "--continue"},
		},
		{
			"MarksASession",
			tenting.Confinement{Tenter: "/opt/bin/lym", Session: true},
			map[string]string{"X": ""},
			"/opt/bin/lym",
			[]string{"tenter", "run", "--", "env", "-u", "X", "LYM_TENTED=1", "/usr/bin/claude", "--continue"},
		},
		{
			"SetsItsOwnVariablesUnderTheCallersEntries",
			tenting.Confinement{Tenter: "/opt/bin/lym", Env: map[string]string{"CLAUDE_CONFIG_DIR": "/a", "QUIET": "1"}},
			map[string]string{"CLAUDE_CONFIG_DIR": ""},
			"/opt/bin/lym",
			[]string{"tenter", "run", "--", "env", "-u", "CLAUDE_CONFIG_DIR", "QUIET=1", "/usr/bin/claude", "--continue"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			program, args := tt.confinement.Argv("/usr/bin/claude", []string{"--continue"}, tt.env)
			if program != tt.wantProgram || !slices.Equal(args, tt.wantArgs) {
				t.Errorf("Argv(%v) = %q, %q; want %q, %q", tt.env, program, args, tt.wantProgram, tt.wantArgs)
			}
		})
	}
}

func TestForAgent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	worktree := t.TempDir()
	if err := os.Mkdir(filepath.Join(worktree, ".git"), 0o755); err != nil {
		t.Fatalf("create the worktree's git directory: %v", err)
	}
	records := t.TempDir()
	recordsGitDir := filepath.Join(linkToCommonDir(t, records), "worktrees", "linked")
	// cachePlaceholder opens a policy's placeholders with the agent cache; a row adds its own beneath it.
	const cachePlaceholder = "placeholders:\n  agent_cache: {kind: dir}\n"
	const accountPlaceholders = cachePlaceholder + "  account_dir: {kind: dir}\n  login_file: {kind: file}\n"
	tentAccount := tenting.Account{ConfigDir: "/home/u/.local/state/lym/claude-tent/2", LoginFile: "/home/u/.claude-account2/.credentials.json"}
	// boltWith returns a hub directory and the Bolt checkout in it.
	// The checkout's config directory holds grants, or none when grants is empty.
	boltWith := func(t *testing.T, grants string) (hub, bolt string) {
		t.Helper()
		hub = t.TempDir()
		bolt = filepath.Join(hub, lymdirs.BoltDirName)
		if err := os.Mkdir(bolt, 0o755); err != nil {
			t.Fatalf("create the Bolt checkout: %v", err)
		}
		if grants == "" {
			return hub, bolt
		}
		configDir := filepath.Join(bolt, lymdirs.TenterConfigDirName)
		if err := os.Mkdir(configDir, 0o755); err != nil {
			t.Fatalf("create the config directory: %v", err)
		}
		if err := os.WriteFile(filepath.Join(configDir, "grants.yaml"), []byte(grants), 0o644); err != nil {
			t.Fatalf("write the grants file: %v", err)
		}
		return hub, bolt
	}
	tests := []struct {
		name       string
		grants     string
		outsideHub bool
		// boltLinked makes the Bolt checkout a worktree of a repository whose git common directory lies elsewhere.
		boltLinked bool
		// noRecords starts an agent whose worktree has no records worktree.
		noRecords bool
		// account is the account the start runs on; the zero value with no accountErr names no account.
		account tenting.Account
		// accountErr is the error the account's resolution answers.
		accountErr error
		// wantValues maps each placeholder to its value.
		// "hub", "bolt", "worktree", "records", "temp" and the paths under each stand for the start's paths.
		// "agent_cache" stands for the hub's agent cache under the home.
		// Any other value is the path itself.
		// A row that fills the agent cache creates it under the home, and no other row creates anything there.
		wantValues map[string]string
		// gate names the language row the hub's gate config names; empty writes no gate config.
		gate string
		// wantEnv are the variables the start sets besides its shell level.
		// A value opening with "agent_cache/" or "home/" lies under the hub's agent cache or the home.
		wantEnv map[string]string
		// wantHomeDirs are the directories under the home besides the hub's agent cache and those above it.
		// "agent_cache/" opens one in the cache.
		wantHomeDirs []string
		// linked is the link beneath the hub's agent cache that setup makes, empty for the cache itself.
		linked string
		// wantGitCheck is the GitCheck the start's Confinement carries.
		wantGitCheck bool
		// secondHub starts a second hub under the same home, which fills its own agent cache.
		secondHub bool
		// setup prepares the home before the start.
		setup   func(t *testing.T, hub, home string)
		wantErr bool
		// wantErrText holds the texts the error names.
		// "agent_cache" stands for the hub's agent cache, and "grants" for the grants file.
		wantErrText []string
		// wantOperator wants an error matching ErrNeedsOperator, for a row with wantErrText.
		wantOperator bool
	}{
		{name: "OutsideAHubLeavesTenterItsOwnConfig", outsideHub: true},
		{name: "NoGrantsFileSetsNoPlaceholder"},
		{
			name: "NoOtherPlaceholderSetsNoOtherValue", grants: cachePlaceholder + "grants: {}\n",
			wantValues: map[string]string{"agent_cache": "agent_cache"},
		},
		{
			name:       "SetsTheDeclaredPlaceholdersAlone",
			grants:     cachePlaceholder + "  worktree: {kind: dir}\n  git_common_dir: {kind: dir}\n  notes: {kind: file}\ngrants: {}\n",
			wantValues: map[string]string{"agent_cache": "agent_cache", "worktree": "worktree", "git_common_dir": "worktree/.git"},
		},
		{name: "SetsTheBolt", grants: cachePlaceholder + "  bolt: {kind: dir}\n", wantValues: map[string]string{"agent_cache": "agent_cache", "bolt": "bolt"}},
		{name: "SetsTheHubThatHoldsTheBolt", grants: cachePlaceholder + "  hub_dir: {kind: dir}\n", wantValues: map[string]string{"agent_cache": "agent_cache", "hub_dir": "hub"}},
		{
			name: "SetsTheBoltsGitCommonDir", grants: cachePlaceholder + "  bolt_git_common_dir: {kind: dir}\n", boltLinked: true,
			wantValues: map[string]string{"agent_cache": "agent_cache", "bolt_git_common_dir": "bolt/common"},
		},
		{
			name:       "SetsTheGitDirsOfTheWorktreeAndItsRecords",
			grants:     cachePlaceholder + "  git_dir: {kind: dir}\n  records: {kind: dir}\n  records_git_dir: {kind: dir}\n",
			wantValues: map[string]string{"agent_cache": "agent_cache", "git_dir": "worktree/.git", "records": "records", "records_git_dir": "records/gitdir"},
		},
		{
			name:       "SetsTheDirOfTheBinaryThatRunsTenter",
			grants:     cachePlaceholder + "  lym_bin_dir: {kind: dir}\n  tenter_bin_dir: {kind: dir}\n",
			wantValues: map[string]string{"agent_cache": "agent_cache", "lym_bin_dir": "/opt/bin", "tenter_bin_dir": "/opt/bin"},
		},
		{
			name:       "CreatesTheDirsUnderTheTempRoot",
			grants:     cachePlaceholder + "  lym_temp: {kind: dir}\n  creel_dir: {kind: dir}\n",
			wantValues: map[string]string{"agent_cache": "agent_cache", "lym_temp": "temp", "creel_dir": "temp/creel"},
		},
		{
			name: "SetsTheAccountsConfigDirAndLoginFile", grants: accountPlaceholders, account: tentAccount,
			wantValues: map[string]string{"agent_cache": "agent_cache", "account_dir": tentAccount.ConfigDir, "login_file": tentAccount.LoginFile},
		},
		{
			name: "AnUndeclaredAccountIsNeverResolved", grants: cachePlaceholder + "  worktree: {kind: dir}\n", accountErr: errors.New("account 5 is not registered"),
			wantValues: map[string]string{"agent_cache": "agent_cache", "worktree": "worktree"},
		},
		{name: "ADeclaredAccountWithNoAccountToNameFails", grants: accountPlaceholders, wantErr: true},
		{name: "ADeclaredAccountWithNoLoginFileFails", grants: accountPlaceholders, account: tenting.Account{ConfigDir: tentAccount.ConfigDir}, wantErr: true},
		{name: "ADeclaredAccountThatDoesNotResolveFails", grants: accountPlaceholders, accountErr: errors.New("account 5 is not registered"), wantErr: true},
		{name: "AnAccountDirWithoutTheLoginFileFailsAsAnOlderPolicy", grants: cachePlaceholder + "  account_dir: {kind: dir}\n", account: tentAccount, wantErr: true},
		{
			name: "APolicyWithoutTheAgentCacheFailsAsAnOlderPolicy", grants: "placeholders:\n  worktree: {kind: dir}\n",
			wantErr: true, wantErrText: []string{"grants", "lym tenter approve"}, wantOperator: true,
		},
		{name: "ADeclaredTmpdirFailsAsAnOlderPolicy", grants: cachePlaceholder + "  tmpdir: {kind: dir}\n", wantErr: true},
		{name: "ADeclaredRecordsWorktreeThatIsMissingFails", grants: cachePlaceholder + "  records: {kind: dir}\n", noRecords: true, wantErr: true},
		{name: "AnUnparsableGrantsFileFails", grants: "placeholders: [\n", wantErr: true},
		{
			name: "AGitCheckSectionMarksTheStart", grants: cachePlaceholder + "git_check:\n  trees: [src]\ngrants: {}\n",
			wantValues: map[string]string{"agent_cache": "agent_cache"}, wantGitCheck: true,
		},
		{
			name: "ANullGitCheckSectionLeavesTheStartUnmarked", grants: cachePlaceholder + "git_check:\ngrants: {}\n",
			wantValues: map[string]string{"agent_cache": "agent_cache"},
		},
		{
			name: "FillsAndCreatesTheHubsAgentCache", grants: cachePlaceholder, secondHub: true,
			wantValues: map[string]string{"agent_cache": "agent_cache"},
		},
		{
			name: "AnAgentCacheThatIsALinkIsRefused", grants: cachePlaceholder,
			setup: func(t *testing.T, hub, home string) {
				t.Helper()
				cache := agentCacheUnder(t, hub, home)
				if err := os.MkdirAll(filepath.Dir(cache), 0o755); err != nil {
					t.Fatalf("create the cache root: %v", err)
				}
				if err := os.Symlink(t.TempDir(), cache); err != nil {
					t.Fatalf("link the agent cache: %v", err)
				}
			},
			wantErr: true, wantErrText: []string{"agent_cache", "host shell"}, wantOperator: true,
		},
		{
			name: "SetsTheRowsTentSettingsBeneathTheAgentCache", grants: cachePlaceholder, gate: "dotnet",
			wantValues:   map[string]string{"agent_cache": "agent_cache"},
			wantEnv:      dotnetTentEnv,
			wantHomeDirs: dotnetCacheDirs,
		},
		{
			name: "SetsAHostPathSettingThatExists", grants: cachePlaceholder, gate: "dotnet",
			setup: func(t *testing.T, _, home string) {
				t.Helper()
				if err := os.MkdirAll(filepath.Join(home, ".nuget", "packages"), 0o755); err != nil {
					t.Fatalf("create the host's package folder: %v", err)
				}
			},
			wantValues:   map[string]string{"agent_cache": "agent_cache"},
			wantEnv:      withEntry(dotnetTentEnv, "NUGET_FALLBACK_PACKAGES", "home/.nuget/packages"),
			wantHomeDirs: append(slices.Clone(dotnetCacheDirs), ".nuget", ".nuget/packages"),
		},
		{
			name: "ATentSettingBeneathALinkIsRefused", grants: cachePlaceholder, gate: "go", linked: "go-build",
			setup: func(t *testing.T, hub, home string) {
				t.Helper()
				cache := agentCacheUnder(t, hub, home)
				if err := os.MkdirAll(cache, 0o755); err != nil {
					t.Fatalf("create the agent cache: %v", err)
				}
				if err := os.Symlink(t.TempDir(), filepath.Join(cache, "go-build")); err != nil {
					t.Fatalf("link the setting's directory: %v", err)
				}
			},
			wantErr: true, wantErrText: []string{"agent_cache/go-build", "host shell"}, wantOperator: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			hub, bolt := boltWith(t, tt.grants)
			boltCommon := ""
			if tt.boltLinked {
				boltCommon = linkToCommonDir(t, bolt)
			}
			if tt.outsideHub {
				bolt = ""
			}
			recordsRoot := records
			if tt.noRecords {
				recordsRoot = ""
			}
			tempRoot := t.TempDir()
			home := t.TempDir()
			var account func() (tenting.Account, error)
			if tt.account != (tenting.Account{}) || tt.accountErr != nil {
				account = func() (tenting.Account, error) { return tt.account, tt.accountErr }
			}
			if tt.setup != nil {
				tt.setup(t, hub, home)
			}
			if tt.gate != "" {
				if err := os.Mkdir(filepath.Join(bolt, lymdirs.LymDirName), 0o755); err != nil {
					t.Fatalf("create the Bolt checkout's config directory: %v", err)
				}
				if _, err := configengine.Set(configengine.Dirs{Board: bolt}, gateslot.ConfigSpec(), configengine.LayerDefault, []yamlengine.KV{{Key: gateslot.ScoperKey, Value: tt.gate}}); err != nil {
					t.Fatalf("write the gate config: %v", err)
				}
			}
			agentCache := agentCacheUnder(t, hub, home)
			got, err := tenting.ForAgentUnder("/opt/bin/lym", bolt, worktree, recordsRoot, worktree, account, tempRoot, home)
			wantConfigDir := ""
			if bolt != "" {
				wantConfigDir = filepath.Join(bolt, lymdirs.TenterConfigDirName)
			}
			stands := map[string]string{
				"hub": hub, "bolt": bolt, "bolt/common": boltCommon, "worktree": worktree, "worktree/.git": filepath.Join(worktree, ".git"),
				"records": records, "records/gitdir": recordsGitDir,
				"temp": tempRoot, "temp/creel": filepath.Join(tempRoot, "creel"),
				"agent_cache": agentCache, "grants": filepath.Join(wantConfigDir, "grants.yaml"),
				"agent_cache/go-build": filepath.Join(agentCache, "go-build"),
			}
			if tt.wantErr {
				if err == nil {
					t.Fatalf("ForAgent() = %+v; want an error", got)
				}
				if len(tt.wantErrText) == 0 {
					return
				}
				for _, want := range tt.wantErrText {
					if path, found := stands[want]; found {
						want = path
					}
					if !strings.Contains(err.Error(), want) {
						t.Errorf("ForAgent() error = %q; want it to name %q", err, want)
					}
				}
				if errors.Is(err, tenting.ErrNeedsOperator) != tt.wantOperator {
					t.Errorf("errors.Is(%v, ErrNeedsOperator) = %v; want %v", err, !tt.wantOperator, tt.wantOperator)
				}
				if tt.setup != nil {
					if entries, err := os.ReadDir(filepath.Join(agentCache, tt.linked)); err != nil || len(entries) != 0 {
						t.Errorf("the link's target holds %v, %v; want nothing", entries, err)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("ForAgent() error = %v", err)
			}
			var wantValues map[string]string
			for name, stand := range tt.wantValues {
				if wantValues == nil {
					wantValues = map[string]string{}
				}
				wantValues[name] = stand
				if path, found := stands[stand]; found {
					wantValues[name] = path
				}
			}
			if got.Tenter != "/opt/bin/lym" || got.ConfigDir != wantConfigDir || !maps.Equal(got.Values, wantValues) {
				t.Errorf("ForAgent() = %+v; want tenter /opt/bin/lym, config dir %q and values %v", got, wantConfigDir, wantValues)
			}
			// under spells out a wanted path that lies under the agent cache or the home.
			under := func(stand string) string {
				if rest, found := strings.CutPrefix(stand, "agent_cache/"); found {
					return filepath.Join(agentCache, rest)
				}
				if rest, found := strings.CutPrefix(stand, "home/"); found {
					return filepath.Join(home, rest)
				}
				return stand
			}
			wantEnv := map[string]string{}
			for name, stand := range tt.wantEnv {
				wantEnv[name] = under(stand)
			}
			gotEnv := maps.Clone(got.Env)
			delete(gotEnv, "SHLVL")
			if wantNames := slices.Sorted(maps.Keys(wantEnv)); !maps.Equal(gotEnv, wantEnv) || !slices.Equal(got.TentNames, wantNames) {
				t.Errorf("ForAgent() env = %v, tent names %q; want %v, named %q", gotEnv, got.TentNames, wantEnv, wantNames)
			}
			if got.GitCheck != tt.wantGitCheck {
				t.Errorf("ForAgent() GitCheck = %v; want %v", got.GitCheck, tt.wantGitCheck)
			}
			if creel := wantValues["creel_dir"]; creel != "" {
				if info, err := os.Stat(creel); err != nil || !info.IsDir() {
					t.Errorf("creel_dir %s: stat error %v; want a directory created", creel, err)
				}
			}
			var homeDirs []string
			err = filepath.WalkDir(home, func(path string, entry fs.DirEntry, err error) error {
				if err != nil || path == home {
					return err
				}
				if !entry.IsDir() {
					return fmt.Errorf("%s is no directory", path)
				}
				rel, err := filepath.Rel(home, path)
				homeDirs = append(homeDirs, filepath.ToSlash(rel))
				return err
			})
			var wantHomeDirs []string
			if wantValues["agent_cache"] != "" {
				cacheDir := ".cache/lym-agent/" + filepath.Base(agentCache)
				wantHomeDirs = []string{".cache", ".cache/lym-agent", cacheDir}
				for _, dir := range tt.wantHomeDirs {
					wantHomeDirs = append(wantHomeDirs, strings.Replace(dir, "agent_cache", cacheDir, 1))
				}
			}
			if err != nil || !slices.Equal(homeDirs, wantHomeDirs) {
				t.Errorf("ForAgent() left under the home %q, walk error %v; want the directories %q", homeDirs, err, wantHomeDirs)
			}
			if !tt.secondHub {
				return
			}
			otherHub, otherBolt := boltWith(t, tt.grants)
			other, err := tenting.ForAgentUnder("/opt/bin/lym", otherBolt, worktree, recordsRoot, worktree, account, tempRoot, home)
			want := agentCacheUnder(t, otherHub, home)
			if err != nil || other.Values["agent_cache"] != want || want == agentCache {
				t.Errorf("ForAgent() of a second hub = %v, %v; want its own agent cache %s, not %s", other.Values, err, want, agentCache)
			}
			if info, err := os.Stat(want); err != nil || !info.IsDir() {
				t.Errorf("%s: stat error %v; want a directory created", want, err)
			}
		})
	}
}

// dotnetTentEnv are the tent settings of the shipped dotnet row on a machine with no host package folder.
var dotnetTentEnv = map[string]string{
	"NUGET_PACKAGES":                            "agent_cache/nuget-packages",
	"NUGET_HTTP_CACHE_PATH":                     "agent_cache/nuget-http",
	"NUGET_PLUGINS_CACHE_PATH":                  "agent_cache/nuget-plugins",
	"DOTNET_CLI_HOME":                           "agent_cache/dotnet-home",
	"DOTNET_CLI_TELEMETRY_OPTOUT":               "1",
	"DOTNET_NOLOGO":                             "1",
	"DOTNET_SKIP_FIRST_TIME_EXPERIENCE":         "1",
	"DOTNET_GENERATE_ASPNET_CERTIFICATE":        "false",
	"DOTNET_ADD_GLOBAL_TOOLS_TO_PATH":           "false",
	"DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE": "true",
	"DOTNET_MULTILEVEL_LOOKUP":                  "0",
	"MSBUILDDISABLENODEREUSE":                   "1",
}

// dotnetCacheDirs are the directories those settings place in the agent cache, in the order a walk meets them.
var dotnetCacheDirs = []string{"agent_cache/dotnet-home", "agent_cache/nuget-http", "agent_cache/nuget-packages", "agent_cache/nuget-plugins"}

// withEntry returns a copy of env that also sets name to value.
func withEntry(env map[string]string, name, value string) map[string]string {
	extended := maps.Clone(env)
	extended[name] = value
	return extended
}

// agentCacheUnder spells out the agent cache of the hub directory hub under the home directory home.
func agentCacheUnder(t *testing.T, hub, home string) string {
	t.Helper()
	hash, err := standalonestate.Hash8(hub)
	if err != nil {
		t.Fatalf("Hash8(%s): %v", hub, err)
	}
	return filepath.Join(home, ".cache", "lym-agent", hash)
}

// TestForAgent_FillsTheGitShimDir is not parallel.
// It sets environment variables, and its subtests share one state directory in order.
func TestForAgent_FillsTheGitShimDir(t *testing.T) {
	tiergate.Require(t, 0)
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	t.Setenv("LYM_STATE_HOME", "")
	t.Setenv(tenting.InsideEnv, "")
	t.Setenv(tenting.GitShimDirEnv, "")
	root, err := tenting.GitShimRoot()
	if err != nil {
		t.Fatalf("GitShimRoot() error = %v", err)
	}
	worktree := t.TempDir()
	bolt := t.TempDir()
	configDir := filepath.Join(bolt, lymdirs.TenterConfigDirName)
	if err := os.Mkdir(configDir, 0o755); err != nil {
		t.Fatalf("create the config directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(configDir, "grants.yaml"), []byte("placeholders:\n  agent_cache: {kind: dir}\n  git_shim_dir: {kind: dir}\n"), 0o644); err != nil {
		t.Fatalf("write the grants file: %v", err)
	}
	fill := func(t *testing.T, lymBinary string) string {
		t.Helper()
		got, err := tenting.ForAgentUnder(lymBinary, bolt, worktree, "", worktree, nil, t.TempDir(), t.TempDir())
		if err != nil {
			t.Fatalf("ForAgent() error = %v", err)
		}
		return got.Values["git_shim_dir"]
	}

	const binary = "/opt/lym/a/lym"
	const wantScript = "#!/bin/sh\n# lym git shim\nexec '/opt/lym/a/lym' gitshim \"$@\"\n"
	// The directory's name is the hash of the literal binary path.
	shimDir := filepath.Join(root, "eedba050")
	script := filepath.Join(shimDir, "git")
	wantTheScript := func(t *testing.T) {
		t.Helper()
		content, err := os.ReadFile(script)
		if err != nil || string(content) != wantScript {
			t.Errorf("the shim script = %q, %v; want %q", content, err, wantScript)
		}
		if info, err := os.Stat(script); err != nil || info.Mode().Perm() != 0o755 {
			t.Errorf("stat of the shim script = %v, %v; want mode 0755", info, err)
		}
	}

	t.Run("WritesTheScriptOfTheStartsBinary", func(t *testing.T) {
		if got := fill(t, binary); got != shimDir {
			t.Errorf("git_shim_dir = %q; want %q", got, shimDir)
		}
		wantTheScript(t)
	})
	t.Run("LeavesAnEqualScript", func(t *testing.T) {
		written := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
		if err := os.Chtimes(script, written, written); err != nil {
			t.Fatalf("date the script: %v", err)
		}
		fill(t, binary)
		if info, err := os.Stat(script); err != nil || !info.ModTime().Equal(written) {
			t.Errorf("stat of the shim script = %v, %v; want the modification time %v", info, err, written)
		}
	})
	t.Run("RestoresADifferingScript", func(t *testing.T) {
		if err := os.WriteFile(script, []byte("#!/bin/sh\nexec git\n"), 0o755); err != nil {
			t.Fatalf("rewrite the script: %v", err)
		}
		fill(t, binary)
		wantTheScript(t)
	})

	sessionDir := t.TempDir()
	tented := []struct {
		name, shimDirEnv, want string
	}{
		{name: "ATentedStartTakesTheSessionsOwnDirectory", shimDirEnv: sessionDir, want: sessionDir},
		{name: "ATentedStartWithNoDirectoryTakesTheRoot", want: root},
	}
	for _, tt := range tented {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(tenting.InsideEnv, "1")
			t.Setenv(tenting.GitShimDirEnv, tt.shimDirEnv)
			if got := fill(t, "/opt/lym/b/lym"); got != tt.want {
				t.Errorf("git_shim_dir = %q; want %q", got, tt.want)
			}
			if entries, err := os.ReadDir(root); err != nil || len(entries) != 1 {
				t.Errorf("the shim root holds %v, %v; want the first binary's directory alone", entries, err)
			}
		})
	}
}

func TestEventsPath(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// grants is the grants file's content, and noGrants leaves the config directory without one.
		grants   string
		noGrants bool
		want     string
		wantErr  bool
	}{
		{name: "NoGrantsFileNamesNone", noGrants: true},
		{name: "NoProxyNamesNone", grants: "network:\n  access: none\n"},
		{name: "AnAbsolutePathIsNamed", grants: "network:\n  proxy:\n    events: /var/tenter/hub-events.jsonl\n", want: "/var/tenter/hub-events.jsonl"},
		{name: "AnOpeningTildeIsTheHome", grants: "network:\n  proxy:\n    events: ~/.local/state/tenter/hub-events.jsonl\n", want: "/home/u/.local/state/tenter/hub-events.jsonl"},
		{name: "ARelativePathFails", grants: "network:\n  proxy:\n    events: events.jsonl\n", wantErr: true},
		{name: "AnUnparsableGrantsFileFails", grants: "network: [\n", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			configDir := t.TempDir()
			if !tt.noGrants {
				if err := os.WriteFile(filepath.Join(configDir, "grants.yaml"), []byte(tt.grants), 0o644); err != nil {
					t.Fatalf("write the grants file: %v", err)
				}
			}
			got, err := tenting.EventsPathUnder(configDir, "/home/u")
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Errorf("EventsPath() = %q, %v; want %q and an error: %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

// linkToCommonDir makes dir a worktree of a repository in a directory of its own, through a .git file.
// It returns that repository's git common directory.
func linkToCommonDir(t *testing.T, dir string) string {
	t.Helper()
	common := t.TempDir()
	gitDir := filepath.Join(common, "worktrees", "linked")
	if err := os.MkdirAll(gitDir, 0o755); err != nil {
		t.Fatalf("create the worktree's git directory: %v", err)
	}
	if err := os.WriteFile(filepath.Join(gitDir, "commondir"), []byte("../..\n"), 0o644); err != nil {
		t.Fatalf("write the commondir file: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: "+gitDir+"\n"), 0o644); err != nil {
		t.Fatalf("write the .git file: %v", err)
	}
	return common
}

func TestLayerNames(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name        string
		notEnforced string
		want        []string
	}{
		{"None", "", nil},
		{"OneLayer", "terminal (dev.tty.legacy_tiocsti is 1)", []string{"terminal"}},
		{"ReasonsWithCommas", "namespaces (userns off, mnt off), proc (needs namespaces), landlock", []string{"namespaces", "proc", "landlock"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tenting.LayerNames(tt.notEnforced); !slices.Equal(got, tt.want) {
				t.Errorf("LayerNames(%q) = %q; want %q", tt.notEnforced, got, tt.want)
			}
		})
	}
}

func TestAgentPolicyLag(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	shipped, err := os.ReadFile(agentPolicyPath)
	if err != nil {
		t.Fatalf("read the shipped agent policy: %v", err)
	}
	// edited answers the shipped policy with each old text replaced by its new one, failing when one is absent.
	edited := func(t *testing.T, replacements ...string) string {
		t.Helper()
		text := string(shipped)
		for i := 0; i < len(replacements); i += 2 {
			if !strings.Contains(text, replacements[i]) {
				t.Fatalf("the shipped agent policy holds no %q", replacements[i])
			}
			text = strings.Replace(text, replacements[i], replacements[i+1], 1)
		}
		return text
	}
	const rmGuardGrant = "  claude-rm-guard:\n    kind: path\n    path: \"${account_dir}/rm-guard\"\n    access: [read, exec]\n"
	tests := []struct {
		name string
		// grants is the hub's grants file, built from the shipped policy; noGrants leaves the config directory without one.
		grants   func(t *testing.T) string
		noGrants bool
		want     []string
		wantErr  bool
	}{
		{name: "TheShippedPolicyLagsNothing", grants: func(t *testing.T) string { return string(shipped) }},
		{name: "CommentsDoNotCount", grants: func(t *testing.T) string { return "# the hub's copy\n" + string(shipped) }},
		{name: "NoGrantsFileLagsNothing", noGrants: true},
		{
			name:   "AChangedValueNamesItsKey",
			grants: func(t *testing.T) string { return edited(t, "\n  local_tcp: allow", "\n  local_tcp: deny") },
			want:   []string{"network.local_tcp"},
		},
		{
			name:   "AChangedListNamesItsKey",
			grants: func(t *testing.T) string { return edited(t, "ports: [443]", "ports: [443, 80]") },
			want:   []string{"network.proxy.untrusted.ports"},
		},
		{
			name:   "AMissingAndAnAddedEntryNameTheirKeys",
			grants: func(t *testing.T) string { return edited(t, rmGuardGrant, "") + "extra: {kind: path}\n" },
			want:   []string{"extra", "grants.claude-rm-guard"},
		},
		{name: "AnUnparsableGrantsFileFails", grants: func(t *testing.T) string { return "grants: [\n" }, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			configDir := t.TempDir()
			if !tt.noGrants {
				if err := os.WriteFile(filepath.Join(configDir, tenting.GrantsFileName), []byte(tt.grants(t)), 0o644); err != nil {
					t.Fatalf("write the grants file: %v", err)
				}
			}
			got, err := tenting.AgentPolicyLag(configDir)
			if (err != nil) != tt.wantErr || !slices.Equal(got, tt.want) {
				t.Errorf("AgentPolicyLag() = %q, %v; want %q and an error: %v", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestWithoutSkippedReadOnlyLines(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const skipped = "lym tenter: the read-only path worktree-claude names /h/my task/.claude, which matches no existing path; it is skipped, and nothing keeps it read-only\n"
	const notEnforced = "lym tenter: not enforced: terminal (legacy_tiocsti is 1)\n"
	const refused = "lym tenter: the read-only path hub-config names /h/_lym/config, which matches no existing path; set missing: skip on the entry to start without it\n"
	tests := []struct {
		name   string
		writes []string
		want   string
	}{
		{"DropsTheSkippedLine", []string{skipped}, ""},
		{"KeepsTheOtherLinesOfAWrite", []string{notEnforced + skipped + refused}, notEnforced + refused},
		{"KeepsEveryOtherWrite", []string{notEnforced, skipped, refused}, notEnforced + refused},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out strings.Builder
			filter := tenting.WithoutSkippedReadOnlyLines(&out)
			for _, write := range tt.writes {
				if n, err := filter.Write([]byte(write)); n != len(write) || err != nil {
					t.Errorf("Write(%q) = %d, %v; want %d, nil", write, n, err, len(write))
				}
			}
			if got := out.String(); got != tt.want {
				t.Errorf("the writes passed on %q; want %q", got, tt.want)
			}
		})
	}
}

func TestCheckOf(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name            string
		status          int
		stderr          string
		wantNotEnforced string
		wantRefused     bool
	}{
		{name: "EveryLayerEnforced", status: 0},
		{
			name:            "LayersNotEnforced",
			status:          0,
			stderr:          "lym tenter: not enforced: namespaces (user namespaces are restricted), terminal (legacy_tiocsti is 1)\n",
			wantNotEnforced: "namespaces (user namespaces are restricted), terminal (legacy_tiocsti is 1)",
		},
		{name: "ARefusal", status: 125, stderr: "lym tenter: config directory /h/checkout/_tenter is not approved\n", wantRefused: true},
		{name: "AShellThatCannotRun", status: 126, stderr: "lym tenter: sh: permission denied\n", wantRefused: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := tenting.CheckOf(tt.status, tt.stderr)
			if errors.Is(err, tenting.ErrRefused) != tt.wantRefused || (err != nil && !tt.wantRefused) {
				t.Fatalf("CheckOf(%d, %q) error = %v; want refused %v", tt.status, tt.stderr, err, tt.wantRefused)
			}
			if got.NotEnforced != tt.wantNotEnforced {
				t.Errorf("CheckOf(%d, %q).NotEnforced = %q; want %q", tt.status, tt.stderr, got.NotEnforced, tt.wantNotEnforced)
			}
		})
	}
}
