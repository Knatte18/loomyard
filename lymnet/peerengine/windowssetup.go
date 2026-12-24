// windowssetup.go renders the Windows script of a WSL distribution.
// The script sets up the logon task and the tailnet status feed, and for a farm the farm user.

package peerengine

import (
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"path"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/Knatte18/lymnet/netdirs"
)

const (
	// windowsScriptMode lets the Windows host read the script, which holds no secret, through the distribution's file share.
	windowsScriptMode = 0o644
	// FarmLogonTask is the scheduled task the Windows script registers for the logon steps.
	// It runs them at the operator's logon: they point the ports at WSL and, on a farm, hold it up.
	FarmLogonTask = "lym farm logon"
	// TailnetFeedTask is the scheduled task the Windows script registers to hand the distribution the tailnet status.
	TailnetFeedTask = "lym tailnet feed"
	// farmLogonLog is the file the logon steps append their errors to, as a path under the Windows ProgramData directory.
	farmLogonLog = netdirs.FarmUserName + "\\logon.log"
	// earlierSetupScriptName is the file name of the setup script an earlier build wrote.
	// The Windows script removes the scheduled tasks that run it.
	earlierSetupScriptName = "lymfarm-setup.cmd"
	// earlierKeeperTask is the boot task an earlier build's script kept WSL up with.
	earlierKeeperTask = "lymfarm SSH"
	// earlierHoldCommand is the command by which an earlier build's keeper or window held WSL up.
	earlierHoldCommand = "sleep infinity"
	// earlierKeeperHoldArgs are the wsl.exe arguments by which an earlier keeper held WSL up as root.
	earlierKeeperHoldArgs = "-u root -e " + earlierHoldCommand
	// farmWindowTitle is the title of the window that holds WSL up and shows the farm's state.
	// It differs from the title of every window an earlier build opened, so none of those passes for it.
	farmWindowTitle = "lym farm - keep open"
	// tailnetWaitMinutes bounds how long the logon steps wait for the host's tailnet address.
	tailnetWaitMinutes = 10
)

// farmLogonCommand is the PowerShell command the logon task of a farm runs,
// and the Windows script runs once itself.
// Each step records its error in the log and leaves the later steps running, and the command exits 1 when a step failed.
// Every wsl.exe call names the operator's user, since a call without one runs as the distribution's default user.
// {distro}, {user}, {port}, {disc}, {task}, {log}, {window}, {windowscript} and {minutes} stand for the script's values.
const farmLogonCommand = logonOpening + openWindowStep + readAddressStep + pointSSHStep + pointDiscoveryStep + logonExit

// feedLogonCommand is the logon command of a distribution that is no farm: it points the discovery port alone.
const feedLogonCommand = logonOpening + readAddressStep + pointDiscoveryStep + logonExit

// logonOpening declares how a logon step runs and records its failure.
const logonOpening = `$ErrorActionPreference='Stop'
$global:failed=$false
function Invoke-Step($name,$body){try{& $body}catch{$global:failed=$true;$log=Join-Path $env:ProgramData '{log}';New-Item -ItemType Directory -Force -Path (Split-Path $log) -ea 0|Out-Null;Add-Content -Path $log -Value ((Get-Date -Format o)+' '+$name+': '+$_) -ea 0}}
`

// openWindowStep opens the farm window unless it is open.
const openWindowStep = `Invoke-Step 'open the farm window' {
$open=Get-CimInstance Win32_Process -Filter "Name='cmd.exe'"|?{$_.CommandLine -match '{window}'}
if(-not $open){Start-Process cmd.exe -ArgumentList '/c title {window} & wsl.exe -d {distro} -u {user} -e sh "{windowscript}"'}}
`

// readAddressStep reads WSL's address, which the steps that point a port use.
const readAddressStep = `Invoke-Step 'read the WSL address' {
$global:ip=([string](wsl.exe -d {distro} -u {user} -e hostname -I)).Trim().Split(' ')[0]
if(-not $global:ip){throw 'WSL has no address'}}
`

// pointSSHStep points the SSH port on every Windows address at WSL.
const pointSSHStep = `Invoke-Step 'point the SSH port at WSL' {
if(-not $global:ip){throw 'no WSL address to point at'}
Get-NetFirewallRule -DisplayName '{task} *' -ea 0|?{$_.DisplayName -ne '{task} {port}'}|%{$stale=$_.DisplayName.Substring('{task} '.Length);netsh interface portproxy delete v4tov4 listenport=$stale listenaddress=0.0.0.0|Out-Null;Remove-NetFirewallRule -Name $_.Name}
netsh interface portproxy delete v4tov4 listenport={port} listenaddress=0.0.0.0|Out-Null
netsh interface portproxy add v4tov4 listenport={port} listenaddress=0.0.0.0 connectport={port} connectaddress=$global:ip
if($LASTEXITCODE -ne 0){throw 'netsh did not point port {port} at WSL'}
if(-not (Get-NetFirewallRule -DisplayName '{task} {port}' -ea 0)){New-NetFirewallRule -DisplayName '{task} {port}' -Direction Inbound -Protocol TCP -LocalPort {port} -Action Allow|Out-Null}}
`

// pointDiscoveryStep points the discovery port on the host's tailnet address at WSL.
const pointDiscoveryStep = `Invoke-Step 'point the discovery port at WSL' {
if(-not (Get-Command tailscale -ea 0)){return}
if(-not $global:ip){throw 'no WSL address to point at'}
$deadline=(Get-Date).AddMinutes({minutes});$wait=5;$tail=''
while($true){
try{$tail=([string](&{$ErrorActionPreference='Continue';tailscale ip -4 2>$null})) -split '\s+'|?{$_}|select -First 1}catch{$tail=''}
if($tail -match '^\d{1,3}(\.\d{1,3}){3}$'){break}
if((Get-Date) -ge $deadline){throw 'tailscale gave no IPv4 address within {minutes} minutes'}
Start-Sleep $wait;$wait=[Math]::Min($wait*2,60)}
netsh interface portproxy delete v4tov4 listenport={disc} listenaddress=$tail|Out-Null
netsh interface portproxy add v4tov4 listenport={disc} listenaddress=$tail connectport={disc} connectaddress=$global:ip
if($LASTEXITCODE -ne 0){throw 'netsh did not point port {disc} at WSL'}
Get-NetFirewallRule -DisplayName 'lym farm discovery {disc}' -ea 0|Remove-NetFirewallRule
New-NetFirewallRule -DisplayName 'lym farm discovery {disc}' -Direction Inbound -Protocol TCP -LocalPort {disc} -LocalAddress $tail -Action Allow|Out-Null}
`

// logonExit ends a logon command, exiting 1 when a step failed.
const logonExit = `if($global:failed){exit 1}`

// feedRegisterCommand is the PowerShell command that registers the status feed task and starts it once.
// The task hands the distribution the host's status through cmd's own pipe, which leaves the bytes as they are.
// It runs in a console that shows no window.
// {distro}, {user}, {lym}, {mode} and {feedtask} stand for the script's values.
const feedRegisterCommand = `$ErrorActionPreference='Stop'
$user=[Security.Principal.WindowsIdentity]::GetCurrent().Name
$action=New-ScheduledTaskAction -Execute 'conhost.exe' -Argument '--headless cmd.exe /d /c "tailscale status --json | wsl.exe -d {distro} -u {user} --exec "{lym}" farm {mode}"'
$logon=New-ScheduledTaskTrigger -AtLogOn -User $user
$minutely=New-ScheduledTaskTrigger -Once -At (Get-Date) -RepetitionInterval (New-TimeSpan -Minutes 1)
$principal=New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive
$settings=New-ScheduledTaskSettingsSet -ExecutionTimeLimit (New-TimeSpan -Minutes 1) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries
Register-ScheduledTask -TaskName '{feedtask}' -Action $action -Trigger $logon,$minutely -Principal $principal -Settings $settings -Force|Out-Null
Start-ScheduledTask -TaskName '{feedtask}'
Write-Host 'Registered the task {feedtask}, which hands WSL the tailnet status each minute'`

// windowsSetupScript is the Windows batch script of a WSL farm machine.
// It readies the distribution for the farm's server, which runs as the unprivileged farm user.
// It asks for administrator rights, and it holds no hub, peer or package data.
// Run from a network path, such as the distribution's file share, it first copies itself to %TEMP% and runs the copy:
// it shuts WSL down while it runs, and cmd reads a batch file anew at each line.
// A step that fails leaves the later steps running, and the script then writes no setup record and says the setup failed.
// The words in braces stand for the values the script fills in.
const windowsSetupScript = farmScriptIntroduction + scriptElevation + farmPreparationSteps + logonTaskSteps + feedTaskStep +
	farmHostSteps + farmRecordStep + farmScriptEnding

// windowsFeedScript is the Windows batch script of a WSL distribution that is no farm.
// It hands the distribution the host's tailnet status, points the discovery port at it and runs the start step there.
const windowsFeedScript = feedScriptIntroduction + scriptElevation + logonTaskSteps + feedTaskStep +
	feedRecordStep + feedScriptEnding

// farmScriptIntroduction says what the farm's script does.
const farmScriptIntroduction = `@echo off
rem Readies this Windows machine as a gate farm in its WSL distribution {distro}: SSH on port {port}, the farm user {farmuser}.
rem lym peer start writes this script. It holds no hub or peer and installs no package: the peer setup script, run inside the distribution, does both.
rem Its scheduled task "{task}" runs at the operator's logon: it opens the window "{window}", which holds WSL up and shows
rem the farm's state, and it points the ports at WSL's address. Its task "{feedtask}" hands WSL the tailnet status.
`

// feedScriptIntroduction says what the script of a distribution that is no farm does.
const feedScriptIntroduction = `@echo off
rem Hands the WSL distribution {distro} this machine's tailnet status, so that it can link with other machines.
rem lym writes this script. It holds no hub or peer and installs no package.
rem Its task "{feedtask}" hands WSL the status each minute, and its task "{task}" points the discovery port at WSL's address.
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

// farmPreparationSteps sets up WSL and the farm user and removes what earlier setups left.
const farmPreparationSteps = `
rem Keep the WSL VM up when no console holds it, under NAT networking, with no swap and with memory for the farm.
rem    The farm would like the host's memory less {windowsreservemb} MB for Windows, and never under the {wslgb} GB it needs:
rem    a RAM root of {rootmb} MB or more beside the test processes of {slots} run slots.
rem    With no memory setting WSL has half the host's memory, and the script sets the target when that is less.
rem    A memory setting that is there stays, and the script names the target beside one that is less or cannot be read.
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $nl=[Environment]::NewLine; $f=Join-Path $env:USERPROFILE '.wslconfig'; $t=''; if (Test-Path $f) { $t=[string](Get-Content $f -Raw) }; $added=@(); $hostmb=[int64]((Get-CimInstance Win32_ComputerSystem).TotalPhysicalMemory/1MB); $gb=[Math]::Max([int64]{wslgb},[int64][Math]::Floor(($hostmb-{windowsreservemb})/1024)); $line=[regex]::Match($t,'(?mi)^[ \t]*memory[ \t]*=(.*?)\r?$'); $set=$line.Groups[1].Value.Trim(); $m=[regex]::Match($set,'(?i)^(\d+)[ \t]*(GB|MB)$'); $have=[int64]($hostmb/2); if ($m.Success) { $have=[int64]$m.Groups[1].Value; if ($m.Groups[2].Value -eq 'GB') { $have*=1024 } }; $keys=@('networkingMode=nat','vmIdleTimeout=-1','swap=0'); if ($line.Success) { if (-not $m.Success -or $have -lt $gb*1024) { Write-Host ('Kept memory=' + $set + ' of .wslconfig; the farm would like memory=' + $gb + 'GB') } } elseif ($have -lt $gb*1024) { $keys+=('memory='+$gb+'GB') }; foreach ($kv in $keys) { $k=$kv.Split('=')[0];if ($t -notmatch ('(?m)^\s*'+$k+'\s*=')) { if ($t -notmatch '\[wsl2\]') { $t=$t.TrimEnd()+$nl+'[wsl2]'+$nl }; $t=$t -replace '\[wsl2\]',('[wsl2]'+$nl+$kv); $added+=$kv } }; if ($added) { Set-Content -Path $f -Value $t; Write-Host ('Set '+($added -join ', ')+' in .wslconfig; restarting WSL'); wsl --shutdown }"
if %errorlevel% neq 0 set failed=1

rem Let systemd start sshd, and keep Windows drives and Windows programs out of the distribution.
wsl -d {distro} -u root -e sh -c "set -e; f=/etc/wsl.conf; touch $f; c=0; grep -q '^systemd=true' $f || { printf '\n[boot]\nsystemd=true\n' >>$f; c=1; }; grep -q '^\[automount\]' $f || { printf '\n[automount]\nenabled=false\n' >>$f; c=1; }; grep -q '^\[interop\]' $f || { printf '\n[interop]\nenabled=false\n' >>$f; c=1; }; [ $c = 0 ] || touch /run/lymfarm-restart"
if %errorlevel% neq 0 set failed=1
wsl -d {distro} -u root -e test -f /run/lymfarm-restart && (echo Wrote /etc/wsl.conf, restarting WSL& wsl --shutdown)

rem Create the farm user {farmuser}, its install directory {install}, its toolchain directory {toolchains} and its RAM root {ramroot}.
rem    The RAM root is a tmpfs of the farm user that /etc/fstab mounts at every start of the distribution.
rem    Its size is {override}, and never under {least} MB.
rem    A RAM root already mounted is mounted again at that size.
rem    A set size above {least} MB and above the memory WSL has fails this step, and the RAM root keeps its size.
rem    A farm server still running as root from an earlier setup is stopped, its RAM root mount is dropped,
rem    and its files are handed to {farmuser}.
wsl -d {distro} -u root -e sh -c "set -e; id -u {farmuser} >/dev/null 2>&1 || useradd --create-home --shell /bin/bash {farmuser}; pkill -u root -f '^{install}/' && sleep 2 || true; if mountpoint -q {ramroot} && ! findmnt -no OPTIONS {ramroot} | grep -qw uid=$(id -u {farmuser}); then umount -l {ramroot}; fi; mkdir -p {ramroot}; install -d -o {farmuser} -g {farmuser} -m 0700 {install}; chown -R {farmuser}:{farmuser} {install}; install -d -o {farmuser} -g {farmuser} -m 0755 {toolchains}; s={ramsize}; [ $s -gt 0 ] || s=$(( $(awk '/^MemTotal:/ {print $2}' {meminfo}) / 1024 - {runsmb} )); [ $s -ge {least} ] || s={least}; m=$(( $(awk '/^MemTotal:/ {print $2}' {meminfo}) / 1024 )); [ $s -le {least} ] || [ $s -le $m ] || { echo the set RAM root size of $s MB is more than the $m MB of memory WSL has, set a smaller one with lym peer ram-root >&2; exit 1; }; sed -i '\| {ramroot} |d' /etc/fstab; echo tmpfs {ramroot} tmpfs size=${s}m,mode=0700,uid=$(id -u {farmuser}),gid=$(id -g {farmuser}),nosuid,nodev 0 0 >>/etc/fstab; if mountpoint -q {ramroot}; then mount -o remount,size=${s}m {ramroot}; else mount {ramroot}; fi"
if %errorlevel% neq 0 set failed=1

rem Remove what earlier setups left: every scheduled task whose action runs a {earlier},
rem    the boot task "{keeper}" with the keeper it ran, and the firewall rules and port proxies of its ports.
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $name=[regex]::Escape('{earlier}'); $old=@(Get-ScheduledTask | Where-Object { @($_.Actions | Where-Object { ([string]$_.Execute + ' ' + [string]$_.Arguments) -match $name }).Count -gt 0 }); $boot=@(Get-ScheduledTask -TaskName '{keeper}' -ErrorAction SilentlyContinue); foreach ($task in ($old + $boot)) { Stop-ScheduledTask -TaskName $task.TaskName -TaskPath $task.TaskPath -ErrorAction SilentlyContinue; Unregister-ScheduledTask -TaskName $task.TaskName -TaskPath $task.TaskPath -Confirm:$false; Write-Host ('Removed the scheduled task ' + $task.TaskPath + $task.TaskName) }; Get-CimInstance Win32_Process | Where-Object { ($_.Name -eq 'cmd.exe' -or $_.Name -eq 'wsl.exe') -and $_.CommandLine -match '{keeperhold}' } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue; Write-Host ('Stopped the earlier keeper process ' + $_.ProcessId) }; Get-NetFirewallRule -DisplayName '{keeper} *' -ErrorAction SilentlyContinue | ForEach-Object { $stale=$_.DisplayName.Substring('{keeper} '.Length); netsh interface portproxy delete v4tov4 listenport=$stale listenaddress=0.0.0.0 | Out-Null; Remove-NetFirewallRule -Name $_.Name }"
if %errorlevel% neq 0 set failed=1
`

// logonTaskSteps registers the logon task and runs its steps once.
const logonTaskSteps = `
rem Register the task "{task}", which runs the logon steps at the operator's logon.
rem    The encoded steps pass through a variable: they and the registration together exceed the length cmd reads of a line.
set "lymlogon={logon}"
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $user=[Security.Principal.WindowsIdentity]::GetCurrent().Name; $action=New-ScheduledTaskAction -Execute 'powershell.exe' -Argument ('-NoProfile -NonInteractive -WindowStyle Hidden -ExecutionPolicy Bypass -EncodedCommand ' + $env:lymlogon); $trigger=New-ScheduledTaskTrigger -AtLogOn -User $user; $principal=New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Highest; $settings=New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries; Register-ScheduledTask -TaskName '{task}' -Action $action -Trigger $trigger -Principal $principal -Settings $settings -Force | Out-Null; Write-Host 'Registered the task {task}, which {logonpurpose} at every logon'"
if %errorlevel% neq 0 set failed=1

rem Run the task's steps once now.
powershell -NoProfile -ExecutionPolicy Bypass -EncodedCommand {logon}
if %errorlevel% neq 0 set failed=1
`

// feedTaskStep registers the status feed task, which starts it once.
const feedTaskStep = `
rem Register the task "{feedtask}" and start it once: it hands WSL this machine's tailnet status each minute.
powershell -NoProfile -ExecutionPolicy Bypass -EncodedCommand {feedregister}
if %errorlevel% neq 0 set failed=1
`

// farmHostSteps readies the Windows host of a farm itself.
const farmHostSteps = `
rem Keep Windows from writing the VM's memory to disk; turning hibernation off also turns fast startup off.
powercfg /hibernate off
if %errorlevel% neq 0 set failed=1

rem Close the windows an earlier setup opened, one that held WSL up and one that showed the farm's runs.
rem    The window "{window}" that the logon steps opened does both, and while it is not open the earlier ones stay.
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $all=@(Get-CimInstance Win32_Process); if (-not ($all | Where-Object { $_.Name -eq 'cmd.exe' -and $_.CommandLine -match '{window}' })) { throw 'The window {window} is not open, so the windows of an earlier setup stay open' }; $all | Where-Object { $_.ProcessId -ne $PID -and @('cmd.exe','powershell.exe','wsl.exe') -contains $_.Name -and $_.CommandLine -match '{earlierwindows}' } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue; Write-Host ('Closed the earlier window process ' + $_.ProcessId) }"
if %errorlevel% neq 0 set failed=1
`

// farmRecordStep records the run of the farm's script.
const farmRecordStep = `
rem Record this run, only when no step failed, so a failed run leaves this script named as lacking.
rem    The record's JSON is written with octal escapes, since a quote does not survive the batch line.
rem    It holds the size in MB of the RAM root as mounted.
if not defined failed wsl -d {distro} -u root -e sh -c "set -e; install -d -o root -g root -m 0755 {recorddir}; r=$(df -m --output=size {ramroot} | tail -n 1 | tr -d ' '); case $r in ''|*[!0-9]*) echo cannot read the size of {ramroot} >&2; exit 1;; esac; f=$(mktemp {recorddir}/.tmp-XXXXXX); printf '\173\042revision\042:{revision},\042port\042:\042{port}\042,\042farm\042:true,\042ram_root_mb\042:%%s\175\n' $r >$f; chown root:root $f; chmod 0644 $f; mv -f $f {recorddir}/{recordfile}"
if %errorlevel% neq 0 set failed=1
`

// feedRecordStep records the run of the script of a distribution that is no farm.
const feedRecordStep = `
rem Record this run, only when no step failed, so a failed run leaves this script named as lacking.
rem    The record's JSON is written with octal escapes, since a quote does not survive the batch line.
if not defined failed wsl -d {distro} -u root -e sh -c "set -e; install -d -o root -g root -m 0755 {recorddir}; f=$(mktemp {recorddir}/.tmp-XXXXXX); printf '\173\042revision\042:{revision},\042port\042:\042{port}\042\175\n' >$f; chown root:root $f; chmod 0644 $f; mv -f $f {recorddir}/{recordfile}"
if %errorlevel% neq 0 set failed=1
`

// farmScriptEnding says how the farm's script went and takes up the farm user.
const farmScriptEnding = `
if defined failed (echo Setup failed; see the messages above.) else (echo Ready: at every logon the task {task} points port {port} at WSL and opens the window {window}, which must stay open.)

rem Take up the farm user this script made, as the operator's user, and print the peer setup script to run.
wsl.exe -d {distro} -u {user} -e "{lym}" peer start & pause
`

// feedScriptEnding says how the script of a distribution that is no farm went and starts the peer service.
const feedScriptEnding = `
if defined failed (echo Setup failed; see the messages above.) else (echo Ready: WSL gets the tailnet status each minute.)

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
	// The feed task hands lym's path to cmd, which reads '%' as a variable even between quotes.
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
// that of a farm when steps.Farm says so, else the one that only feeds the tailnet status.
// The caller has checked the fields checkWindowsSteps names.
func renderWindowsSetupScript(dirs Dirs, steps RootSteps) string {
	template, logonTemplate, logonPurpose := windowsFeedScript, feedLogonCommand, "points the discovery port at WSL"
	if steps.Farm {
		template, logonTemplate, logonPurpose = windowsSetupScript, farmLogonCommand, "holds WSL up and points the ports at it"
	}
	feedRegister := strings.NewReplacer(
		"{distro}", steps.Distro, "{user}", steps.User, "{mode}", TailnetFeedMode, "{feedtask}", TailnetFeedTask,
		// The path stands in a single-quoted PowerShell string, where a quote is written twice.
		"{lym}", strings.ReplaceAll(dirs.Lym, "'", "''"),
	).Replace(feedRegisterCommand)
	logon := strings.NewReplacer(
		"{distro}", steps.Distro, "{user}", steps.User, "{port}", steps.Port, "{disc}", strconv.Itoa(netdirs.PeerDiscoveryPort),
		"{task}", FarmLogonTask, "{log}", farmLogonLog, "{minutes}", strconv.Itoa(tailnetWaitMinutes),
		// The path stands in a single-quoted PowerShell string, where a quote is written twice.
		"{window}", farmWindowTitle, "{windowscript}", strings.ReplaceAll(dirs.FarmWindowScriptPath(), "'", "''"),
	).Replace(logonTemplate)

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
		"{task}", FarmLogonTask, "{earlier}", earlierSetupScriptName, "{keeper}", earlierKeeperTask,
		"{keeperhold}", earlierKeeperHoldArgs, "{logon}", encodePowerShellCommand(logon),
		"{window}", farmWindowTitle, "{earlierwindows}", earlierWindows,
		"{install}", netdirs.FarmInstallDir, "{toolchains}", netdirs.FarmToolchainParent,
		"{ramroot}", netdirs.FarmRAMRootDir, "{ramsize}", strconv.FormatInt(steps.RAMRootMB, 10),
		"{override}", override, "{least}", strconv.Itoa(FarmRAMRootLeastMB), "{runsmb}", strconv.FormatInt(runsMemoryMB(steps.Slots), 10),
		"{rootmb}", strconv.FormatInt(rootMB, 10), "{slots}", strconv.Itoa(steps.Slots),
		"{wslgb}", strconv.FormatInt((needMB+1023)/1024, 10), "{windowsreservemb}", strconv.Itoa(windowsReserveMB),
		"{meminfo}", netdirs.MemInfoFile,
		"{recorddir}", netdirs.FarmSetupRecordDir, "{recordfile}", netdirs.WindowsSetupRecordName,
		"{revision}", strconv.Itoa(WindowsSetupRevision),
		"{feedtask}", TailnetFeedTask, "{feedregister}", encodePowerShellCommand(feedRegister),
		"{logonpurpose}", logonPurpose, "{lym}", dirs.Lym,
	).Replace(template)
	return strings.ReplaceAll(script, "\n", "\r\n")
}

// encodePowerShellCommand returns command as PowerShell's -EncodedCommand takes it: the base64 of its UTF-16LE bytes.
// The encoding carries the command through the quoting of a batch line and a scheduled task's arguments unchanged.
func encodePowerShellCommand(command string) string {
	units := utf16.Encode([]rune(command))
	encoded := make([]byte, 0, 2*len(units))
	for _, unit := range units {
		encoded = binary.LittleEndian.AppendUint16(encoded, unit)
	}
	return base64.StdEncoding.EncodeToString(encoded)
}
