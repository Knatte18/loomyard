// pairing_test.go covers the pairing parser, the frame type numbers and the messages' field names.

package farmwire_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// validPairing returns a pairing the parser accepts.
func validPairing() farmwire.Pairing {
	return farmwire.Pairing{
		Hub:              "ly",
		Token:            strings.Repeat("0a", 32),
		SHA256:           strings.Repeat("b1", 32),
		HandshakeVersion: farmwire.HandshakeVersion,
		InstallDir:       "/var/lib/lymfarm",
		Candidates:       []string{"192.0.2.1:7000"},
	}
}

// handoffJSON renders a handoff of version carrying pairing.
func handoffJSON(t *testing.T, version int, pairing farmwire.Pairing) string {
	t.Helper()
	encoded, err := json.Marshal(farmwire.Handoff{HandshakeVersion: version, Pairing: pairing})
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

//lym:seam lymnet/farmwire#Pairing
//lym:seam lymnet/farmwire#Hello
//lym:seam lymnet/farmwire#Candidates
//lym:seam lymnet/farmwire#UpdateRequest
//lym:seam lymnet/farmwire#UpdateChunk
//lym:seam lymnet/farmwire#ResultsChunk
//lym:seam lymnet/farmwire#WrittenChunk
//lym:seam lymnet/farmwire#Handoff
//lym:seam lymnet/farmwire#HandoffAnswer
//lym:seam lymnet/farmwire#LeaseRequest
//lym:seam lymnet/farmwire#LeaseAnswer
//lym:seam lymnet/farmwire#TierCommand
//lym:seam lymnet/farmwire#RunRequest
//lym:seam lymnet/farmwire#GuardKill
//lym:seam lymnet/farmwire#RunResult
//lym:seam lymnet/farmwire#QueueHolder
//lym:seam lymnet/farmwire#QueueReport
//lym:seam lymnet/farmwire#SocketMessage
//lym:seam lymnet/farmwire#Provision
//lym:seam lymnet/farmwire#ProvisionState
//lym:seam lymnet/farmwire#ReleaseOffer
//lym:seam lymnet/farmwire#ReleaseFetch
//lym:seam lymnet/farmwire#ReleaseChunk
//lym:seam lymnet/farmwire#ReleaseHeld
//lym:seam lymnet/farmwire#ReleasePush
//lym:seam lymnet/farmwire#Repin
//lym:seam lymnet/farmwire#ReleaseRefusal
//lym:seam lymnet/farmwire#PeerHello
//lym:seam lymnet/farmwire#PeerKey
//lym:seam lymnet/farmwire#PeerProof
//lym:seam lymnet/farmwire#PeerVerdict
//lym:seam lymnet/farmwire#PeerOffer
//lym:seam lymnet/farmwire#PeerLink
func TestDecodePairing(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name   string
		change func(*farmwire.Pairing)
		// wantField is the field the refusal names; empty means the pairing decodes.
		wantField string
	}{
		{name: "Valid", change: func(*farmwire.Pairing) {}},
		{name: "ANewerHandshakeVersionDecodes", change: func(p *farmwire.Pairing) { p.HandshakeVersion = farmwire.HandshakeVersion + 1 }},
		{name: "NoVersion", change: func(p *farmwire.Pairing) { p.HandshakeVersion = 0 }, wantField: "handshake_version"},
		{name: "NegativeVersion", change: func(p *farmwire.Pairing) { p.HandshakeVersion = -1 }, wantField: "handshake_version"},
		{name: "ShortToken", change: func(p *farmwire.Pairing) { p.Token = "0a" }, wantField: "token"},
		{name: "TokenNotHex", change: func(p *farmwire.Pairing) { p.Token = strings.Repeat("zz", 32) }, wantField: "token"},
		{name: "ShortSHA256", change: func(p *farmwire.Pairing) { p.SHA256 = "b1" }, wantField: "sha256"},
		{name: "EmptyHub", change: func(p *farmwire.Pairing) { p.Hub = "" }, wantField: "hub"},
		{name: "EmptyInstallDir", change: func(p *farmwire.Pairing) { p.InstallDir = "" }, wantField: "install_dir"},
		{name: "RelativeInstallDir", change: func(p *farmwire.Pairing) { p.InstallDir = "lymfarm" }, wantField: "install_dir"},
		{name: "NoCandidates", change: func(p *farmwire.Pairing) { p.Candidates = nil }, wantField: "candidates"},
		{name: "NamesPeerAndOrigin", change: func(p *farmwire.Pairing) {
			p.Peer = "septim"
			p.Origin = "git@example.com:org/hub.git"
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pairing := validPairing()
			tt.change(&pairing)
			encoded, err := json.Marshal(pairing)
			if err != nil {
				t.Fatal(err)
			}

			got, err := farmwire.DecodePairing(strings.NewReader(string(encoded)))

			if tt.wantField == "" {
				if err != nil || !reflect.DeepEqual(got, pairing) {
					t.Errorf("DecodePairing(%s) = %+v, %v; want %+v", encoded, got, err, pairing)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "field "+tt.wantField+" ") {
				t.Errorf("DecodePairing(%s) error = %v; want a refusal naming %s", encoded, err, tt.wantField)
			}
		})
	}

	for _, tt := range []struct {
		name    string
		handoff string
		// wantErr is part of the refusal; empty means the handoff decodes.
		wantErr string
	}{
		{"AnotherHandshakeVersionDecodes", handoffJSON(t, farmwire.HandshakeVersion+1, validPairing()), ""},
		{"NoVersion", handoffJSON(t, 0, validPairing()), "handoff field handshake_version"},
		{"AnIncompletePairing", handoffJSON(t, farmwire.HandshakeVersion, farmwire.Pairing{Hub: "ly"}), "pairing field"},
		{"NoJSON", "{", "decode the handoff"},
	} {
		t.Run("Handoff"+tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := farmwire.DecodeHandoff(strings.NewReader(tt.handoff))

			if tt.wantErr == "" {
				want := farmwire.Handoff{HandshakeVersion: farmwire.HandshakeVersion + 1, Pairing: validPairing()}
				if err != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("DecodeHandoff(%s) = %+v, %v; want %+v", tt.handoff, got, err, want)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("DecodeHandoff(%s) error = %v; want a refusal naming %q", tt.handoff, err, tt.wantErr)
			}
		})
	}

	// A start script written by an earlier build calls a later one, so what it relies on is fixed.
	t.Run("StartScriptContract", func(t *testing.T) {
		t.Parallel()
		got := []any{
			farmwire.FarmCommand, farmwire.ServeMode, farmwire.ProbeMode, farmwire.ProbeMachineExit, farmwire.ProbeBinaryExit,
			farmwire.BootstrapRequest, farmwire.RefuseReleaseMode, farmwire.RefusePreviousFlag,
		}
		want := []any{"farm", "serve", "--probe", 4, 5, "lymfarm-bootstrap ", "refuse-release", "-previous"}
		if !slices.Equal(got, want) {
			t.Errorf("start script contract = %v; want %v", got, want)
		}
	})

	// A server of one build restarts a server of another with the swapped flag, so its spelling is fixed.
	t.Run("SwappedFlagIsFrozen", func(t *testing.T) {
		t.Parallel()
		if farmwire.SwappedFlag != "-swapped" {
			t.Errorf("SwappedFlag = %q; want %q", farmwire.SwappedFlag, "-swapped")
		}
	})

	// Both ends of a connection may be different builds, so each frame type's number is fixed.
	t.Run("FrameTypeValues", func(t *testing.T) {
		t.Parallel()
		got := []farmwire.FrameType{
			farmwire.FrameHello, farmwire.FrameCandidates, farmwire.FrameHeartbeat, farmwire.FrameUpdateRequest,
			farmwire.FrameUpdateChunk, farmwire.FrameRunData, farmwire.FrameRunEnd,
			farmwire.FrameLeaseRequest, farmwire.FrameLeaseAnswer, farmwire.FrameRunCancel,
			farmwire.FrameQueueReport, farmwire.FrameRunStart, farmwire.FrameProvision, farmwire.FrameToolchainData,
			farmwire.FrameToolchainEnd, farmwire.FrameProvisionState,
			farmwire.FrameResultsChunk, farmwire.FrameReleaseOffer, farmwire.FrameReleaseFetch, farmwire.FrameReleaseChunk,
			farmwire.FrameReleaseHeld, farmwire.FrameReleasePush, farmwire.FrameReleasePushChunk, farmwire.FrameRepin,
			farmwire.FramePeerHello, farmwire.FramePeerOffer, farmwire.FramePeerLink, farmwire.FramePeerMail, farmwire.FramePeerMailAck,
			farmwire.FrameWrittenChunk, farmwire.FramePeerVerdict,
		}
		want := []farmwire.FrameType{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 31}
		if !slices.Equal(got, want) {
			t.Errorf("frame type values = %v; want %v", got, want)
		}
	})

	// A later build reads these names, so each message's set is fixed.
	t.Run("FieldNames", func(t *testing.T) {
		t.Parallel()
		for _, row := range []struct {
			message any
			want    []string
		}{
			{farmwire.Pairing{}, []string{"hub", "token", "sha256", "handshake_version", "install_dir", "candidates", "peer,omitempty", "farm,omitempty", "origin,omitempty", "row,omitempty"}},
			{farmwire.Hello{}, []string{
				"build_id", "protocol_version", "slots", "machine", "peer_name,omitempty", "go_versions", "git_version", "tmux_version", "packages", "threads",
				"toolchains", "release_running,omitempty", "release_pending,omitempty", "release_refused,omitempty",
				"releases,omitempty", "release_pin,omitempty", "release_pin_machine,omitempty", "release_refusals,omitempty",
			}},
			{farmwire.ReleaseHeld{}, []string{"machine", "public_key", "serial"}},
			{farmwire.ReleasePush{}, []string{"manifest", "signature"}},
			{farmwire.Repin{}, []string{"machine", "public_key"}},
			{farmwire.ReleaseRefusal{}, []string{"serial", "build", "cause"}},
			{farmwire.PeerHello{}, []string{"machine", "share", "asking,omitempty", "public_key,omitempty", "release_key,omitempty"}},
			{farmwire.PeerKey{}, []string{"public_key"}},
			{farmwire.PeerProof{}, []string{"public_key,omitempty", "signature"}},
			{farmwire.PeerVerdict{}, []string{"refusal,omitempty"}},
			{farmwire.PeerOffer{}, []string{"token"}},
			{farmwire.PeerLink{}, []string{"release_running", "release_refused", "release_key", "mail,omitempty"}},
			{farmwire.PeerMail{}, []string{"from", "id", "to", "reply_to,omitempty", "delivered_to,omitempty", "body", "posted"}},
			{farmwire.PeerMailAck{}, []string{"from", "id", "refusal,omitempty"}},
			{farmwire.ReleaseOffer{}, []string{"manifest", "signature"}},
			{farmwire.ReleaseFetch{}, []string{"serial"}},
			{farmwire.ReleaseChunk{}, []string{"part", "offset", "data", "last"}},
			{farmwire.Provision{}, []string{
				"toolchain", "sends_toolchain", "extra_toolchains", "sends_extra_toolchains", "packages",
			}},
			{farmwire.ProvisionState{}, []string{"ready", "down"}},
			{farmwire.Candidates{}, []string{"addresses"}},
			{farmwire.UpdateRequest{}, []string{"sha256"}},
			{farmwire.UpdateChunk{}, []string{"offset", "data", "last"}},
			{farmwire.ResultsChunk{}, []string{"offset", "data", "last"}},
			{farmwire.WrittenChunk{}, []string{"path", "mode", "offset", "data", "last"}},
			{farmwire.Handoff{}, []string{"handshake_version", "pairing", "slots,omitempty"}},
			{farmwire.HandoffAnswer{}, []string{"joined", "draining", "refusal,omitempty"}},
			{farmwire.LeaseRequest{}, []string{
				"run_id", "slots", "priority", "expected_seconds", "worktree", "tier", "language", "dependencies", "peer,omitempty",
			}},
			{farmwire.LeaseAnswer{}, []string{
				"run_id", "granted", "slots", "machine", "tree", "refusal", "missing_dependencies", "trees",
			}},
			{farmwire.TierCommand{}, []string{"line", "dir", "env,omitempty"}},
			{farmwire.RunRequest{}, []string{
				"tier", "commands", "env", "busy_quit_seconds", "memory_quit_bytes", "sample_period_ns", "watching",
				"memory_guarding", "pipe_wait_delay_ns", "timeout_seconds", "grace_seconds", "prebuild",
				"prebuild_parallel", "revision", "modified", "info_exclude", "excludes_file", "toolchain", "extra_toolchains",
				"dependency_bytes", "extra_dependencies", "base_tree", "pack_bytes", "removed", "build_key,omitempty",
				"results_format,omitempty", "results_config,omitempty",
			}},
			{farmwire.GuardKill{}, []string{"line", "slice_pressure", "binary", "pid", "dir", "filter", "held_mb"}},
			{farmwire.RunResult{}, []string{
				"started", "exit_code", "guard_kills", "process_cap", "memory_cap", "timed_out", "stray_files",
				"low_free_space", "cache_fault,omitempty", "refusal", "unpack_seconds", "prebuild_seconds", "command_seconds", "build_reused,omitempty",
				"crash_reports,omitempty", "extra_toolchains,omitempty", "written,omitempty", "written_unnamed,omitempty",
				"written_uncarried,omitempty", "written_unknown,omitempty",
			}},
			{farmwire.QueueHolder{}, []string{"run_id", "worktree", "tier", "priority", "since", "slots", "expected_seconds"}},
			{farmwire.QueueReport{}, []string{
				"slots", "holders", "queued", "hold,omitempty", "refusal,omitempty", "pool,omitempty",
				"ram_root_mb,omitempty", "ram_root_free_mb,omitempty",
			}},
			{farmwire.SocketMessage{}, []string{
				"kind", "protocol_version", "lease_request,omitempty", "lease_answer,omitempty",
				"run_request,omitempty", "run_result,omitempty", "queue_report,omitempty", "results_chunk,omitempty",
				"written_chunk,omitempty", "data,omitempty",
			}},
		} {
			shape := reflect.TypeOf(row.message)
			var names []string
			for i := range shape.NumField() {
				names = append(names, shape.Field(i).Tag.Get("json"))
			}
			if !slices.Equal(names, row.want) {
				t.Errorf("%s JSON field names = %q; want %q", shape.Name(), names, row.want)
			}
		}
	})
}
