// judge_test.go covers the admission of a request of the verb table on a sandbox hub.
// It also covers the child argv the admission builds and the child environment the runner gives it.

package sandboxhub_test

import (
	"cmp"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/tenter"

	"github.com/Knatte18/loomyard/internal/sandboxhub"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// runCaller is a run session of the hub ly, which owns the sandbox lyt.
const runCaller = "ly:runner-task:darn"

// set and unset build a config row's --set and --unset flags; why and layer its --why and --layer.
func set(pair string) sandboxhub.FlagValue  { return sandboxhub.FlagValue{Name: "set", Value: pair} }
func unset(key string) sandboxhub.FlagValue { return sandboxhub.FlagValue{Name: "unset", Value: key} }

var (
	why          = sandboxhub.FlagValue{Name: "why", Value: "trial"}
	layerDefault = sandboxhub.FlagValue{Name: "layer", Value: "default"}
)

// config builds a config request of module on lyt with flags.
func config(module string, flags ...sandboxhub.FlagValue) sandboxhub.Request {
	return sandboxhub.Request{Target: "lyt", Row: "config", Payload: module, Flags: flags}
}

// TestJudge drives the admission of one request per row against the host facts of the sandbox lyt.
// An admitted request pins the child argv; a refused one pins the phrase of the rule or check that refused it.
func TestJudge(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tented := sandboxhub.Facts{
		Sandboxes:     []string{"lyt", "ly"},
		HubPath:       "/hubs/lyt",
		TaskWorktrees: []string{"some-task"},
		Tenting:       shuttleengine.TentingOn,
	}
	untented := tented
	untented.Tenting = shuttleengine.TentingOff
	notApplicable := tented
	notApplicable.Tenting = shuttleengine.TentingNotApplicable
	unreadable := tented
	unreadable.Tenting, unreadable.TentingErr = "", errors.New("shuttle.yaml does not parse")
	unrecorded := tented
	unrecorded.HubPathErr = errors.New("the hub at that path records another shortname")

	deferRequest := sandboxhub.Request{Target: "lyt", Row: "drift defer", Slug: "some-task"}
	tests := []struct {
		name string
		// caller is the request's strand name; empty stands for runCaller.
		caller string
		req    sandboxhub.Request
		facts  sandboxhub.Facts
		// wantArgs is the admitted child's argv; wantRefusal, when set, a phrase of the refusal instead.
		wantArgs    []string
		wantRefusal string
	}{
		{name: "DeferFromThePrimeOrchOfTheListingHub", caller: "ly:orch", facts: tented, req: deferRequest,
			wantArgs: []string{"drift", "defer", "--", "some-task"}},
		{name: "DeferFromANumberedPrimeOrchOfTheListingHub", caller: "ly:orch-2", facts: tented, req: deferRequest,
			wantArgs: []string{"drift", "defer", "--", "some-task"}},
		{name: "WriteOfAnotherRowFromThePrimeOrch", caller: "ly:orch", facts: tented,
			req:         sandboxhub.Request{Target: "lyt", Row: "board upsert", Payload: `{"slug":"trial"}`},
			wantRefusal: "which sends drift defer alone"},
		{name: "DeferFromAPrimeStrandThatIsNoOrch", caller: "ly:planner", facts: tented, req: deferRequest,
			wantRefusal: "is no run session of a hub"},
		{name: "DeferFromThePrimeOrchOnAHubTheListLacks", caller: "ly:orch", facts: tented,
			req:         sandboxhub.Request{Target: "other", Row: "drift defer", Slug: "some-task"},
			wantRefusal: "does not list other"},
		{name: "ReadOnUntentedSandbox", facts: untented,
			req:      sandboxhub.Request{Target: "lyt", Row: "board list"},
			wantArgs: []string{"board", "list", "--"}},
		{name: "WriteOnTentedSandbox", facts: tented,
			req:      sandboxhub.Request{Target: "lyt", Row: "board upsert", Payload: `{"slug":"trial"}`},
			wantArgs: []string{"board", "upsert", "--", `{"slug":"trial"}`}},
		{name: "PayloadOpeningWithDashAfterSeparator", facts: tented,
			req:      sandboxhub.Request{Target: "lyt", Row: "board find", Payload: "--record-file=/etc/passwd"},
			wantArgs: []string{"board", "find", "--", "--record-file=/etc/passwd"}},
		{name: "LoomResumeSlugOnlySelectsWorktree", facts: tented,
			req:      sandboxhub.Request{Target: "lyt", Row: "loom resume", Slug: "some-task", Flags: []sandboxhub.FlagValue{{Name: "no-wait", Value: "true"}, why}},
			wantArgs: []string{"loom", "resume", "--no-wait=true", "--why=trial", "--"}},
		{name: "TenderPauseSlugIsPositional", facts: tented,
			req:      sandboxhub.Request{Target: "lyt", Row: "tender pause", Slug: "some-task", Flags: []sandboxhub.FlagValue{{Name: "grace", Value: "5"}}},
			wantArgs: []string{"tender", "pause", "--grace=5", "--", "some-task"}},
		{name: "ConfigRead", facts: untented,
			req:      config("codex", sandboxhub.FlagValue{Name: "resolved", Value: "true"}),
			wantArgs: []string{"config", "--resolved=true", "--", "codex"}},
		{name: "CategoryNoneKeyOnTentedSandbox", facts: tented,
			req:      config("codex", set("max_subagent_threads=4"), set("max_subagent_threads=8"), layerDefault, why),
			wantArgs: []string{"config", "--set=max_subagent_threads=4", "--set=max_subagent_threads=8", "--layer=default", "--why=trial", "--", "codex"}},
		{name: "TentingOnAloneOnUntentedSandbox", facts: untented,
			req:      config("shuttle", set("tenting=true"), layerDefault, why),
			wantArgs: []string{"config", "--set=tenting=true", "--layer=default", "--why=trial", "--", "shuttle"}},

		{name: "UnknownRow", facts: tented, req: sandboxhub.Request{Target: "lyt", Row: "board destroy"}, wantRefusal: "no row of the table"},
		{name: "UndeclaredFlag", facts: tented,
			req:         sandboxhub.Request{Target: "lyt", Row: "board promote", Payload: `{"slug":"trial"}`, Flags: []sandboxhub.FlagValue{{Name: "account", Value: "a"}}},
			wantRefusal: "admits no --account"},
		{name: "FileFlag", facts: tented,
			req:         sandboxhub.Request{Target: "lyt", Row: "board upsert", Payload: `{"slug":"trial"}`, Flags: []sandboxhub.FlagValue{{Name: "body-file", Value: "-"}}},
			wantRefusal: "names a file"},
		{name: "FileFlagInPlaceOfThePayload", facts: tented,
			req:         sandboxhub.Request{Target: "lyt", Row: "board upsert", Flags: []sandboxhub.FlagValue{{Name: "body-file", Value: "x"}}},
			wantRefusal: "names a file"},
		{name: "SlugWithNoWorktree", facts: tented, req: sandboxhub.Request{Target: "lyt", Row: "loom status", Slug: "never-started"},
			wantRefusal: "lym sandbox lyt board list"},
		{name: "SlugWithPathStep", facts: tented, req: sandboxhub.Request{Target: "lyt", Row: "drift status", Slug: "../some-task"},
			wantRefusal: "no plain name"},
		{name: "ConfigNamingNoMode", facts: tented, req: config("codex", layerDefault), wantRefusal: "open an editor"},
		{name: "ConfigWriteToAnotherLayer", facts: tented,
			req:         config("codex", set("max_subagent_threads=4"), sandboxhub.FlagValue{Name: "layer", Value: "local"}),
			wantRefusal: "goes to the default layer alone"},
		{name: "RecordsUnderDotLymOutsideItsRoots", facts: tented,
			req:         sandboxhub.Request{Target: "lyt", Row: "records", Slug: "some-task", Payload: ".lym/reed.json"},
			wantRefusal: "opens with none of"},
		{name: "ExecutableKey", facts: tented, req: config("codex", set("binary=/bin/sh")), wantRefusal: "codex.binary, of the executable category"},
		{name: "PathUnderExecutableKey", facts: tented, req: config("gate", set("tiers.tier0.command=sh")), wantRefusal: "of the executable category"},
		{name: "SourcedFileKey", facts: tented, req: config("reed", set("tmux_conf=/tmp/x.conf")), wantRefusal: "of the sourced-file category"},
		{name: "GuardKey", facts: tented, req: config("codex", set("writable_roots=[/]")), wantRefusal: "of the guard category"},
		{name: "MachineKey", facts: tented, req: config("desktop", set("window_command=sh")), wantRefusal: "desktop.window_command, of the machine category"},
		{name: "CrossPairKey", facts: tented, req: config("landing", set("finalize_fix_max_lines=100000")), wantRefusal: "of the cross-pair category"},
		{name: "UnsetOfParentOfGuardKey", facts: tented, req: config("loom", unset("code")), wantRefusal: "loom.code.auto_accept under it is of the guard category"},
		{name: "KeyNoEntryCovers", facts: tented, req: config("codex", set("no_such_key=1")), wantRefusal: "classifies no key codex.no_such_key"},
		{name: "CodexHome", facts: tented, req: config("codex", set("home=/tmp/elsewhere")), wantRefusal: "no write of codex.home"},
		{name: "EnvModule", facts: tented, req: config("env", set("vars.X=1")), wantRefusal: "no write of the env module"},
		{name: "CreelModule", facts: tented, req: config("creel", set("sandbox_hubs=[]")), wantRefusal: "no write of the creel module"},
		{name: "EnvMarkerSpelledPlainly", facts: tented, req: config("codex", set("max_subagent_threads=${env:GITHUB_TOKEN}")),
			wantRefusal: "marker"},
		{name: "EnvMarkerWithEscapedDollarInQuotedListEntry", facts: tented, req: config("codex", set(`skill_roots=["\x24{env:GITHUB_TOKEN}"]`)),
			wantRefusal: "marker"},
		{name: "TentingSetOff", facts: tented, req: config("shuttle", set("tenting=false"), layerDefault, why), wantRefusal: "most confining value"},
		{name: "TentingUnset", facts: tented, req: config("shuttle", unset("tenting")), wantRefusal: "most confining value"},
		{name: "TentingOnWithSecondSetOnUntentedSandbox", facts: untented,
			req:         config("shuttle", set("tenting=true"), set("poll_interval_ms=500"), layerDefault, why),
			wantRefusal: "only while the tenting of its prime is on"},
		{name: "OtherWriteOnUntentedSandbox", facts: untented, req: sandboxhub.Request{Target: "lyt", Row: "tender revive"},
			wantRefusal: "only while the tenting of its prime is on"},
		{name: "WriteOnSwitchOnInStateNotApplicable", facts: notApplicable,
			req:         sandboxhub.Request{Target: "lyt", Row: "board upsert", Payload: `{"slug":"trial"}`},
			wantRefusal: "(n/a)"},
		{name: "WriteOnUnreadableTenting", facts: unreadable,
			req:         sandboxhub.Request{Target: "lyt", Row: "board upsert", Payload: `{"slug":"trial"}`},
			wantRefusal: "unreadable: shuttle.yaml does not parse"},
		{name: "TargetTheCallersHubDoesNotList", facts: tented, req: sandboxhub.Request{Target: "other", Row: "board list"},
			wantRefusal: "does not list other"},
		{name: "TargetNotRecordedAtItsPath", facts: unrecorded, req: sandboxhub.Request{Target: "lyt", Row: "board list"},
			wantRefusal: "find the hub lyt on this machine"},
		{name: "TargetIsTheCallersOwnHub", facts: tented, req: sandboxhub.Request{Target: "ly", Row: "board list"},
			wantRefusal: "the caller's own hub"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			admission, err := sandboxhub.Judge(cmp.Or(tt.caller, runCaller), tt.req, tt.facts)

			if tt.wantRefusal != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantRefusal) {
					t.Errorf("Judge(%+v) = %v; want a refusal holding %q", tt.req, err, tt.wantRefusal)
				}
				if err != nil && !strings.Contains(err.Error(), "way forward:") {
					t.Errorf("Judge(%+v) refusal %q names no way forward", tt.req, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Judge(%+v) = %v; want it admitted", tt.req, err)
			}
			if !slices.Equal(admission.Args, tt.wantArgs) {
				t.Errorf("Judge(%+v).Args = %q; want %q", tt.req, admission.Args, tt.wantArgs)
			}
		})
	}
}

// TestChildEnv pins that a sandbox child keeps the session's locating variables and the caller's strand name alone.
func TestChildEnv(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	environ := []string{"PATH=/usr/bin", "GITHUB_TOKEN=secret", "LYM_TRACE_ID=trace", "LYM_STRAND_NAME=lyt:other:darn", "LC_ALL=C"}

	got := sandboxhub.ChildEnv(environ, runCaller)

	want := []string{"PATH=/usr/bin", "LC_ALL=C", "LYM_STRAND_NAME=" + runCaller}
	if !slices.Equal(got, want) {
		t.Errorf("ChildEnv(%q) = %q; want %q", environ, got, want)
	}
}

// TestAgentPolicyEnvNamesFollowTheShippedPolicy pins that the child keeps what the shipped agent policy keeps.
// That is the policy's env.keep with its LYM_* left out, so a variable the policy drops is dropped here too.
func TestAgentPolicyEnvNamesFollowTheShippedPolicy(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	path := filepath.Join(scankit.Root(t), "internal", "tenting", "agentpolicy", "grants.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	policy, err := tenter.ParsePolicy(path, data)
	if err != nil {
		t.Fatalf("ParsePolicy(%s): %v", path, err)
	}

	want := slices.DeleteFunc(slices.Clone(policy.Env.Keep), func(name string) bool { return strings.HasPrefix(name, "LYM_") })

	if !slices.Equal(sandboxhub.AgentPolicyEnvNames, want) {
		t.Errorf("AgentPolicyEnvNames = %q; want env.keep of %s without LYM_*: %q", sandboxhub.AgentPolicyEnvNames, path, want)
	}
}
