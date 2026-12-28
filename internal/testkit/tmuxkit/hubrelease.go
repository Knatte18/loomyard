// hubrelease.go releases a fixture hub's directory from the processes a tmux server leaves in it,
// so the framework can remove the directory.

package tmuxkit

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/pollkit"
	"github.com/Knatte18/loomyard/internal/testkit/testmain"
)

const (
	// defaultPwsh is where PowerShell 7 is expected on a Windows machine.
	// It is an absolute path, never a bare "pwsh": the WindowsApps execution alias is a 0-byte ConPTY stub.
	defaultPwsh = `C:\Code\tools\powershell7\pwsh.exe`

	// selfReleaseLimit is how long a hub may stay held before its holders are looked up.
	selfReleaseLimit = 10 * time.Second
	// roundReleaseLimit is how long each round of killing waits for the hub to come free.
	roundReleaseLimit = 5 * time.Second
	// releaseLimit bounds the rounds of killing together.
	releaseLimit = 90 * time.Second
	// releaseInterval is how often a wait tries the hub again.
	releaseInterval = 200 * time.Millisecond
)

// PwshPath returns the path of the PowerShell 7 binary: the LYM_REED_PWSH override, or the default install path.
// The file may be missing, as it is on every machine but a Windows one.
func PwshPath() string {
	if override := os.Getenv("LYM_REED_PWSH"); override != "" {
		return override
	}
	return defaultPwsh
}

// ReleaseOnCleanup registers a cleanup that makes the fixture hub directory hub removable.
// Windows refuses to remove a directory a process has as its working directory.
// The conhost.exe that hosts a pane's pseudo-console can hold the hub so for good once its pane has died.
// The cleanup kills such a conhost, whose console program is already gone.
// Any other process still in the hub is a leak of the test, and the cleanup fails the test naming it.
// Register it before t.Chdir and before any later t.Cleanup, so that it runs after them and before the hub's removal.
func ReleaseOnCleanup(t *testing.T, hub string) {
	t.Helper()
	t.Cleanup(func() {
		// Windows cannot rename the working directory of a process, this one included.
		if cwd, err := lymcwd.Getwd(); err == nil && strings.HasPrefix(strings.ToLower(cwd), strings.ToLower(hub)) {
			_ = os.Chdir(os.TempDir())
		}

		released := func() bool {
			probe := hub + ".relprobe"
			if err := os.Rename(hub, probe); err != nil {
				return false
			}
			_ = os.Rename(probe, hub)
			return true
		}
		if pollkit.Until(selfReleaseLimit, releaseInterval, released) {
			return
		}
		// A conhost can appear late on a starved machine, so every round looks the holders up again.
		// A hub still held after the last round is left for the framework's removal to report.
		deadline := time.Now().Add(releaseLimit)
		for {
			for _, h := range hubHolders(hub) {
				if strings.EqualFold(h.name, "conhost") {
					if p, err := os.FindProcess(h.pid); err == nil {
						_ = p.Kill()
					}
					continue
				}
				t.Errorf("tmuxkit: process %d (%s) still holds fixture hub %s after teardown, and it is no leftover conhost", h.pid, h.name, hub)
			}
			if pollkit.Until(roundReleaseLimit, releaseInterval, released) || time.Now().After(deadline) {
				return
			}
		}
	})
}

// hubHolder is one process that has the fixture hub, or a directory in it, as its working directory.
type hubHolder struct {
	pid  int
	name string
}

// hubHolders returns every process whose working directory is inside dir, or none when they cannot be read.
func hubHolders(dir string) []hubHolder {
	if runtime.GOOS != "windows" {
		return linuxHubHolders(dir)
	}
	script := fmt.Sprintf(`
Add-Type -TypeDefinition @'
using System;
using System.Runtime.InteropServices;
public static class PebReader {
    [StructLayout(LayoutKind.Sequential)]
    public struct PBI { public IntPtr r1; public IntPtr Peb; public IntPtr r2; public IntPtr r3; public IntPtr Pid; public IntPtr r4; }
    [DllImport("ntdll.dll")] public static extern int NtQueryInformationProcess(IntPtr h, int c, ref PBI p, int l, out int r);
    [DllImport("kernel32.dll")] public static extern IntPtr OpenProcess(uint a, bool i, int pid);
    [DllImport("kernel32.dll")] public static extern bool ReadProcessMemory(IntPtr h, IntPtr a, byte[] b, int s, out IntPtr r);
    [DllImport("kernel32.dll")] public static extern bool CloseHandle(IntPtr h);
    public static string GetCwd(int pid) {
        IntPtr h = OpenProcess(0x0410, false, pid); // QUERY_INFORMATION | VM_READ
        if (h == IntPtr.Zero) return null;
        try {
            var pbi = new PBI(); int rl;
            if (NtQueryInformationProcess(h, 0, ref pbi, Marshal.SizeOf(pbi), out rl) != 0) return null;
            byte[] p = new byte[8]; IntPtr rd;
            if (!ReadProcessMemory(h, (IntPtr)((long)pbi.Peb + 0x20), p, 8, out rd)) return null; // PEB.ProcessParameters
            long pp = BitConverter.ToInt64(p, 0); if (pp == 0) return null;
            byte[] us = new byte[16];
            if (!ReadProcessMemory(h, (IntPtr)(pp + 0x38), us, 16, out rd)) return null; // CurrentDirectory.DosPath
            ushort len = BitConverter.ToUInt16(us, 0); long sp = BitConverter.ToInt64(us, 8);
            if (len == 0 || sp == 0) return null;
            byte[] ch = new byte[len];
            if (!ReadProcessMemory(h, (IntPtr)sp, ch, len, out rd)) return null;
            return System.Text.Encoding.Unicode.GetString(ch);
        } finally { CloseHandle(h); }
    }
}
'@
$needle = '%s'
Get-Process | ForEach-Object {
    $cwd = [PebReader]::GetCwd($_.Id)
    if ($cwd -and $cwd.StartsWith($needle, [System.StringComparison]::OrdinalIgnoreCase)) {
        "{0} {1}" -f $_.Id, $_.ProcessName
    }
}`, strings.ReplaceAll(dir, "'", "''"))
	out, err := execkit.Command(PwshPath(), "-NoProfile", "-NonInteractive", "-Command", script).Output()
	if err != nil {
		return nil
	}
	var holders []hubHolder
	for _, l := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		fields := strings.Fields(strings.TrimSpace(l))
		if len(fields) != 2 {
			continue
		}
		pid, perr := strconv.Atoi(fields[0])
		if perr != nil || pid <= 0 {
			continue
		}
		holders = append(holders, hubHolder{pid: pid, name: fields[1]})
	}
	return holders
}

// linuxHubHolders returns every process whose working directory is inside dir, as /proc names them.
func linuxHubHolders(dir string) []hubHolder {
	var holders []hubHolder
	for _, pid := range testmain.Pids() {
		cwd, ok := testmain.ProcCwd(pid)
		if !ok {
			continue
		}
		if cwd != dir && !strings.HasPrefix(cwd, dir+string(filepath.Separator)) {
			continue
		}
		name, _ := testmain.ProcComm(pid)
		holders = append(holders, hubHolder{pid: pid, name: name})
	}
	return holders
}
