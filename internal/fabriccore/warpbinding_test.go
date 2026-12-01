// warpbinding_test.go tests the warp-binding rules: URL spelling, the conflict rule and the source of a hub's URL.

package fabriccore_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestTrimmedWarpBinding(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name      string
		content   string
		wantURL   string
		wantFound bool
	}{
		{"UrlWithNewline", "https://github.com/u/repo\n", "https://github.com/u/repo", true},
		{"SurroundingWhitespaceDropped", "  https://github.com/u/repo \t\n", "https://github.com/u/repo", true},
		{"WhitespaceOnlyIsNone", "   \n\t\n", "", false},
		{"EmptyIsNone", "", "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			url, found := fabriccore.TrimmedWarpBinding(tt.content)
			if url != tt.wantURL || found != tt.wantFound {
				t.Errorf("TrimmedWarpBinding(%q) = (%q, %v); want (%q, %v)", tt.content, url, found, tt.wantURL, tt.wantFound)
			}
		})
	}
}

func TestNormalizeWarpURL(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"BareHttpsUnchanged", "https://github.com/u/repo", "https://github.com/u/repo"},
		{"TrailingSlashStripped", "https://github.com/u/repo/", "https://github.com/u/repo"},
		{"TrailingDotGitStripped", "https://github.com/u/repo.git", "https://github.com/u/repo"},
		{"SlashAndDotGitStripped", "https://github.com/u/repo.git/", "https://github.com/u/repo"},
		{"SchemeAndHostLowercasedPathCaseKept", "https://GitHub.COM/U/Repo", "https://github.com/U/Repo"},
		{"SurroundingWhitespaceTrimmed", "  https://github.com/u/repo \n", "https://github.com/u/repo"},
		{"HostOnlyLowercased", "HTTPS://GitHub.COM", "https://github.com"},
		{"ScpFormCaseUntouched", "git@github.com:u/repo.git", "git@github.com:u/repo"},
		{"EmptyStaysEmpty", "", ""},
		{"PosixLocalPath", "/home/u/fixtures/bare.git", "/home/u/fixtures/bare"},
		{"WindowsDriveLetterCaseKept", "C:/Code/Repo/", "C:/Code/Repo"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.NormalizeWarpURL(tt.raw); got != tt.want {
				t.Errorf("NormalizeWarpURL(%q) = %q; want %q", tt.raw, got, tt.want)
			}
		})
	}
}

func TestWarpURLTransportIdentity(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name string
		raw  string
		want string
	}{
		{"Https", "https://github.com/u/repo.git", "github.com/u/repo"},
		{"Http", "http://github.com/u/repo", "github.com/u/repo"},
		{"ScpForm", "git@github.com:u/repo", "github.com/u/repo"},
		{"WholeResultLowercased", "https://GitHub.com/U/Repo", "github.com/u/repo"},
		{"OtherRepoStaysDistinct", "https://github.com/u/other", "github.com/u/other"},
		{"LocalPathKept", "/home/u/bare.git", "/home/u/bare"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := fabriccore.WarpURLTransportIdentity(tt.raw); got != tt.want {
				t.Errorf("WarpURLTransportIdentity(%q) = %q; want %q", tt.raw, got, tt.want)
			}
		})
	}
}

func TestResolveEffectiveWarpURL(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name          string
		recorded      string
		found         bool
		supplied      string
		wantEffective string
		wantWrite     bool
		wantKind      fabriccore.WarpBindingRefusalKind
		wantParts     []string
	}{
		{
			name:      "AbsentAndAbsentIsUnbound",
			wantKind:  fabriccore.WarpBindingUnbound,
			wantParts: []string{"lym fabric clone <weft-url> <warp-url>"},
		},
		{
			name:          "AbsentAndSuppliedWrites",
			supplied:      "https://github.com/u/r",
			wantEffective: "https://github.com/u/r",
			wantWrite:     true,
		},
		{
			name:          "PresentAndAbsentUsesRecorded",
			recorded:      "https://github.com/u/r",
			found:         true,
			wantEffective: "https://github.com/u/r",
		},
		{
			name:          "ByteIdenticalKeepsRecord",
			recorded:      "https://github.com/u/r",
			found:         true,
			supplied:      "https://github.com/u/r",
			wantEffective: "https://github.com/u/r",
		},
		{
			name:          "NormalizedMatchTakesSuppliedSpelling",
			recorded:      "https://github.com/u/r",
			found:         true,
			supplied:      "https://GitHub.com/u/r.git/",
			wantEffective: "https://GitHub.com/u/r.git/",
		},
		{
			name:      "TransportSwapConflicts",
			recorded:  "https://github.com/u/r",
			found:     true,
			supplied:  "git@github.com:u/r.git",
			wantKind:  fabriccore.WarpBindingMismatch,
			wantParts: []string{"edit .lym-warp in the hub's", "https://github.com/u/r", "git@github.com:u/r.git"},
		},
		{
			name:      "DifferentRepoConflicts",
			recorded:  "https://github.com/u/r",
			found:     true,
			supplied:  "https://github.com/u/other",
			wantKind:  fabriccore.WarpBindingMismatch,
			wantParts: []string{"https://github.com/u/r", "https://github.com/u/other"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			effective, write, refusal := fabriccore.ResolveEffectiveWarpURL(tt.recorded, tt.found, tt.supplied)
			if effective != tt.wantEffective || write != tt.wantWrite {
				t.Errorf("ResolveEffectiveWarpURL(%q, %v, %q) = (%q, %v, _); want (%q, %v, _)",
					tt.recorded, tt.found, tt.supplied, effective, write, tt.wantEffective, tt.wantWrite)
			}
			if tt.wantKind == 0 {
				if refusal != nil {
					t.Errorf("ResolveEffectiveWarpURL(%q, %v, %q) refusal = %+v; want nil", tt.recorded, tt.found, tt.supplied, refusal)
				}
				return
			}
			if refusal == nil || refusal.Kind != tt.wantKind {
				t.Fatalf("ResolveEffectiveWarpURL(%q, %v, %q) refusal = %+v; want kind %v", tt.recorded, tt.found, tt.supplied, refusal, tt.wantKind)
			}
			for _, part := range tt.wantParts {
				if !strings.Contains(refusal.Message, part) {
					t.Errorf("ResolveEffectiveWarpURL(%q, %v, %q) message = %q; want it to contain %q", tt.recorded, tt.found, tt.supplied, refusal.Message, part)
				}
			}
		})
	}
}

func TestChooseHubRepoURL(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	originErr := errors.New("no origin")
	tests := []struct {
		name      string
		recorded  string
		found     bool
		origin    string
		originErr error
		want      string
		wantErr   bool
	}{
		{"BindingWinsOverOrigin", "https://example.com/bound", true, "https://example.com/origin", nil, "https://example.com/bound", false},
		{"BindingWinsOverUnreadableOrigin", "https://example.com/bound", true, "", originErr, "https://example.com/bound", false},
		{"OriginWhenNoBinding", "", false, "https://example.com/origin", nil, "https://example.com/origin", false},
		{"NeitherIsAnError", "", false, "", originErr, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := fabriccore.ChooseHubRepoURL(tt.recorded, tt.found, tt.origin, tt.originErr)
			if got != tt.want || (err != nil) != tt.wantErr {
				t.Fatalf("ChooseHubRepoURL(%q, %v, %q, %v) = (%q, %v); want (%q, error %v)",
					tt.recorded, tt.found, tt.origin, tt.originErr, got, err, tt.want, tt.wantErr)
			}
			if !tt.wantErr {
				return
			}
			if !errors.Is(err, originErr) {
				t.Errorf("ChooseHubRepoURL error = %v; want it to wrap the origin failure", err)
			}
			for _, source := range []string{".lym-warp", "origin"} {
				if !strings.Contains(err.Error(), source) {
					t.Errorf("ChooseHubRepoURL error = %q; want it to name %q", err, source)
				}
			}
		})
	}
}
