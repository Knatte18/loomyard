// `farmresults_test.go` covers how a farm attempt joins the chunks of the farm's results file and written files.
// It also covers how the attempt copies the written files into the worktree and reports those it could not.

package gatecli

import (
	"bytes"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmwire"
)

func TestFarmResultsFile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name         string
		chunks       []farmwire.ResultsChunk
		wantComplete bool
		// wantContent is the file's content, checked only for a complete file.
		wantContent string
	}{
		{"ChunksInOrderJoinIntoTheFile", []farmwire.ResultsChunk{{Offset: 0, Data: []byte("ab")}, {Offset: 2, Data: []byte("cd"), Last: true}}, true, "abcd"},
		{"AnEmptyLastChunkEndsAnEmptyFile", []farmwire.ResultsChunk{{Offset: 0, Last: true}}, true, ""},
		{"AGapLeavesTheFileIncomplete", []farmwire.ResultsChunk{{Offset: 0, Data: []byte("ab")}, {Offset: 5, Data: []byte("cd"), Last: true}}, false, ""},
		{"ChunksAfterAGapAreDropped", []farmwire.ResultsChunk{{Offset: 0, Data: []byte("ab")}, {Offset: 5, Data: []byte("x")}, {Offset: 2, Data: []byte("cd"), Last: true}}, false, ""},
		{"AChunkPastTheCapLeavesTheFileIncomplete", []farmwire.ResultsChunk{{Offset: 0, Data: make([]byte, farmwire.MaxResultsFileBytes+1), Last: true}}, false, ""},
		{"ChunksWithNoLastOneLeaveTheFileIncomplete", []farmwire.ResultsChunk{{Offset: 0, Data: []byte("ab")}}, false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "gate.xml")
			file := &farmResultsFile{path: path}

			for _, chunk := range tt.chunks {
				if err := file.ReceiveResults(chunk); err != nil {
					t.Fatalf("ReceiveResults(offset %d, %d bytes) error = %v; want nil", chunk.Offset, len(chunk.Data), err)
				}
			}

			if got := file.complete(); got != tt.wantComplete {
				t.Fatalf("complete() = %t; want %t", got, tt.wantComplete)
			}
			if !tt.wantComplete {
				return
			}
			content, err := os.ReadFile(path)
			if err != nil || string(content) != tt.wantContent {
				t.Errorf("results file = %q, error %v; want %q", content, err, tt.wantContent)
			}
		})
	}
}

func TestFarmWrittenFilesCopyBack(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	whole := func(path, content string) farmwire.WrittenChunk {
		return farmwire.WrittenChunk{Path: path, Mode: 0o644, Data: []byte(content), Last: true}
	}
	tests := []struct {
		name string
		// held are the worktree's files before the copy, by slash path.
		held map[string]string
		// sent are the files the run was sent, by slash path; nil means those of held.
		sent   map[string]string
		chunks []farmwire.WrittenChunk
		// names are the files the run's result names as written.
		names []string
		// keptHome are the uncommitted secret files the machine did not send.
		keptHome    []string
		wantCopied  []string
		wantRefused []string
		wantSecret  []string
		wantEdited  []string
		wantDropped []string
		// want are the worktree's files after the copy, by slash path.
		want map[string]string
		// wantExecutable, when set, is the file that must be executable after the copy.
		wantExecutable string
	}{
		{
			name: "AFileInTwoChunksReplacesTheWorktreesCopy",
			held: map[string]string{"pkg/golden.txt": "old\n"},
			chunks: []farmwire.WrittenChunk{
				{Path: "pkg/golden.txt", Mode: 0o644, Data: []byte("regen")},
				{Path: "pkg/golden.txt", Mode: 0o644, Offset: 5, Data: []byte("erated\n"), Last: true},
			},
			names: []string{"pkg/golden.txt"}, wantCopied: []string{"pkg/golden.txt"},
			want: map[string]string{"pkg/golden.txt": "regenerated\n"},
		},
		{
			name:   "ANewFileIsMadeWithItsDirectories",
			chunks: []farmwire.WrittenChunk{whole("new/dir/file.txt", "x")},
			names:  []string{"new/dir/file.txt"}, wantCopied: []string{"new/dir/file.txt"},
			want: map[string]string{"new/dir/file.txt": "x"},
		},
		{
			name:   "AFileTheWorktreeHoldsUnchangedIsLeftAsItIs",
			held:   map[string]string{"same.txt": "same\n"},
			chunks: []farmwire.WrittenChunk{whole("same.txt", "same\n")},
			names:  []string{"same.txt"},
			want:   map[string]string{"same.txt": "same\n"},
		},
		{
			name:   "ASecretFileKeptHomeIsNotOverwritten",
			held:   map[string]string{"credentials.json": "mine\n"},
			chunks: []farmwire.WrittenChunk{whole("credentials.json", "the farm's\n")},
			names:  []string{"credentials.json"}, keptHome: []string{"credentials.json"}, wantSecret: []string{"credentials.json"},
			want: map[string]string{"credentials.json": "mine\n"},
		},
		{
			name: "AFileEditedMadeOrDeletedSinceTheTreeWasSentIsLeftAsItIs",
			held: map[string]string{"edited.txt": "mine\n", "made.txt": "mine\n"},
			sent: map[string]string{"edited.txt": "old\n", "deleted.txt": "old\n"},
			chunks: []farmwire.WrittenChunk{
				whole("edited.txt", "the farm's\n"), whole("made.txt", "the farm's\n"), whole("deleted.txt", "the farm's\n"),
			},
			names:      []string{"edited.txt", "made.txt", "deleted.txt"},
			wantEdited: []string{"edited.txt", "made.txt", "deleted.txt"},
			want:       map[string]string{"edited.txt": "mine\n", "made.txt": "mine\n"},
		},
		{
			name:   "AnEditToWhatTheFarmWroteIsNamedNowhere",
			held:   map[string]string{"golden.txt": "new\n"},
			sent:   map[string]string{"golden.txt": "old\n"},
			chunks: []farmwire.WrittenChunk{whole("golden.txt", "new\n")},
			names:  []string{"golden.txt"},
			want:   map[string]string{"golden.txt": "new\n"},
		},
		{
			name: "AFileWithAGapIsDropped",
			held: map[string]string{"golden.txt": "old\n"},
			chunks: []farmwire.WrittenChunk{
				{Path: "golden.txt", Data: []byte("ab")},
				{Path: "golden.txt", Offset: 5, Data: []byte("cd"), Last: true},
			},
			names: []string{"golden.txt"}, wantDropped: []string{"golden.txt"},
			want: map[string]string{"golden.txt": "old\n"},
		},
		{
			name:  "ANamedFileTheFarmDidNotSendIsDropped",
			names: []string{"missing.txt"}, wantDropped: []string{"missing.txt"},
			want: map[string]string{},
		},
		{
			name:   "AFilePastTheCapIsDropped",
			chunks: []farmwire.WrittenChunk{{Path: "big.bin", Data: make([]byte, farmwire.MaxWrittenBytes+1), Last: true}},
			names:  []string{"big.bin"}, wantDropped: []string{"big.bin"},
			want: map[string]string{},
		},
		{
			name:   "APathOutsideTheWorktreeIsRefused",
			chunks: []farmwire.WrittenChunk{whole("../outside.txt", "x")},
			names:  []string{"../outside.txt"}, wantRefused: []string{"../outside.txt"},
			want: map[string]string{},
		},
		{
			name:   "AGitHookIsRefused",
			chunks: []farmwire.WrittenChunk{whole(".git/hooks/pre-commit", "x")},
			names:  []string{".git/hooks/pre-commit"}, wantRefused: []string{".git/hooks/pre-commit"},
			want: map[string]string{},
		},
		{
			name:   "ALinkedWorktreesGitFileIsRefused",
			chunks: []farmwire.WrittenChunk{whole(".git", "x")},
			names:  []string{".git"}, wantRefused: []string{".git"},
			want: map[string]string{},
		},
		{
			name: "CodeAndBuildConfigurationAreRefused",
			held: map[string]string{"pkg/a.go": "package pkg\n"},
			chunks: []farmwire.WrittenChunk{
				whole("pkg/a.go", "x"), whole("pkg/new_test.go", "x"), whole("go.mod", "x"), whole("tests/conftest.py", "x"),
				whole("node_modules/m/index.js", "x"), whole("App/App.csproj", "x"), whole("pkg/testdata/../a.go", "x"),
				whole("pkg/a.GO", "x"), whole("crate/CARGO.TOML", "x"), whole("pyproject.toml", "x"), whole("pytest.ini", "x"),
				whole("App/App.fsproj", "x"), whole("App/App.VBPROJ", "x"), whole("App.slnx", "x"),
			},
			names: []string{"pkg/a.go", "pkg/new_test.go", "go.mod", "tests/conftest.py", "node_modules/m/index.js", "App/App.csproj",
				"pkg/testdata/../a.go", "pkg/a.GO", "crate/CARGO.TOML", "pyproject.toml", "pytest.ini",
				"App/App.fsproj", "App/App.VBPROJ", "App.slnx"},
			wantRefused: []string{"pkg/a.go", "pkg/new_test.go", "go.mod", "tests/conftest.py", "node_modules/m/index.js", "App/App.csproj",
				"pkg/testdata/../a.go", "pkg/a.GO", "crate/CARGO.TOML", "pyproject.toml", "pytest.ini",
				"App/App.fsproj", "App/App.VBPROJ", "App.slnx"},
			want: map[string]string{"pkg/a.go": "package pkg\n"},
		},
		{
			name:   "AHiddenFileAndOneInAHiddenDirectoryAreRefused",
			chunks: []farmwire.WrittenChunk{whole(".envrc", "x"), whole("sub/.claude/settings.json", "x")},
			names:  []string{".envrc", "sub/.claude/settings.json"}, wantRefused: []string{".envrc", "sub/.claude/settings.json"},
			want: map[string]string{},
		},
		{
			name:   "SourceAmongATestsFixturesIsCopied",
			held:   map[string]string{"pkg/testdata/golden.go": "old\n"},
			chunks: []farmwire.WrittenChunk{whole("pkg/testdata/golden.go", "new\n")},
			names:  []string{"pkg/testdata/golden.go"}, wantCopied: []string{"pkg/testdata/golden.go"},
			want: map[string]string{"pkg/testdata/golden.go": "new\n"},
		},
		{
			name:   "AnExecutableBitAloneIsCopied",
			held:   map[string]string{"run.sh": "x\n"},
			chunks: []farmwire.WrittenChunk{{Path: "run.sh", Mode: 0o755, Data: []byte("x\n"), Last: true}},
			names:  []string{"run.sh"}, wantCopied: []string{"run.sh"},
			want:           map[string]string{"run.sh": "x\n"},
			wantExecutable: "run.sh",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			parent := t.TempDir()
			root := filepath.Join(parent, "worktree")
			for name, content := range tt.held {
				path := filepath.Join(root, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.MkdirAll(root, 0o755); err != nil {
				t.Fatal(err)
			}
			var written farmWrittenFiles
			for _, chunk := range tt.chunks {
				if err := written.ReceiveWritten(chunk); err != nil {
					t.Fatalf("ReceiveWritten(%s at %d) error = %v; want nil", chunk.Path, chunk.Offset, err)
				}
			}

			sentContents := tt.sent
			if sentContents == nil {
				sentContents = tt.held
			}
			sent := sentFiles{}
			for name, content := range sentContents {
				sent[name] = gitrepo.BlobName([]byte(content))
			}

			back := written.copyBack(root, tt.names, tt.keptHome, farmBase{files: []sentFiles{sent}, sendings: &farmSendings{}})

			wantBack := writtenBack{
				copied: tt.wantCopied, refused: tt.wantRefused, secret: tt.wantSecret, edited: tt.wantEdited, dropped: tt.wantDropped,
			}
			if !reflect.DeepEqual(back, wantBack) {
				t.Errorf("copyBack(%q, %q) = %+v; want %+v", tt.names, tt.keptHome, back, wantBack)
			}
			got := map[string]string{}
			err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
				if err != nil || entry.IsDir() {
					return err
				}
				content, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				relative, err := filepath.Rel(root, path)
				got[filepath.ToSlash(relative)] = string(content)
				return err
			})
			if err != nil || !maps.Equal(got, tt.want) {
				t.Errorf("worktree after copyBack() = %q, %v; want %q", got, err, tt.want)
			}
			if _, err := os.Stat(filepath.Join(parent, "outside.txt")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("stat of the file beside the worktree = %v; want it absent", err)
			}
			if tt.wantExecutable != "" {
				info, err := os.Stat(filepath.Join(root, tt.wantExecutable))
				if err != nil || info.Mode().Perm()&0o111 != 0o111 {
					t.Errorf("stat %s = %v, %v; want it executable", tt.wantExecutable, info, err)
				}
			}
		})
	}

	const (
		dropped = "gate test: tier0 on the farm machine box wrote files in its tree that the farm dropped, " +
			"so the worktree lacks what the run wrote there: "
		wayForward = "; way forward: have the tests write outside the tree, or make those files in the worktree without a gate call, " +
			"then re-run the same command"
	)
	reports := []struct {
		name   string
		chunks []farmwire.WrittenChunk
		result farmwire.RunResult
		// wantLines are the lines on stderr and in the log, in order.
		wantLines []string
		// wantCauses are the lines among them that are causes too.
		wantCauses []string
	}{
		{
			name:       "AFileNotSentAndTheUnnamedOnesAreNamedAsDropped",
			result:     farmwire.RunResult{Written: []string{"missing.txt"}, WrittenUnnamed: 3},
			wantLines:  []string{dropped + `"missing.txt" and 3 more it did not name` + wayForward},
			wantCauses: []string{dropped + `"missing.txt" and 3 more it did not name` + wayForward},
		},
		{
			name:      "ACopiedFileIsNoCause",
			chunks:    []farmwire.WrittenChunk{whole("new.txt", "x")},
			result:    farmwire.RunResult{Written: []string{"new.txt"}},
			wantLines: []string{`gate test: tier0 on the farm machine box wrote files in its tree, copied back to the worktree: "new.txt"`},
		},
		{
			name:   "ARefusedFileIsNamedAsNotCopiedBack",
			chunks: []farmwire.WrittenChunk{whole("a.go", "x")},
			result: farmwire.RunResult{Written: []string{"a.go"}},
			wantLines: []string{"gate test: tier0 on the farm machine box wrote files that could run code on this machine, " +
				`which are not copied back to the worktree: "a.go"` + wayForward},
			wantCauses: []string{"gate test: tier0 on the farm machine box wrote files that could run code on this machine, " +
				`which are not copied back to the worktree: "a.go"` + wayForward},
		},
		{
			name:       "TheCountedOnesAreNamedAsDropped",
			result:     farmwire.RunResult{WrittenUnnamed: 1, WrittenUncarried: 2},
			wantLines:  []string{dropped + "1 file it did not name and 2 deletions or non-regular files it did not carry" + wayForward},
			wantCauses: []string{dropped + "1 file it did not name and 2 deletions or non-regular files it did not carry" + wayForward},
		},
		{
			name:   "UnknownWritesAreSaidSo",
			result: farmwire.RunResult{WrittenUnknown: true},
			wantLines: []string{"gate test: tier0 on the farm machine box: the farm could not list the files the run wrote in its tree, " +
				"so the worktree may lack what the run wrote there" + wayForward},
			wantCauses: []string{"gate test: tier0 on the farm machine box: the farm could not list the files the run wrote in its tree, " +
				"so the worktree may lack what the run wrote there" + wayForward},
		},
	}
	for _, tt := range reports {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var written farmWrittenFiles
			for _, chunk := range tt.chunks {
				if err := written.ReceiveWritten(chunk); err != nil {
					t.Fatalf("ReceiveWritten(%s) error = %v; want nil", chunk.Path, err)
				}
			}
			var farm tierResult
			farm.record.Outcome = "passed"
			var stderr bytes.Buffer

			copyBackWritten(&farm, &stderr, t.TempDir(), "tier0", "box", &written, tt.result, nil, farmBase{sendings: &farmSendings{}})

			want := strings.Join(tt.wantLines, "\n") + "\n"
			if stderr.String() != want || string(farm.log) != want {
				t.Errorf("copyBackWritten() stderr = %q, log = %q; want both %q", stderr.String(), farm.log, want)
			}
			if !slices.Equal(farm.causes, tt.wantCauses) || farm.record.Outcome != "passed" {
				t.Errorf("copyBackWritten() causes = %q, outcome %q; want %q, passed", farm.causes, farm.record.Outcome, tt.wantCauses)
			}
		})
	}
}
