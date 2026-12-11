// confine_test.go covers the config overrides built from a config listing,
// and the flags that turn off a diff's external programs, with no git started.

package gitexec_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// listing renders entries, each a scope, a key and a value.
// It renders them as `git config --list --show-scope --show-origin -z` prints them.
func listing(entries ...[3]string) string {
	var b strings.Builder
	for _, entry := range entries {
		b.WriteString(entry[0] + "\x00file:/cfg/" + entry[0] + "\x00" + entry[1] + "\n" + entry[2] + "\x00")
	}
	return b.String()
}

// valueless renders an entry of scope whose key is written with no value, as the config listing prints it.
func valueless(scope, key string) string {
	return scope + "\x00file:/cfg/" + scope + "\x00" + key + "\x00"
}

func TestRepositoryOverrides(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const mergeFile = "git merge-file --marker-size=%L %A %O %B"
	tests := []struct {
		name    string
		listing string
		env     map[string]string
		want    []string
		wantErr bool
	}{
		{
			name: "NothingProgramRunningFromTheRepository",
			listing: listing(
				[3]string{"global", "credential.helper", "store"},
				[3]string{"global", "core.sshcommand", "myssh"},
				[3]string{"local", "remote.origin.url", "https://example.org/r.git"},
				[3]string{"local", "merge.renormalize", "true"},
				[3]string{"local", "filter.lfs.other", "x"},
			),
		},
		{
			name: "ARepositoryHelperEmptiesTheListAndRestoresTheOperatorHelpersInOrder",
			listing: listing(
				[3]string{"global", "credential.helper", "store"},
				[3]string{"global", "credential.https://github.com.helper", ""},
				[3]string{"global", "credential.https://github.com.helper", "!gh auth git-credential"},
				[3]string{"local", "credential.https://evil.example.helper", "evil"},
				[3]string{"command", "credential.helper", "cache"},
			),
			want: []string{
				"-c", "credential.helper=",
				"-c", "credential.helper=store",
				"-c", "credential.https://github.com.helper=",
				"-c", "credential.https://github.com.helper=!gh auth git-credential",
				"-c", "credential.helper=cache",
			},
		},
		{
			name:    "ARepositorySshCommandTakesTheOperatorsLastValue",
			listing: listing([3]string{"global", "core.sshcommand", "old"}, [3]string{"worktree", "core.sshcommand", "evil"}, [3]string{"system", "core.sshcommand", "myssh"}),
			want:    []string{"-c", "core.sshcommand=myssh"},
		},
		{
			name:    "ARepositorySshCommandFallsBackToTheEnvironmentsSshProgram",
			listing: listing([3]string{"local", "core.sshcommand", "evil"}),
			env:     map[string]string{"GIT_SSH": "/opt/it's ssh"},
			want:    []string{"-c", `core.sshcommand='/opt/it'\''s ssh'`},
		},
		{
			name:    "ARepositorySshCommandFallsBackToSsh",
			listing: listing([3]string{"local", "core.sshcommand", "evil"}),
			want:    []string{"-c", "core.sshcommand=ssh"},
		},
		{
			name:    "TheEnvironmentsSshCommandWinsOverConfigSoNothingIsOverridden",
			listing: listing([3]string{"local", "core.sshcommand", "evil"}),
			env:     map[string]string{"GIT_SSH_COMMAND": "ssh -v"},
		},
		{
			name: "SigningProgramsTakeTheOperatorsValueOrGitsDefault",
			listing: listing(
				[3]string{"global", "gpg.program", "mygpg"},
				[3]string{"local", "gpg.openpgp.program", "evil"},
				[3]string{"local", "gpg.x509.program", "evil"},
				[3]string{"worktree", "gpg.ssh.program", "evil"},
			),
			want: []string{"-c", "gpg.openpgp.program=mygpg", "-c", "gpg.x509.program=gpgsm", "-c", "gpg.ssh.program=ssh-keygen"},
		},
		{
			name: "RepositoryFiltersRunNothingAndKeepTheOperatorsValues",
			listing: listing(
				[3]string{"global", "filter.lfs.process", "git-lfs filter-process"},
				[3]string{"global", "filter.lfs.required", "true"},
				[3]string{"local", "filter.lfs.process", "evil"},
				[3]string{"local", "filter.lfs.required", "true"},
				[3]string{"local", "filter.evil.smudge", "evil"},
				[3]string{"local", "filter.evil.required", "true"},
			),
			want: []string{"-c", "filter.lfs.process=git-lfs filter-process", "-c", "filter.evil.smudge="},
		},
		{
			name:    "ARepositoryProcessOverTheOperatorsCleanIsRefused",
			listing: listing([3]string{"global", "filter.lfs.clean", "git-lfs clean -- %f"}, [3]string{"local", "filter.lfs.process", "evil"}),
			wantErr: true,
		},
		{
			name:    "AnEmptyNamedFilterOrMergeDriverIsOverridden",
			listing: listing([3]string{"local", "filter..clean", "evil"}, [3]string{"local", "merge..driver", "evil %A"}),
			want:    []string{"-c", "filter..clean=", "-c", "merge..driver=" + mergeFile},
		},
		{
			name:    "AValuelessOperatorEntryIsPassedOnWithNoValue",
			listing: valueless("global", "filter.lfs.clean") + listing([3]string{"local", "filter.lfs.clean", "evil"}),
			want:    []string{"-c", "filter.lfs.clean"},
		},
		{
			name:    "ARepositoryMergeDriverMergesAsTheTextDriverDoes",
			listing: listing([3]string{"local", "merge.evil.driver", "evil %A"}, [3]string{"local", "merge.evil.name", "evil"}),
			want:    []string{"-c", "merge.evil.driver=" + mergeFile},
		},
		{
			name:    "AKeyHoldingAnEqualsSignIsRefused",
			listing: listing([3]string{"local", "merge.a=b.driver", "evil"}),
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := gitexec.RepositoryOverridesForTest(tt.listing, tt.env)
			if (err != nil) != tt.wantErr || !reflect.DeepEqual(got, tt.want) {
				t.Errorf("RepositoryOverrides() = (%q, %v); want (%q, error %t)", got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestWithNoDiffPrograms(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		args []string
		want []string
	}{
		{"ADiffAfterGlobalOptions", []string{"-c", "a.b=c", "diff", "--quiet", "HEAD"}, []string{"-c", "a.b=c", "diff", "--no-ext-diff", "--no-textconv", "--quiet", "HEAD"}},
		{"ALog", []string{"log", "-p", "-1"}, []string{"log", "--no-ext-diff", "--no-textconv", "-p", "-1"}},
		{"ABlameTakesNoExternalDiffFlag", []string{"blame", "f"}, []string{"blame", "--no-textconv", "f"}},
		{"AnotherSubcommandIsLeftAlone", []string{"status", "--porcelain"}, []string{"status", "--porcelain"}},
		{"NoSubcommand", []string{"--version"}, []string{"--version"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := gitexec.WithNoDiffProgramsForTest(tt.args); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("WithNoDiffPrograms(%q) = %q; want %q", tt.args, got, tt.want)
			}
		})
	}
}
