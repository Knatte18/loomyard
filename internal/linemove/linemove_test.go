// linemove_test.go pins the texts that Between and Within give, and the inputs they refuse.
// Every test here is in tier 0: the moves run over in-memory texts and touch no file.

package linemove_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/linemove"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestBetween(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name            string
		source          string
		span            linemove.Span
		destination     string
		at              int
		wantSource      string
		wantDestination string
		wantErr         bool
	}{
		{
			name:            "AppendClosesGapAndSetsBlockOff",
			source:          "package a\n\n// F does.\nfunc F() {}\n\nfunc G() {}\n",
			span:            linemove.Span{Start: 3, End: 4},
			destination:     "package b\n\nfunc H() {}\n",
			at:              linemove.Append,
			wantSource:      "package a\n\nfunc G() {}\n",
			wantDestination: "package b\n\nfunc H() {}\n\n// F does.\nfunc F() {}\n",
		},
		{
			name:            "InsertBeforeLineSetsBothEndsOff",
			source:          "a\nb\n",
			span:            linemove.Span{Start: 2, End: 2},
			destination:     "x\ny\n",
			at:              2,
			wantSource:      "a\n",
			wantDestination: "x\n\nb\n\ny\n",
		},
		{
			name:            "InsertBesideBlankLinesAddsNone",
			source:          "f\n",
			span:            linemove.Span{Start: 1, End: 1},
			destination:     "x\n\n\ny\n",
			at:              3,
			wantSource:      "",
			wantDestination: "x\n\nf\n\ny\n",
		},
		{
			name:            "CutAtStartDropsFollowingBlank",
			source:          "f\n\ng\n",
			span:            linemove.Span{Start: 1, End: 1},
			destination:     "",
			at:              linemove.Append,
			wantSource:      "g\n",
			wantDestination: "f\n",
		},
		{
			name:            "CutAtEndDropsPrecedingBlank",
			source:          "g\n\nf\n",
			span:            linemove.Span{Start: 3, End: 3},
			destination:     "",
			at:              linemove.Append,
			wantSource:      "g\n",
			wantDestination: "f\n",
		},
		{
			name:            "CutBetweenTextLinesKeepsNeighbours",
			source:          "a\nf\n\nb\n",
			span:            linemove.Span{Start: 2, End: 2},
			destination:     "",
			at:              linemove.Append,
			wantSource:      "a\n\nb\n",
			wantDestination: "f\n",
		},
		{
			name:            "MissingFinalBreaksGainOne",
			source:          "a\n\nf",
			span:            linemove.Span{Start: 3, End: 3},
			destination:     "x",
			at:              linemove.Append,
			wantSource:      "a\n",
			wantDestination: "x\n\nf\n",
		},
		{
			name:            "CRLFLinesKeepTheirBytes",
			source:          "f\r\n\r\ng\r\n",
			span:            linemove.Span{Start: 1, End: 1},
			destination:     "x\r\n",
			at:              linemove.Append,
			wantSource:      "g\r\n",
			wantDestination: "x\r\n\r\nf\r\n",
		},
		{
			name:            "CutClosesARunOfBlankLines",
			source:          "a\n\n\nf\n\nb\n",
			span:            linemove.Span{Start: 4, End: 4},
			destination:     "",
			at:              linemove.Append,
			wantSource:      "a\n\nb\n",
			wantDestination: "f\n",
		},
		{
			name:            "CutLeavesNoTrailingBlank",
			source:          "a\nf\n\n",
			span:            linemove.Span{Start: 2, End: 2},
			destination:     "",
			at:              linemove.Append,
			wantSource:      "a\n",
			wantDestination: "f\n",
		},
		{
			name:            "CRLFTextGainsCRLFBreak",
			source:          "f\r\n\r\ng",
			span:            linemove.Span{Start: 3, End: 3},
			destination:     "w\r\nx",
			at:              linemove.Append,
			wantSource:      "f\r\n",
			wantDestination: "w\r\nx\r\n\r\ng\r\n",
		},
		{
			name:            "ByteOrderMarksStayAtTheStart",
			source:          "\ufefff\n\ng\n",
			span:            linemove.Span{Start: 1, End: 1},
			destination:     "\ufeffx\n",
			at:              1,
			wantSource:      "\ufeffg\n",
			wantDestination: "\ufefff\n\nx\n",
		},
		{name: "SpanPastEndRefused", source: "a\nb\n", span: linemove.Span{Start: 2, End: 3}, at: linemove.Append, wantErr: true},
		{name: "SpanEndingBeforeStartRefused", source: "a\nb\n", span: linemove.Span{Start: 2, End: 1}, at: linemove.Append, wantErr: true},
		{name: "LinePastDestinationRefused", source: "a\n", span: linemove.Span{Start: 1, End: 1}, destination: "x\n", at: 3, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			gotSource, gotDestination, err := linemove.Between([]byte(tt.source), tt.span, []byte(tt.destination), tt.at)
			if tt.wantErr {
				if err == nil {
					t.Errorf("Between(%q, %v, %q, %d) = nil error; want an error", tt.source, tt.span, tt.destination, tt.at)
				}
				return
			}
			if err != nil {
				t.Fatalf("Between(%q, %v, %q, %d) failed: %v", tt.source, tt.span, tt.destination, tt.at, err)
			}
			if string(gotSource) != tt.wantSource {
				t.Errorf("Between(...) source = %q; want %q", gotSource, tt.wantSource)
			}
			if string(gotDestination) != tt.wantDestination {
				t.Errorf("Between(...) destination = %q; want %q", gotDestination, tt.wantDestination)
			}
		})
	}
}

func TestWithin(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		content string
		span    linemove.Span
		at      int
		want    string
		wantErr bool
	}{
		{name: "MoveDown", content: "a\n\nb\n\nc\n", span: linemove.Span{Start: 1, End: 1}, at: linemove.Append, want: "b\n\nc\n\na\n"},
		{name: "MoveUp", content: "a\n\nb\n\nc\n", span: linemove.Span{Start: 5, End: 5}, at: 1, want: "c\n\na\n\nb\n"},
		{name: "MoveBetweenLaterLines", content: "a\n\nb\n\nc\n", span: linemove.Span{Start: 1, End: 1}, at: 4, want: "b\n\na\n\nc\n"},
		{name: "ByteOrderMarkStaysAtTheStart", content: "\ufeffa\n\nb\n", span: linemove.Span{Start: 1, End: 1}, at: linemove.Append, want: "\ufeffb\n\na\n"},
		{name: "LineInsideSpanRefused", content: "a\nb\nc\n", span: linemove.Span{Start: 1, End: 2}, at: 2, wantErr: true},
		{name: "LinePastEndRefused", content: "a\nb\n", span: linemove.Span{Start: 1, End: 1}, at: 4, wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			noComment := func(first, last int) bool { return false }
			got, err := linemove.Within([]byte(tt.content), tt.span, tt.at, noComment)
			if tt.wantErr {
				if err == nil {
					t.Errorf("Within(%q, %v, %d) = nil error; want an error", tt.content, tt.span, tt.at)
				}
				return
			}
			if err != nil {
				t.Fatalf("Within(%q, %v, %d) failed: %v", tt.content, tt.span, tt.at, err)
			}
			if string(got) != tt.want {
				t.Errorf("Within(%q, %v, %d) = %q; want %q", tt.content, tt.span, tt.at, got, tt.want)
			}
		})
	}
}
