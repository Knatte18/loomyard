// desktoplauncher_test.go covers the launcher files Add writes, Remove takes away and Shortnames lists.
// Each test works in a temporary desktop.

package desktoplauncher_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/desktoplauncher"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// desktopFiles returns the names of the files in dir, in name order.
func desktopFiles(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func TestAddRemove_KeepTheAllHubsLauncherWhileAnyHubHasOne(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		form      desktoplauncher.Form
		extension string
		// earlier is the text of alpha's launcher from when it was named and titled by the shortname.
		earlier string
		// alphaFile and betaFile are the launchers' files while the hubs' full names differ.
		alphaFile, betaFile string
		// sharedFiles are alpha's and beta's files while both have the full name apple.
		sharedFiles []string
	}{
		{
			form: desktoplauncher.FormFreedesktop, extension: ".desktop",
			earlier: "[Desktop Entry]\nType=Application\nName=lym: alpha\nComment=Runs lym machine start alpha on this machine\n" +
				`Exec=bash -lc "'/opt/lym' machine start alpha; echo; read -r -p 'Press Enter to close this window' _"` +
				"\nTerminal=true\nIcon=utilities-terminal\n",
			alphaFile: "lym-hub-alpha.desktop", betaFile: "lym-hub-beta.desktop",
			sharedFiles: []string{"lym-hub-alpha.desktop", "lym-hub-beta.desktop"},
		},
		{
			form: desktoplauncher.FormWindowsWSL, extension: ".cmd",
			earlier:   "@echo off\r\nrem lym: alpha\r\nwsl.exe -- bash -lc \"'/opt/lym' machine start alpha\"\r\npause\r\n",
			alphaFile: "lym-hub-apple.cmd", betaFile: "lym-hub-banana.cmd",
			sharedFiles: []string{"lym-hub-apple (alpha).cmd", "lym-hub-apple (beta).cmd"},
		},
		{
			form: desktoplauncher.FormWindows, extension: ".cmd",
			earlier:   "@echo off\r\nrem lym: alpha\r\n\"/opt/lym\" machine start alpha\r\npause\r\n",
			alphaFile: "lym-hub-apple.cmd", betaFile: "lym-hub-banana.cmd",
			sharedFiles: []string{"lym-hub-apple (alpha).cmd", "lym-hub-apple (beta).cmd"},
		},
	}
	hubs := []desktoplauncher.Hub{{Shortname: "alpha", FullName: "apple"}, {Shortname: "beta", FullName: "banana"}}
	sharing := []desktoplauncher.Hub{{Shortname: "alpha", FullName: "apple"}, {Shortname: "beta", FullName: "apple"}}
	for _, tt := range tests {
		t.Run(string(tt.form), func(t *testing.T) {
			t.Parallel()
			desktop := desktoplauncher.Desktop{Dir: t.TempDir(), Form: tt.form}
			unrelated := filepath.Join(desktop.Dir, "lym-hub-notes.txt")
			if err := os.WriteFile(unrelated, nil, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(desktop.Dir, "lym-hub-alpha"+tt.extension), []byte(tt.earlier), 0o644); err != nil {
				t.Fatal(err)
			}
			if got, err := desktop.Shortnames(); err != nil || !slices.Equal(got, []string{"alpha"}) {
				t.Errorf("Shortnames() over an earlier launcher = %v, %v; want [alpha]", got, err)
			}

			// Beta's add alone renames alpha's launcher, both when the full names clash and when they no longer do.
			if err := desktop.Add("/opt/lym", "beta", sharing); err != nil {
				t.Fatalf("Add(beta) with a shared full name = %v", err)
			}
			wantShared := append(slices.Clone(tt.sharedFiles), "lym-hub-notes.txt", "lym-hubs"+tt.extension)
			if got := desktopFiles(t, desktop.Dir); !slices.Equal(got, wantShared) {
				t.Errorf("desktop with a shared full name = %v; want %v", got, wantShared)
			}
			for i, title := range []string{"lym: apple (alpha)", "lym: apple (beta)"} {
				if got, err := os.ReadFile(filepath.Join(desktop.Dir, tt.sharedFiles[i])); err != nil || !strings.Contains(string(got), title) {
					t.Errorf("launcher %s = %q, %v; want the title %q", tt.sharedFiles[i], got, err, title)
				}
			}
			if err := desktop.Add("/opt/lym", "beta", hubs); err != nil {
				t.Fatalf("Add(beta) = %v", err)
			}
			for _, number := range []int{2, 10} {
				if err := desktop.AddAccount("/opt/lym", number); err != nil {
					t.Fatalf("AddAccount(%d) = %v", number, err)
				}
			}

			wantBoth := []string{
				"lym-account-10" + tt.extension, "lym-account-2" + tt.extension,
				tt.alphaFile, tt.betaFile, "lym-hub-notes.txt", "lym-hubs" + tt.extension,
			}
			if got := desktopFiles(t, desktop.Dir); !slices.Equal(got, wantBoth) {
				t.Errorf("desktop after two adds = %v; want %v", got, wantBoth)
			}
			if got, err := desktop.Shortnames(); err != nil || !slices.Equal(got, []string{"alpha", "beta"}) {
				t.Errorf("Shortnames() = %v, %v; want [alpha beta]", got, err)
			}
			if got, err := desktop.AccountNumbers(); err != nil || !slices.Equal(got, []int{10, 2}) {
				t.Errorf("AccountNumbers() = %v, %v; want [10 2], in name order", got, err)
			}

			if err := desktop.Remove("alpha"); err != nil {
				t.Fatalf("Remove(alpha) = %v", err)
			}
			wantBeta := []string{
				"lym-account-10" + tt.extension, "lym-account-2" + tt.extension,
				tt.betaFile, "lym-hub-notes.txt", "lym-hubs" + tt.extension,
			}
			if got := desktopFiles(t, desktop.Dir); !slices.Equal(got, wantBeta) {
				t.Errorf("desktop after removing alpha = %v; want %v", got, wantBeta)
			}

			for _, shortname := range []string{"beta", "beta"} {
				if err := desktop.Remove(shortname); err != nil {
					t.Fatalf("Remove(%q) = %v", shortname, err)
				}
			}
			// The account launchers neither count as hubs nor keep the all-hubs launcher.
			wantAccountsOnly := []string{"lym-account-10" + tt.extension, "lym-account-2" + tt.extension, "lym-hub-notes.txt"}
			if got := desktopFiles(t, desktop.Dir); !slices.Equal(got, wantAccountsOnly) {
				t.Errorf("desktop after removing the last hub = %v; want %v", got, wantAccountsOnly)
			}
			if got, err := desktop.Shortnames(); err != nil || len(got) > 0 {
				t.Errorf("Shortnames() after removing the last hub = %v, %v; want none", got, err)
			}

			for _, number := range []int{10, 10} {
				if err := desktop.RemoveAccount(number); err != nil {
					t.Fatalf("RemoveAccount(%d) = %v", number, err)
				}
			}
			if got, err := desktop.AccountNumbers(); err != nil || !slices.Equal(got, []int{2}) {
				t.Errorf("AccountNumbers() after removing 10 = %v, %v; want [2]", got, err)
			}
			if err := desktop.RemoveAccount(2); err != nil {
				t.Fatalf("RemoveAccount(2) = %v", err)
			}
			if got := desktopFiles(t, desktop.Dir); !slices.Equal(got, []string{"lym-hub-notes.txt"}) {
				t.Errorf("desktop after removing every launcher = %v; want only the unrelated file", got)
			}
		})
	}
}

func TestAdd_WritesLaunchersRunningMachineStart(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		desktop desktoplauncher.Desktop
		lymPath string
		// file is the hub launcher's file name, and want its content.
		file string
		want string
		// allFile is the all-hubs launcher's file name, and wantAll its content.
		allFile string
		wantAll string
		// accountFile is the launcher file name of account 3, and wantAccount its content.
		accountFile string
		wantAccount string
		wantErr     bool
	}{
		{
			name:    "Freedesktop",
			desktop: desktoplauncher.Desktop{Form: desktoplauncher.FormFreedesktop},
			lymPath: "/opt/lym dev/lym",
			file:    "lym-hub-ly.desktop",
			want: "[Desktop Entry]\nType=Application\nName=lym: loomyard\nComment=Runs lym machine start ly on this machine\n" +
				`Exec=bash -lc "'/opt/lym dev/lym' machine start ly; echo; read -r -p 'Press Enter to close this window' _"` +
				"\nTerminal=true\nIcon=utilities-terminal\n",
			allFile: "lym-hubs.desktop",
			wantAll: "[Desktop Entry]\nType=Application\nName=lym: start every hub\nComment=Runs lym machine start on this machine\n" +
				`Exec=bash -lc "'/opt/lym dev/lym' machine start; echo; read -r -p 'Press Enter to close this window' _"` +
				"\nTerminal=true\nIcon=utilities-terminal\n",
			accountFile: "lym-account-3.desktop",
			wantAccount: "[Desktop Entry]\nType=Application\nName=lym: Claude account 3\nComment=Runs lym claude login 3 on this machine\n" +
				`Exec=bash -lc "'/opt/lym dev/lym' claude login 3; echo; read -r -p 'Press Enter to close this window' _"` +
				"\nTerminal=true\nIcon=utilities-terminal\n",
		},
		{
			name:    "FreedesktopEscapesExecSpecials",
			desktop: desktoplauncher.Desktop{Form: desktoplauncher.FormFreedesktop},
			lymPath: `/opt/100%$x\lym`,
			file:    "lym-hub-ly.desktop",
			want: "[Desktop Entry]\nType=Application\nName=lym: loomyard\nComment=Runs lym machine start ly on this machine\n" +
				`Exec=bash -lc "'/opt/100%%\\$x\\\\lym' machine start ly; echo; read -r -p 'Press Enter to close this window' _"` +
				"\nTerminal=true\nIcon=utilities-terminal\n",
		},
		{
			name:        "WindowsWSL",
			desktop:     desktoplauncher.Desktop{Form: desktoplauncher.FormWindowsWSL, Distro: "Ubuntu-24.04"},
			lymPath:     "/home/u/go/bin/lym",
			file:        "lym-hub-loomyard.cmd",
			want:        "@echo off\r\nrem lym: loomyard\r\nwsl.exe -d \"Ubuntu-24.04\" -- bash -lc \"'/home/u/go/bin/lym' machine start ly\"\r\npause\r\n",
			allFile:     "lym-hubs.cmd",
			wantAll:     "@echo off\r\nrem lym: start every hub\r\nwsl.exe -d \"Ubuntu-24.04\" -- bash -lc \"'/home/u/go/bin/lym' machine start\"\r\npause\r\n",
			accountFile: "lym-account-3.cmd",
			wantAccount: "@echo off\r\nrem lym: Claude account 3\r\nwsl.exe -d \"Ubuntu-24.04\" -- bash -lc \"'/home/u/go/bin/lym' claude login 3\"\r\npause\r\n",
		},
		{
			name:    "WindowsWSLDefaultDistroDoublesPercent",
			desktop: desktoplauncher.Desktop{Form: desktoplauncher.FormWindowsWSL},
			lymPath: "/opt/50%/lym",
			file:    "lym-hub-loomyard.cmd",
			want:    "@echo off\r\nrem lym: loomyard\r\nwsl.exe -- bash -lc \"'/opt/50%%/lym' machine start ly\"\r\npause\r\n",
		},
		{
			name:    "WindowsWSLRefusesADoubleQuote",
			desktop: desktoplauncher.Desktop{Form: desktoplauncher.FormWindowsWSL},
			lymPath: `/opt/"x"/lym`,
			wantErr: true,
		},
		{
			name:    "WindowsWSLRefusesADollarSign",
			desktop: desktoplauncher.Desktop{Form: desktoplauncher.FormWindowsWSL},
			lymPath: "/opt/$x/lym",
			wantErr: true,
		},
		{
			name:    "WindowsWSLRefusesABackquote",
			desktop: desktoplauncher.Desktop{Form: desktoplauncher.FormWindowsWSL},
			lymPath: "/opt/`x`/lym",
			wantErr: true,
		},
		{
			name:    "WindowsWSLRefusesABackslash",
			desktop: desktoplauncher.Desktop{Form: desktoplauncher.FormWindowsWSL},
			lymPath: `/opt/\x/lym`,
			wantErr: true,
		},
		{
			name:        "NativeWindows",
			desktop:     desktoplauncher.Desktop{Form: desktoplauncher.FormWindows},
			lymPath:     `C:\Program Files\lym\lym.exe`,
			file:        "lym-hub-loomyard.cmd",
			want:        "@echo off\r\nrem lym: loomyard\r\n\"C:\\Program Files\\lym\\lym.exe\" machine start ly\r\npause\r\n",
			accountFile: "lym-account-3.cmd",
			wantAccount: "@echo off\r\nrem lym: Claude account 3\r\n\"C:\\Program Files\\lym\\lym.exe\" claude login 3\r\npause\r\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			desktop := tt.desktop
			desktop.Dir = t.TempDir()

			err := desktop.Add(tt.lymPath, "ly", []desktoplauncher.Hub{{Shortname: "ly", FullName: "loomyard"}})
			accountErr := desktop.AddAccount(tt.lymPath, 3)

			if tt.wantErr {
				if err == nil || accountErr == nil {
					t.Errorf("Add(%q) = %v, AddAccount(%q) = %v; want both to refuse", tt.lymPath, err, tt.lymPath, accountErr)
				}
				if got := desktopFiles(t, desktop.Dir); len(got) > 0 {
					t.Errorf("desktop after a refused add = %v; want it empty", got)
				}
				return
			}
			if err != nil || accountErr != nil {
				t.Fatalf("Add(%q) = %v, AddAccount(%q) = %v", tt.lymPath, err, tt.lymPath, accountErr)
			}
			for file, want := range map[string]string{tt.file: tt.want, tt.allFile: tt.wantAll, tt.accountFile: tt.wantAccount} {
				if file == "" {
					continue
				}
				got, err := os.ReadFile(filepath.Join(desktop.Dir, file))
				if err != nil || string(got) != want {
					t.Errorf("launcher %s = %q, %v; want %q", file, got, err, want)
				}
			}
		})
	}
}
