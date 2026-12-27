// windowssetup.go renders the Windows script of a WSL distribution.
// The script sets up what the host hands WSL each minute.
// For a farm it also sets up the farm user and the way to turn the farm on and off.

package peerengine

import (
	"fmt"
	"path"
	"strconv"
	"strings"

	"github.com/Knatte18/lymnet/netdirs"
)

const (
	// windowsScriptMode lets the Windows host read the script, which holds no secret, through the distribution's file share.
	windowsScriptMode = 0o644
	// earlierLogonTask is the task by which an earlier build's script started WSL at the operator's logon.
	earlierLogonTask = "lym farm logon"
	// earlierSetupScriptName is the file name of the setup script an earlier build wrote.
	// The Windows script removes the scheduled tasks that run it.
	earlierSetupScriptName = "lymfarm-setup.cmd"
	// earlierKeeperTask is the boot task an earlier build's script kept WSL up with.
	earlierKeeperTask = "lymfarm SSH"
	// earlierHoldCommand is the command by which an earlier build's keeper or window held WSL up.
	earlierHoldCommand = "sleep infinity"
	// earlierKeeperHoldArgs are the wsl.exe arguments by which an earlier keeper held WSL up as root.
	earlierKeeperHoldArgs = "-u root -e " + earlierHoldCommand
)

// windowsSetupScript is the Windows batch script of a WSL farm machine.
// It readies the distribution for the farm's server, which runs as the unprivileged farm user.
// It asks for administrator rights, and it holds no hub, peer or package data.
// Run from a network path, such as the distribution's file share, it first copies itself to %TEMP% and runs the copy:
// it shuts WSL down while it runs, and cmd reads a batch file anew at each line.
// It registers no scheduled task, so WSL and the farm start only when the operator starts them.
// It goes on after a step that failed, and names every such step at its end.
// The words in braces stand for the values the script fills in.
const windowsSetupScript = farmScriptIntroduction + scriptElevation + taskRemovalStep + farmPreparationSteps + hostScriptStep +
	farmStartStep + farmHostSteps + farmRecordStep + farmScriptEnding

// windowsFeedScript is the Windows batch script of a WSL distribution that is no farm.
// It has the host hand a running distribution the tailnet status and point the discovery port at it.
// It also has the host hand over what it hears on the local network.
// It runs the start step there.
const windowsFeedScript = feedScriptIntroduction + scriptElevation + taskRemovalStep + hostScriptStep +
	feedRecordStep + feedScriptEnding

// farmScriptIntroduction says what the farm's script does.
const farmScriptIntroduction = `@echo off
rem Readies this Windows machine as a gate farm in its WSL distribution {distro}: SSH on port {port}, the farm user {farmuser}.
rem lym peer start writes this script. It holds no hub or peer and installs no package: the peer setup script, run inside the distribution, does both.
rem It makes the desktop shortcut "{shortcut}", which turns the farm on and off. Turning it on opens the window "{window}",
rem which holds WSL up and shows the farm's state, points the ports at WSL's address and hands WSL the tailnet status.
rem While it is open this machine also announces the farm's SSH port on the local network and listens there for WSL.
rem It registers no scheduled task: nothing starts WSL or the farm at a logon, at a start of Windows or on a timer.
`

// feedScriptIntroduction says what the script of a distribution that is no farm does.
const feedScriptIntroduction = `@echo off
rem Hands the WSL distribution {distro} this machine's tailnet status, so that it can link with other machines.
rem lym writes this script. It holds no hub or peer and installs no package.
rem Its task "{feedtask}" does so each minute while the distribution runs, and points the discovery port at WSL's address.
rem It also listens on the local network for WSL, so that WSL can link with a machine there by name.
rem The task never starts a stopped distribution.
`

// scriptElevation copies a script run from a network path and asks for administrator rights.
const scriptElevation = `set "self=%~f0"
if "%self:~0,2%" neq "\\" goto run
copy /y "%~f0" "%TEMP%\%~nx0" >nul && "%TEMP%\%~nx0"
echo Setup failed: the script could not be copied to %TEMP%. & pause & exit /b 1
:run
net session >nul 2>&1 || (powershell -NoProfile -Command "Start-Process -Verb RunAs -FilePath '%~f0'" & exit /b)
set failed=
`

// taskRemovalStep removes the scheduled tasks by which an earlier build's script started WSL.
// It succeeds when there is none.
// powershell -Command exits 1 when the last command it ran had an error, also one -ErrorAction SilentlyContinue hid,
// so a command that hides errors ends on exit 0, which an error that stops it never reaches.
const taskRemovalStep = `
rem Remove the scheduled tasks "{logontask}" and "{feedtask}" of an earlier setup, which started WSL unasked.
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; foreach ($task in @(Get-ScheduledTask -TaskName '{logontask}','{feedtask}' -ErrorAction SilentlyContinue)) { Stop-ScheduledTask -TaskName $task.TaskName -TaskPath $task.TaskPath -ErrorAction SilentlyContinue; Unregister-ScheduledTask -TaskName $task.TaskName -TaskPath $task.TaskPath -Confirm:$false; Write-Host ('Removed the scheduled task ' + $task.TaskPath + $task.TaskName) }; exit 0"
if %errorlevel% neq 0 set "failed=%failed% [remove the scheduled tasks that started WSL]"
`

// hostScriptStep puts the machine's host script in place, with the shortcut or the task that runs it.
const hostScriptStep = `
rem Write {scriptfile} under Program Files, and {hostscriptpurpose}.
rem    The script passes through four variables, since it may exceed the length cmd reads of a line.
set "lymscript1={hostscript1}"
set "lymscript2={hostscript2}"
set "lymscript3={hostscript3}"
set "lymscript4={hostscript4}"
powershell -NoProfile -ExecutionPolicy Bypass -EncodedCommand {hostinstall}
if %errorlevel% neq 0 set "failed=%failed% [put {scriptfile} in place]"
`

// farmStartStep turns the farm on, or points the ports of a running one anew.
const farmStartStep = `
rem Turn the farm on now.
powershell -NoProfile -ExecutionPolicy Bypass -File "%ProgramFiles%\{hostdir}\{scriptfile}" on
if %errorlevel% neq 0 set "failed=%failed% [turn the farm on]"
`

// farmPreparationSteps sets up WSL and the farm user and removes what earlier setups left.
const farmPreparationSteps = `
rem Keep the WSL VM up when no console holds it, under NAT networking, with no swap and with memory for the farm.
rem    The farm would like the host's memory less {windowsreservemb} MB for Windows, and never under the {wslgb} GB it needs:
rem    a RAM root of {rootmb} MB or more beside the test processes of {slots} run slots.
rem    With no memory setting WSL has half the host's memory, and the script sets the target when that is less.
rem    A memory setting that is there stays, and the script names the target beside one that is less or cannot be read.
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $nl=[Environment]::NewLine; $f=Join-Path $env:USERPROFILE '.wslconfig'; $t=''; if (Test-Path $f) { $t=[string](Get-Content $f -Raw) }; $added=@(); $hostmb=[int64]((Get-CimInstance Win32_ComputerSystem).TotalPhysicalMemory/1MB); $gb=[Math]::Max([int64]{wslgb},[int64][Math]::Floor(($hostmb-{windowsreservemb})/1024)); $line=[regex]::Match($t,'(?mi)^[ \t]*memory[ \t]*=(.*?)\r?$'); $set=$line.Groups[1].Value.Trim(); $m=[regex]::Match($set,'(?i)^(\d+)[ \t]*(GB|MB)$'); $have=[int64]($hostmb/2); if ($m.Success) { $have=[int64]$m.Groups[1].Value; if ($m.Groups[2].Value -eq 'GB') { $have*=1024 } }; $keys=@('networkingMode=nat','vmIdleTimeout=-1','swap=0'); if ($line.Success) { if (-not $m.Success -or $have -lt $gb*1024) { Write-Host ('Kept memory=' + $set + ' of .wslconfig; the farm would like memory=' + $gb + 'GB') } } elseif ($have -lt $gb*1024) { $keys+=('memory='+$gb+'GB') }; foreach ($kv in $keys) { $k=$kv.Split('=')[0];if ($t -notmatch ('(?m)^\s*'+$k+'\s*=')) { if ($t -notmatch '\[wsl2\]') { $t=$t.TrimEnd()+$nl+'[wsl2]'+$nl }; $t=$t -replace '\[wsl2\]',('[wsl2]'+$nl+$kv); $added+=$kv } }; if ($added) { Set-Content -Path $f -Value $t; Write-Host ('Set '+($added -join ', ')+' in .wslconfig; restarting WSL'); wsl --shutdown }"
if %errorlevel% neq 0 set "failed=%failed% [set up .wslconfig]"

rem Let systemd start sshd, and keep Windows drives and Windows programs out of the distribution.
wsl -d {distro} -u root -e sh -c "set -e; f=/etc/wsl.conf; touch $f; c=0; grep -q '^systemd=true' $f || { printf '\n[boot]\nsystemd=true\n' >>$f; c=1; }; grep -q '^\[automount\]' $f || { printf '\n[automount]\nenabled=false\n' >>$f; c=1; }; grep -q '^\[interop\]' $f || { printf '\n[interop]\nenabled=false\n' >>$f; c=1; }; [ $c = 0 ] || touch /run/lymfarm-restart"
if %errorlevel% neq 0 set "failed=%failed% [set up /etc/wsl.conf]"
wsl -d {distro} -u root -e test -f /run/lymfarm-restart && (echo Wrote /etc/wsl.conf, restarting WSL& wsl --shutdown || set "failed=%failed% [restart WSL]")

rem Create the farm user {farmuser}, its install directory {install}, its toolchain directory {toolchains} and its RAM root {ramroot}.
rem    The RAM root is a tmpfs of the farm user that /etc/fstab mounts at every start of the distribution.
rem    Its size is {override}, and never under {least} MB.
rem    A RAM root already mounted is mounted again at that size.
rem    A set size above {least} MB and above the memory WSL has fails this step, and the RAM root keeps its size.
rem    A farm server still running as root from an earlier setup is stopped, its RAM root mount is dropped,
rem    and its files are handed to {farmuser}.
wsl -d {distro} -u root -e sh -c "set -e; id -u {farmuser} >/dev/null 2>&1 || useradd --create-home --shell /bin/bash {farmuser}; pkill -u root -f '^{install}/' && sleep 2 || true; if mountpoint -q {ramroot} && ! findmnt -no OPTIONS {ramroot} | grep -qw uid=$(id -u {farmuser}); then umount -l {ramroot}; fi; mkdir -p {ramroot}; install -d -o {farmuser} -g {farmuser} -m 0700 {install}; chown -R {farmuser}:{farmuser} {install}; install -d -o {farmuser} -g {farmuser} -m 0755 {toolchains}; s={ramsize}; [ $s -gt 0 ] || s=$(( $(awk '/^MemTotal:/ {print $2}' {meminfo}) / 1024 - {runsmb} )); [ $s -ge {least} ] || s={least}; m=$(( $(awk '/^MemTotal:/ {print $2}' {meminfo}) / 1024 )); [ $s -le {least} ] || [ $s -le $m ] || { echo the set RAM root size of $s MB is more than the $m MB of memory WSL has, set a smaller one with lym peer ram-root >&2; exit 1; }; sed -i '\| {ramroot} |d' /etc/fstab; echo tmpfs {ramroot} tmpfs size=${s}m,mode=0700,uid=$(id -u {farmuser}),gid=$(id -g {farmuser}),nosuid,nodev 0 0 >>/etc/fstab; if mountpoint -q {ramroot}; then mount -o remount,size=${s}m {ramroot}; else mount {ramroot}; fi"
if %errorlevel% neq 0 set "failed=%failed% [create the farm user {farmuser} and its RAM root]"

rem Remove what earlier setups left: every scheduled task whose action runs a {earlier},
rem    the boot task "{keeper}" with the keeper it ran, and the firewall rules and port proxies of its ports.
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $name=[regex]::Escape('{earlier}'); $old=@(Get-ScheduledTask | Where-Object { @($_.Actions | Where-Object { ([string]$_.Execute + ' ' + [string]$_.Arguments) -match $name }).Count -gt 0 }); $boot=@(Get-ScheduledTask -TaskName '{keeper}' -ErrorAction SilentlyContinue); foreach ($task in ($old + $boot)) { Stop-ScheduledTask -TaskName $task.TaskName -TaskPath $task.TaskPath -ErrorAction SilentlyContinue; Unregister-ScheduledTask -TaskName $task.TaskName -TaskPath $task.TaskPath -Confirm:$false; Write-Host ('Removed the scheduled task ' + $task.TaskPath + $task.TaskName) }; Get-CimInstance Win32_Process | Where-Object { ($_.Name -eq 'cmd.exe' -or $_.Name -eq 'wsl.exe') -and $_.CommandLine -match '{keeperhold}' } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue; Write-Host ('Stopped the earlier keeper process ' + $_.ProcessId) }; Get-NetFirewallRule -DisplayName '{keeper} *' -ErrorAction SilentlyContinue | ForEach-Object { $stale=$_.DisplayName.Substring('{keeper} '.Length); netsh interface portproxy delete v4tov4 listenport=$stale listenaddress=0.0.0.0 | Out-Null; Remove-NetFirewallRule -Name $_.Name }; exit 0"
if %errorlevel% neq 0 set "failed=%failed% [remove what earlier setups left]"
`

// farmHostSteps readies the Windows host of a farm itself.
const farmHostSteps = `
rem Keep Windows from writing the VM's memory to disk; turning hibernation off also turns fast startup off.
powercfg /hibernate off
if %errorlevel% neq 0 set "failed=%failed% [turn hibernation off]"

rem Close the windows an earlier setup opened, one that held WSL up and one that showed the farm's runs.
rem    The window "{window}" of the farm turned on above does both, and while it is not open the earlier ones stay.
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $all=@(Get-CimInstance Win32_Process); if (-not ($all | Where-Object { $_.Name -eq 'cmd.exe' -and $_.CommandLine -match '{window}' })) { throw 'The window {window} is not open, so the windows of an earlier setup stay open' }; $all | Where-Object { $_.ProcessId -ne $PID -and @('cmd.exe','powershell.exe','wsl.exe') -contains $_.Name -and $_.CommandLine -match '{earlierwindows}' } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue; Write-Host ('Closed the earlier window process ' + $_.ProcessId) }; exit 0"
if %errorlevel% neq 0 set "failed=%failed% [close the windows of an earlier setup]"
`

// farmRecordStep records the run of the farm's script.
const farmRecordStep = `
rem Record this run, only when no step failed, so a failed run leaves this script named as lacking.
rem    The record's JSON is written with octal escapes, since a quote does not survive the batch line.
rem    It holds the size in MB of the RAM root as mounted.
if not defined failed wsl -d {distro} -u root -e sh -c "set -e; install -d -o root -g root -m 0755 {recorddir}; r=$(df -m --output=size {ramroot} | tail -n 1 | tr -d ' '); case $r in ''|*[!0-9]*) echo cannot read the size of {ramroot} >&2; exit 1;; esac; f=$(mktemp {recorddir}/.tmp-XXXXXX); printf '\173\042revision\042:{revision},\042port\042:\042{port}\042,\042farm\042:true,\042ram_root_mb\042:%%s\175\n' $r >$f; chown root:root $f; chmod 0644 $f; mv -f $f {recorddir}/{recordfile}" || set "failed= [record this run]"
`

// feedRecordStep records the run of the script of a distribution that is no farm.
const feedRecordStep = `
rem Record this run, only when no step failed, so a failed run leaves this script named as lacking.
rem    The record's JSON is written with octal escapes, since a quote does not survive the batch line.
if not defined failed wsl -d {distro} -u root -e sh -c "set -e; install -d -o root -g root -m 0755 {recorddir}; f=$(mktemp {recorddir}/.tmp-XXXXXX); printf '\173\042revision\042:{revision},\042port\042:\042{port}\042\175\n' >$f; chown root:root $f; chmod 0644 $f; mv -f $f {recorddir}/{recordfile}" || set "failed= [record this run]"
`

// farmScriptEnding says how the farm's script went and takes up the farm user.
const farmScriptEnding = `
if defined failed (echo Setup failed at%failed%; see the messages above.) else (echo Ready: the farm is on while the window {window} is open. The desktop shortcut {shortcut} turns it off and on.)

rem Take up the farm user this script made, as the operator's user, and print the peer setup script to run.
wsl.exe -d {distro} -u {user} -e "{lym}" peer start & pause
`

// feedScriptEnding says how the script of a distribution that is no farm went and starts the peer service.
const feedScriptEnding = `
if defined failed (echo Setup failed at%failed%; see the messages above.) else (echo Ready: WSL gets the tailnet status and the machines of the local network each minute while it runs.)

rem Start the peer service of a distribution that has joined, as the operator's user.
wsl.exe -d {distro} -u {user} -e "{lym}" peer start & pause
`

// checkWindowsSteps refuses a call whose WSL fields no Windows script line can carry.
// A distribution name and a login name may hold letters, digits, '.', '_' and '-'.
// A batch line reads none of these as syntax.
func checkWindowsSteps(dirs Dirs, steps RootSteps) error {
	for _, field := range []struct{ name, value string }{{"Distro", steps.Distro}, {"User", steps.User}} {
		if !machineNamePattern.MatchString(field.value) {
			return fmt.Errorf("write the root steps: RootSteps.%s %q is no distribution or user name the Windows script can carry, a wiring fault", field.name, field.value)
		}
	}
	for _, path := range []struct{ name, value string }{{"Lym", dirs.Lym}, {"State", dirs.State}} {
		if strings.ContainsAny(path.value, "\"\r\n") {
			return fmt.Errorf("write the root steps: Dirs.%s %q holds a quote or a line break the Windows script cannot carry, a wiring fault", path.name, path.value)
		}
	}
	// The feed hands lym's path to cmd, which reads '%' as a variable even between quotes.
	if strings.Contains(dirs.Lym, "%") {
		return fmt.Errorf("write the root steps: Dirs.Lym %q holds a '%%' the Windows script cannot carry, a wiring fault", dirs.Lym)
	}
	return nil
}

// windowsHostPath returns the path at which Windows reaches the file at linuxPath in the WSL distribution distro.
func windowsHostPath(distro, linuxPath string) string {
	return `\\wsl.localhost\` + distro + strings.ReplaceAll(linuxPath, "/", `\`)
}

// renderWindowsSetupScript returns the Windows script of a WSL distribution, with Windows line endings:
// that of a farm when steps.Farm says so, else the one that sets up the feed task alone.
// The caller has checked the fields checkWindowsSteps names.
func renderWindowsSetupScript(dirs Dirs, steps RootSteps) string {
	template, hostScriptPurpose := windowsFeedScript, `register the task "`+TailnetFeedTask+`" that runs it`
	if steps.Farm {
		template, hostScriptPurpose = windowsSetupScript, `make the desktop shortcut "`+FarmShortcutName+`" that runs it`
	}
	host := renderHostScript(dirs, steps)
	quarter := len(host.content) / 4

	earlierWatch := strings.Join([]string{path.Join(netdirs.FarmInstallDir, netdirs.FarmServerName), farmVerb, FarmWatchMode}, " ")
	earlierWindows := "-d " + steps.Distro + " -u " + steps.User + " -e " + earlierHoldCommand +
		"|-d " + steps.Distro + " -u " + netdirs.FarmUserName + " -e " + earlierWatch
	// The script sizes a RAM root that follows WSL's memory itself, after step 1 may have changed that memory.
	// Where no memory is set, step 1 gives WSL the host's less Windows' reserve, never under what the least such root needs.
	override := "the memory WSL has, less what the test processes and the distribution's own processes take"
	if steps.RAMRootMB > 0 {
		override = strconv.FormatInt(steps.RAMRootMB, 10) + " MB, as the operator set it"
	}
	rootMB := RAMRootMB(0, steps.Slots, steps.RAMRootMB)
	needMB := MemoryNeedMB(rootMB, steps.Slots)
	script := strings.NewReplacer(
		"{distro}", steps.Distro, "{user}", steps.User, "{farmuser}", netdirs.FarmUserName, "{port}", steps.Port,
		"{logontask}", earlierLogonTask, "{feedtask}", TailnetFeedTask,
		"{earlier}", earlierSetupScriptName, "{keeper}", earlierKeeperTask, "{keeperhold}", earlierKeeperHoldArgs,
		"{hostdir}", hostScriptDir, "{scriptfile}", host.file, "{hostinstall}", host.install,
		"{hostscript1}", host.content[:quarter], "{hostscript2}", host.content[quarter:2*quarter],
		"{hostscript3}", host.content[2*quarter:3*quarter], "{hostscript4}", host.content[3*quarter:],
		"{hostscriptpurpose}", hostScriptPurpose, "{shortcut}", FarmShortcutName,
		"{window}", farmWindowTitle, "{earlierwindows}", earlierWindows,
		"{install}", netdirs.FarmInstallDir, "{toolchains}", netdirs.FarmToolchainParent,
		"{ramroot}", netdirs.FarmRAMRootDir, "{ramsize}", strconv.FormatInt(steps.RAMRootMB, 10),
		"{override}", override, "{least}", strconv.Itoa(FarmRAMRootLeastMB), "{runsmb}", strconv.FormatInt(runsMemoryMB(steps.Slots), 10),
		"{rootmb}", strconv.FormatInt(rootMB, 10), "{slots}", strconv.Itoa(steps.Slots),
		"{wslgb}", strconv.FormatInt((needMB+1023)/1024, 10), "{windowsreservemb}", strconv.Itoa(windowsReserveMB),
		"{meminfo}", netdirs.MemInfoFile,
		"{recorddir}", netdirs.FarmSetupRecordDir, "{recordfile}", netdirs.WindowsSetupRecordName,
		"{revision}", strconv.Itoa(WindowsSetupRevision), "{lym}", dirs.Lym,
	).Replace(template)
	return strings.ReplaceAll(script, "\n", "\r\n")
}
