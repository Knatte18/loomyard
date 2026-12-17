// farmssh.go starts the farm's server over SSH: `lym gate farm start` and the start a gate call runs in the background.
// It also starts the pairing a gate call runs in the background for a hub not yet paired with this machine's farm.
// It also renders the setup script the farm machine runs once, which gives this machine that SSH access.

package gatecli

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/peerengine"
)

// sshProgram is the client that reaches the farm machine.
const sshProgram = peerengine.SSHProgram

// sshConnectSeconds bounds the connect of an SSH start, so a farm machine that is off costs a start no longer.
const sshConnectSeconds = peerengine.SSHConnectSeconds

// farmUsageExit is the exit code of the farm modes on a command line they do not know.
const farmUsageExit = 2

// farmLinePrefix opens the line the farm modes print on stderr when they refuse.
const farmLinePrefix = "lym farm:"

// sshStartBound bounds a whole SSH login to a farm machine: the connect and the command word's answer.
const sshStartBound = 2 * time.Minute

// sshUnreachableExit is ssh's exit code when it reaches no shell on the destination.
const sshUnreachableExit = 255

// The keepalive of the SSH session that carries a farm's connection: a probe every sshAliveSeconds,
// and the session ends once sshAliveCount probes in a row go unanswered.
// The farm machine's sshd probes its clients alike, so a dropped session frees the forward's port there within a minute.
const (
	sshAliveSeconds = peerengine.SSHAliveSeconds
	sshAliveCount   = peerengine.SSHAliveCount
)

// loopbackHost is the IPv4 loopback address.
// Under the SSH transport the farm dials the forward's port at it on the farm machine,
// and a first pairing's listener serves it on this machine.
const loopbackHost = "127.0.0.1"

// forwardUpBound bounds a start's wait for the listener's SSH forward to hold.
const forwardUpBound = 2 * sshConnectSeconds * time.Second

// farmPortAskBound bounds one ask of the farm machine for the port it pins for a hub: the connect and the answer.
const farmPortAskBound = 30 * time.Second

// farmStartLogCap is the size in bytes past which a background start or pairing empties its log before it writes to it.
const farmStartLogCap int64 = 1 << 20

// errFarmUnreachable says the farm machine did not answer over SSH.
var errFarmUnreachable = errors.New("the farm machine does not answer over SSH")

// errFarmKeyRefused says the farm machine answered over SSH and refused this machine's key.
// A farm machine does so until its peer setup script has authorized the key.
var errFarmKeyRefused = errors.New("refuses this machine's key")

// errFarmUnasked says no login was made, since this machine holds no key for the farm machine's destination.
var errFarmUnasked = errors.New("this machine has no approved peer at that destination, so it holds no key the farm machine takes")

// peerKeyPath returns the path of this machine's private key file for peer.
func peerKeyPath(peer string) (string, error) {
	dirs, err := netstate.PeerDirs()
	if err != nil {
		return "", err
	}
	return dirs.KeyPath(peer), nil
}

// sshTarget is an SSH destination as this machine's ssh resolves it.
type sshTarget struct {
	user string
	host string
	port string
}

// parseSSHConfig reads the user, host name and port from the output of `ssh -G`.
func parseSSHConfig(output string) sshTarget {
	var target sshTarget
	for line := range strings.Lines(output) {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		switch key {
		case "user":
			target.user = value
		case "hostname":
			target.host = value
		case "port":
			target.port = value
		}
	}
	return target
}

// resolveSSHTarget returns destination as this machine's ssh resolves it, with its config files applied.
// It refuses a destination that logs in as another user than the farm user, root above all:
// the farm's server runs as the farm user, and this machine's key is never authorized for root.
func resolveSSHTarget(ctx context.Context, destination string) (sshTarget, error) {
	cmd := exec.CommandContext(ctx, sshProgram, "-G", "--", destination)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	logger.Debug("gate farm: resolving the farm's SSH destination", "destination", destination)
	printed, err := cmd.Output()
	logger.Debug("gate farm: ssh -G ended", "destination", destination, "err", err)
	if err != nil {
		return sshTarget{}, fmt.Errorf("resolve the SSH destination %s with `ssh -G`: %v: %s; way forward: fix the destination with `lym gate farm pair --ssh <destination>` from the prime",
			destination, err, strings.TrimSpace(stderr.String()))
	}
	target := parseSSHConfig(string(printed))
	if target.user != lymdirs.FarmUserName {
		return sshTarget{}, fmt.Errorf("the SSH destination %s logs in as %q, and the farm's server runs as the farm user %s, never as root; "+
			"way forward: run `lym gate farm pair --ssh ssh://%s@%s` from the prime, then run the setup script it writes on the farm machine",
			destination, target.user, lymdirs.FarmUserName, lymdirs.FarmUserName, net.JoinHostPort(target.host, target.port))
	}
	return target, nil
}

// farmToolPackages are the packages of the tools every farm run needs, whose versions lym checks against a floor.
var farmToolPackages = []string{"git", "tmux"}

// farmSetupPackages returns the OS packages the farm machine's setup script installs for the hub of cfg, each once:
// the tools every farm run needs, the packages gate.farm.packages names,
// and those of the libraries that the toolchains of the hub's farm language and of gate.farm.toolchains' languages load.
// It refuses a name that is no Debian package name, since the name is written into the script.
func farmSetupPackages(cfg gateslot.Config) ([]string, error) {
	packages := slices.Clone(farmToolPackages)
	add := func(names []string) {
		for _, name := range names {
			if !slices.Contains(packages, name) {
				packages = append(packages, name)
			}
		}
	}
	add(cfg.Farm.Packages)
	for _, language := range append([]string{string(farmLanguage(cfg))}, cfg.Farm.Toolchains...) {
		if farm, ok := cfg.Languages.FarmOf(language); ok {
			add(farm.SystemPackages)
		}
	}
	for _, name := range packages {
		if !langtable.IsDebianPackageName(name) {
			return nil, fmt.Errorf("%s names %q, which is no Debian package name; way forward: fix it with `lym config gate --set %s=[...]`, then re-run the same command",
				keyName(gateslot.FarmPackagesKey), name, gateslot.FarmPackagesKey)
		}
	}
	return packages, nil
}

// farmSetupTitle names the setup script's keeper task and firewall rule on the farm machine,
// and the keeper window an earlier setup opened, which the script now stops.
const farmSetupTitle = "lymfarm SSH"

// farmWatchTitle names the setup script's window that shows what the farm machine runs for its peers.
const farmWatchTitle = "lymfarm watch"

// farmHubRecords is the shell pattern of the machine records of hubs in the farm machine's distribution.
// They lie under each user's default state directory, so a user who moved that directory goes unseen.
const farmHubRecords = "/home/*/" + standalonestate.HomeStateSubdir + "/" + standalonestate.LymDirName + "/" +
	lymdirs.HubsDirName + "/" + hubregistry.RecordFileName

// farmPointPortCommand is the PowerShell command that points port {port} at WSL's current NAT address.
// That address changes at every WSL start.
// The command allows the port inbound in a firewall rule titled {title} and the port.
// It removes the proxy and firewall rule an earlier port left.
// It throws when WSL has no address or the proxy is not added.
const farmPointPortCommand = `$ErrorActionPreference='Stop'; $ip=([string](wsl -u root -e hostname -I)).Trim().Split(' ')[0]; if (-not $ip) { throw 'WSL has no address' }; Get-NetFirewallRule -DisplayName '{title} *' -ErrorAction SilentlyContinue | Where-Object { $_.DisplayName -ne '{title} {port}' } | ForEach-Object { $old=$_.DisplayName.Substring('{title} '.Length); netsh interface portproxy delete v4tov4 listenport=$old listenaddress=0.0.0.0 | Out-Null; Remove-NetFirewallRule -Name $_.Name }; netsh interface portproxy delete v4tov4 listenport={port} listenaddress=0.0.0.0 | Out-Null; netsh interface portproxy add v4tov4 listenport={port} listenaddress=0.0.0.0 connectport={port} connectaddress=$ip; if ($LASTEXITCODE -ne 0) { throw ('netsh did not point port {port} at WSL ' + $ip) }; if (-not (Get-NetFirewallRule -DisplayName '{title} {port}' -ErrorAction SilentlyContinue)) { New-NetFirewallRule -DisplayName '{title} {port}' -Direction Inbound -Protocol TCP -LocalPort {port} -Action Allow | Out-Null }; Write-Host ('Pointed port {port} at WSL ' + $ip)`

// farmKeeperHoldArgs are the wsl.exe arguments by which the keeper holds WSL up.
// A rerun of the setup finds an earlier keeper's process by them.
const farmKeeperHoldArgs = "-u root -e sleep infinity"

// farmKeeperLog is the file the keeper appends its errors to, as a path under the farm machine's ProgramData directory.
const farmKeeperLog = lymdirs.FarmUserName + `\keeper.log`

// farmKeeperCommand is the PowerShell command the farm machine's keeper task runs from boot on.
// It points the port at WSL and then holds WSL up.
// Once WSL stops, it does both again a minute later, so a WSL restart's new address is pointed at too.
// An error is appended to the log with its time, since no one sees the task's output.
// A log that cannot be written does not end the loop.
// {point} stands for farmPointPortCommand, {hold} for farmKeeperHoldArgs and {log} for farmKeeperLog.
const farmKeeperCommand = `while ($true) { try { {point}; wsl.exe {hold}; if ($LASTEXITCODE -ne 0) { throw ('wsl.exe ended with exit code ' + $LASTEXITCODE) } } catch { $log=Join-Path $env:ProgramData '{log}'; New-Item -ItemType Directory -Force -Path (Split-Path $log) -ErrorAction SilentlyContinue | Out-Null; Add-Content -Path $log -Value ((Get-Date -Format o) + ' ' + $_) -ErrorAction SilentlyContinue }; Start-Sleep 60 }`

// farmSetupScript is the Windows batch script for the farm machine's WSL distribution.
// It readies that distribution for the farm's server, which runs as the unprivileged farm user.
// {port} stands for the SSH port and {title} for farmSetupTitle.
// {script} stands for the script's own file name.
// {user}, {install} and {toolchains} stand for the farm user, its install directory and its toolchain parent.
// {ramroot} and {ramsize} stand for its RAM root and that root's size, and {packages} for the OS packages it installs.
// {watchtitle} stands for farmWatchTitle, {watch} for the command that window runs and {hubs} for farmHubRecords.
// {hubkey} stands for the key of a hub's path in those records.
// {point} stands for farmPointPortCommand, and {keeper} for farmKeeperCommand as PowerShell's -EncodedCommand takes it.
// {hold} stands for farmKeeperHoldArgs and {log} for farmKeeperLog.
// It runs elevated, asking for it when it lacks it.
// It registers a scheduled task titled farmSetupTitle that runs the keeper command at boot.
// The task runs whether or not a user is logged on, so the farm comes back after a reboot with no window open.
// A rerun updates the task in place first, so a failed registration leaves the earlier keeper running.
// It then stops the keeper an earlier run left, the task's run or an earlier setup's keeper window.
// It starts the task last, so one keeper runs.
// It unregisters every scheduled task an earlier setup registered to run a script of its file name.
// It names each task it removed.
// It keeps the WSL VM up under NAT networking with no swap, turns on systemd and keeps Windows drives and programs out.
// It installs sshd and the packages, and creates the farm user and its directories.
// It has the RAM root mounted for that user at every start of the distribution.
// It stops a farm server that ran as root.
// It writes no SSH key and no sshd setting, so it opens no login by itself.
// On a machine whose distribution holds no hub, it keeps a window that shows the runs of the machine's peers.
// Programs in the distribution cannot start a Windows window, so that window is this script's to open.
// It tries its command until the peer setup script has installed lym.
// The wait between tries starts at 5 seconds and doubles to 60 seconds.
// It points the port at WSL's current address itself too, so a failure to do so ends the setup as failed.
// It also turns hibernation off, so Windows never writes the VM's memory to disk.
// A step that fails leaves the later steps running, and the script then ends saying the setup failed instead of Ready.
// A setting already present in .wslconfig or wsl.conf is left as it is.
// The farm's start probe names one that is wrong.
const farmSetupScript = `@echo off
rem Sets this Windows machine up as a gate farm that lym reaches over SSH as the farm user {user} in its WSL distribution on port {port}.
rem It opens no login: this machine's peer setup script, run inside the distribution, does that.
rem Its scheduled task "{title}" starts at every boot, whether or not a user is logged on, keeps WSL running
rem and points the port at WSL's address, so the farm comes back after a reboot with no window open.
net session >nul 2>&1 || (powershell -NoProfile -Command "Start-Process -Verb RunAs -FilePath '%~f0'" & exit /b)
set failed=

rem 1. Keep the WSL VM up when no console holds it, under NAT networking and with no swap.
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $nl=[Environment]::NewLine; $f=Join-Path $env:USERPROFILE '.wslconfig'; $t=''; if (Test-Path $f) { $t=[string](Get-Content $f -Raw) }; $added=@(); foreach ($kv in 'networkingMode=nat','vmIdleTimeout=-1','swap=0') { $k=$kv.Split('=')[0]; if ($t -notmatch ('(?m)^\s*'+$k+'\s*=')) { if ($t -notmatch '\[wsl2\]') { $t=$t.TrimEnd()+$nl+'[wsl2]'+$nl }; $t=$t -replace '\[wsl2\]',('[wsl2]'+$nl+$kv); $added+=$kv } }; if ($added) { Set-Content -Path $f -Value $t; Write-Host ('Set '+($added -join ', ')+' in .wslconfig; restarting WSL'); wsl --shutdown }"
if %errorlevel% neq 0 set failed=1

rem 2. Let systemd start sshd, and keep Windows drives and Windows programs out of the distribution.
wsl -u root -e sh -c "set -e; f=/etc/wsl.conf; touch $f; c=0; grep -q '^systemd=true' $f || { printf '\n[boot]\nsystemd=true\n' >>$f; c=1; }; grep -q '^\[automount\]' $f || { printf '\n[automount]\nenabled=false\n' >>$f; c=1; }; grep -q '^\[interop\]' $f || { printf '\n[interop]\nenabled=false\n' >>$f; c=1; }; [ $c = 0 ] || touch /run/lymfarm-restart"
if %errorlevel% neq 0 set failed=1
wsl -u root -e test -f /run/lymfarm-restart && (echo Wrote /etc/wsl.conf; restarting WSL & wsl --shutdown)

rem 3. Install sshd and the packages the farm's runs need: {packages}.
rem    A name that an installed package provides is held, and only what is lacking is installed.
wsl -u root -e sh -c "h=$(dpkg-query -W -f='${db:Status-Status} ${Package}, ${Provides}\n' 2>/dev/null | sed -n 's/^installed //p' | tr ',' '\n' | awk '{print $1}' | cut -d: -f1); m=; for p in {packages}; do echo $h | tr ' ' '\n' | grep -qxF $p || m=$m' '$p; done; command -v sshd >/dev/null || m=$m' openssh-server'; case $m in '') ;; *) apt-get update && DEBIAN_FRONTEND=noninteractive apt-get install -y --no-install-recommends $m ;; esac"
if %errorlevel% neq 0 set failed=1

rem 4. Create the farm user {user}, its install directory {install}, its toolchain directory {toolchains} and its RAM root {ramroot}.
rem    The RAM root is a tmpfs of the farm user that /etc/fstab mounts at every start of the distribution.
rem    A farm server still running as root from an earlier setup is stopped, its RAM root mount is dropped,
rem    and its files are handed to {user}.
wsl -u root -e sh -c "set -e; id -u {user} >/dev/null 2>&1 || useradd --create-home --shell /bin/bash {user}; pkill -u root -f '^{install}/' && sleep 2 || true; if mountpoint -q {ramroot} && ! findmnt -no OPTIONS {ramroot} | grep -qw uid=$(id -u {user}); then umount -l {ramroot}; fi; mkdir -p {ramroot}; install -d -o {user} -g {user} -m 0700 {install}; chown -R {user}:{user} {install}; install -d -o {user} -g {user} -m 0755 {toolchains}; grep -q ' {ramroot} ' /etc/fstab || echo tmpfs {ramroot} tmpfs size={ramsize},mode=0700,uid=$(id -u {user}),gid=$(id -g {user}),nosuid,nodev 0 0 >>/etc/fstab; mountpoint -q {ramroot} || mount {ramroot}"
if %errorlevel% neq 0 set failed=1

rem 5. Remove the scheduled tasks an earlier setup registered to start the farm at logon: any task whose action runs a {script}.
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $name=[regex]::Escape('{script}'); $old=@(Get-ScheduledTask | Where-Object { @($_.Actions | Where-Object { ([string]$_.Execute + ' ' + [string]$_.Arguments) -match $name }).Count -gt 0 }); foreach ($task in $old) { Unregister-ScheduledTask -TaskName $task.TaskName -TaskPath $task.TaskPath -Confirm:$false; Write-Host ('Removed the scheduled task ' + $task.TaskPath + $task.TaskName) }; if (-not $old) { Write-Host 'No scheduled task of an earlier farm setup to remove' }"
if %errorlevel% neq 0 set failed=1

rem 6. Point port {port} at WSL's current NAT address, which changes at every WSL start.
rem    The proxy and firewall rule of an earlier port are removed first.
powershell -NoProfile -ExecutionPolicy Bypass -Command "{point}"
if %errorlevel% neq 0 set failed=1

rem 7. Keep WSL running with the scheduled task "{title}", which starts at every boot, whether or not a user is logged on.
rem    It points port {port} at WSL's address as step 6 does and holds WSL up, and once WSL stops it does both again a minute later.
rem    It appends its errors to {log} under the ProgramData directory.
rem    The task is updated in place first, so a failed registration leaves the earlier keeper running.
rem    The keeper an earlier run left is then stopped, the task's run or the window "{title}" of an earlier setup,
rem    and the task is started, so one keeper runs.
powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $action=New-ScheduledTaskAction -Execute 'powershell.exe' -Argument '-NoProfile -NonInteractive -ExecutionPolicy Bypass -EncodedCommand {keeper}'; $trigger=New-ScheduledTaskTrigger -AtStartup; $principal=New-ScheduledTaskPrincipal -UserId ([Security.Principal.WindowsIdentity]::GetCurrent().Name) -LogonType S4U -RunLevel Highest; $settings=New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries; Register-ScheduledTask -TaskName '{title}' -Action $action -Trigger $trigger -Principal $principal -Settings $settings -Force | Out-Null; Get-ScheduledTask -TaskName '{title}' | Stop-ScheduledTask; Get-CimInstance Win32_Process | Where-Object { ($_.Name -eq 'cmd.exe' -and $_.CommandLine -match '{title}') -or ($_.Name -eq 'wsl.exe' -and $_.CommandLine -match '{hold}') } | ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue; Write-Host ('Stopped the earlier WSL keeper process ' + $_.ProcessId) }; Start-ScheduledTask -TaskName '{title}'; Write-Host 'Registered and started the task {title}, which keeps WSL running from every boot'"
if %errorlevel% neq 0 set failed=1

rem 8. Keep Windows from writing the VM's memory to disk; turning hibernation off also turns fast startup off.
powercfg /hibernate off
if %errorlevel% neq 0 set failed=1

rem 9. On a machine that only serves, one whose distribution holds no hub, keep the window "{watchtitle}" open.
rem    It shows which machine and hub runs which tests here, once the peer setup script has installed lym.
set hubs=
wsl -u root -e sh -c "grep -qs {hubkey} {hubs}"
if %errorlevel% equ 0 set hubs=1
if not defined hubs powershell -NoProfile -ExecutionPolicy Bypass -Command "$ErrorActionPreference='Stop'; $visible=Get-CimInstance Win32_Process -Filter 'Name=''cmd.exe''' | Where-Object { $_.CommandLine -match '{watchtitle}' }; if (-not $visible) { Start-Process cmd.exe -ArgumentList '/c title {watchtitle} & echo Waits for the peer setup script to install lym. & powershell -NoProfile -Command $wait=5; do { wsl.exe -u {user} -e {watch}; $code=$LASTEXITCODE; if ($code -ne 0) { Start-Sleep $wait; $wait=$wait*2; if ($wait -gt 60) { $wait=60 } } } while ($code -ne 0)'; Write-Host 'Started the window {watchtitle}' } else { Write-Host 'The window {watchtitle} is already open' }"
if %errorlevel% neq 0 set failed=1

if defined failed (echo Setup failed; see the messages above.) else (echo Ready: port {port} points at WSL, and the task {title} keeps it so from every boot; this machine's peer setup script, run inside the distribution, opens the login.)
pause
`

// renderFarmSetupScript returns the setup script that points SSH port port at the distribution and installs packages.
// The script has Windows line endings.
func renderFarmSetupScript(port string, packages []string) string {
	fill := strings.NewReplacer(
		"{port}", port, "{title}", farmSetupTitle, "{script}", lymdirs.FarmSetupScriptName, "{user}", lymdirs.FarmUserName,
		"{install}", lymdirs.FarmInstallDir, "{toolchains}", lymdirs.FarmToolchainParent,
		"{ramroot}", lymdirs.FarmRAMRootDir, "{ramsize}", lymdirs.FarmRAMRootSize, "{packages}", strings.Join(packages, " "),
		"{watchtitle}", farmWatchTitle, "{hubs}", farmHubRecords, "{hubkey}", hubregistry.HubPathKey,
		"{hold}", farmKeeperHoldArgs, "{log}", farmKeeperLog,
		"{watch}", strings.Join([]string{lymdirs.FarmInstallDir + "/" + lymdirs.FarmServerName, farmwire.FarmCommand, farmwire.WatchMode}, " "),
	)
	pointPort := fill.Replace(farmPointPortCommand)
	keeper := fill.Replace(strings.ReplaceAll(farmKeeperCommand, "{point}", pointPort))
	filled := strings.NewReplacer("{point}", pointPort, "{keeper}", encodePowerShellCommand(keeper)).Replace(fill.Replace(farmSetupScript))
	return strings.ReplaceAll(filled, "\n", "\r\n")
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

// newFarmPairing returns the pairing a start sends the farm: the hub's token and farm server digest,
// and the candidate addresses the farm dials to reach the listener.
// peer is this machine's name as the farm's policy names it, and origin is the hub's origin repository.
// row is the hub's language row, its gate.scoper, which a farm that keeps that row off itself refuses.
func newFarmPairing(hubName, peer, origin, row string, token []byte, digest string, candidates []string) farmwire.Pairing {
	return farmwire.Pairing{
		Hub: hubName, Token: hex.EncodeToString(token), SHA256: digest,
		HandshakeVersion: farmwire.HandshakeVersion, InstallDir: lymdirs.FarmInstallDir, Candidates: candidates,
		Peer: peer, Origin: origin, Row: row,
	}
}

// hubFarmPairing returns the pairing that the hub of location sends the farm of the chosen peer.
// It names the hub's short name, its origin without credentials, its language row and this machine's name.
// It also holds the hub's farm token, digest and candidates.
// It refuses a hub that has no short name and one whose prime has no origin remote, each with the way forward.
func hubFarmPairing(location *lymcwd.Location, peer, row, digest string, candidates []string) (farmwire.Pairing, error) {
	hubName, found := fabricengine.ReadShortname(configDirs(location, true).Board)
	if !found {
		return farmwire.Pairing{}, errors.New("the hub has no short name; way forward: record one with `lym fabric shortname <shortname>` from the prime")
	}
	origin, err := hubOrigin(location)
	if err != nil {
		return farmwire.Pairing{}, err
	}
	machine, err := machinename.Name()
	if err != nil {
		return farmwire.Pairing{}, fmt.Errorf("read this machine's name: %w; way forward: re-run the same command", err)
	}
	token, err := readFarmToken(farmTokenPath(location))
	if err != nil {
		return farmwire.Pairing{}, err
	}
	pairing := newFarmPairing(hubName, machine, origin, row, token, digest, candidates)
	pairing.Farm = peer
	return pairing, nil
}

// hubOrigin returns the origin repository of the hub of location, without the credentials the URL holds.
// The farm stores the origin and prints it in refusals, so a user and token in it stay here.
func hubOrigin(location *lymcwd.Location) (string, error) {
	origin, err := fabricengine.HubOriginURL(location.HubPath)
	if err != nil {
		return "", fmt.Errorf("read the hub's origin: %w; way forward: run `git -C <prime> remote add origin <url>` in the hub, then re-run the same command", err)
	}
	return peerengine.StripOriginCredentials(origin), nil
}

// peerForward returns the SSH session the listener of location keeps to peer's farm machine at destination.
// Each round asks the farm machine for the port it pins for the hub's origin, and claims that port for this hub.
// The session's reverse forward takes that port on the farm machine's loopback to the listener on listen.
func peerForward(location *lymcwd.Location, peer, destination, listen string) farmlisten.Forward {
	return farmlisten.Forward{
		Peer: peer, Destination: destination,
		Port: func(ctx context.Context) (int, error) {
			origin, err := hubOrigin(location)
			if err != nil {
				return 0, err
			}
			return askFarmPort(ctx, peer, destination, origin)
		},
		Claim: func(port int) (func(), error) {
			dirs, err := netstate.PeerDirs()
			if err != nil {
				return nil, fmt.Errorf("locate this machine's peer directories: %w; way forward: set HOME, or on Windows LOCALAPPDATA, to an absolute path", err)
			}
			return peerengine.ClaimForward(dirs, peer, port, location.HubPath)
		},
		Command: func(ctx context.Context, port int) *exec.Cmd {
			// The port ask runs first and fails with this error, so no session starts without the key.
			keyPath, _ := peerKeyPath(peer)
			return farmForwardCommand(ctx, keyPath, destination, listen, port)
		},
	}
}

// askFarmPort asks the farm machine at destination, as peer, for the loopback port it pins for the hub of origin.
// origin is the hub's origin without credentials.
// It accepts only a number from lymdirs.PeerPortFirst to lymdirs.PeerPortLast.
// A failed login is an error that entryFailure words.
// An answer out of range names the farm machine's lym and setup script.
func askFarmPort(ctx context.Context, peer, destination, origin string) (int, error) {
	if peer == "" {
		return 0, fmt.Errorf("the farm machine at %s was not asked for its port: %w; way forward: pair the hub with an approved peer by running `lym gate farm pair` from the prime",
			destination, errFarmUnasked)
	}
	keyPath, err := peerKeyPath(peer)
	if err != nil {
		return 0, fmt.Errorf("locate this machine's key for peer %s: %w; way forward: set HOME, or on Windows LOCALAPPDATA, to an absolute path, then re-run the same command", peer, err)
	}
	ctx, cancel := context.WithTimeout(ctx, farmPortAskBound)
	defer cancel()
	target, err := resolveSSHTarget(ctx, destination)
	if err != nil {
		return 0, err
	}
	cmd := peerengine.SSHCommand(ctx, keyPath, destination, nil, peerengine.EntryPort, origin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	logger.Debug("gate farm: asking the farm machine over SSH for its pinned port", "destination", destination, "peer", peer)
	err = cmd.Run()
	logger.Debug("gate farm: the SSH port ask ended", "destination", destination, "exit", cmd.ProcessState.ExitCode(), "err", err)
	if err != nil {
		return 0, entryFailure("the port ask", destination, target, err, stderr.String())
	}
	answer := strings.TrimSpace(stdout.String())
	port, err := strconv.Atoi(answer)
	if err != nil || port < lymdirs.PeerPortFirst || port > lymdirs.PeerPortLast {
		return 0, fmt.Errorf("the port ask on %s answered %q, which is no port from %d to %d, so the lym installed there is of another build; "+
			"way forward: the operator runs that machine's peer setup script with the operator's lym of this build, from a shell outside any lym session, then re-run the same command",
			destination, answer, lymdirs.PeerPortFirst, lymdirs.PeerPortLast)
	}
	return port, nil
}

// farmForwardCommand returns the ssh command of the session that carries a farm's connection to the listener on listen.
// Its reverse forward takes port on the farm machine's loopback to the listener.
// It names no listen host, so ssh sends the host name `localhost`.
// The farm machine's authorized key admits that name for its pinned ports.
// ssh exits once that forward fails.
// It logs in with the private key file at keyPath and runs in batch mode with a connect bound.
// It accepts a host key it has not seen before.
// It ends once the farm machine leaves sshAliveCount keepalive probes in a row unanswered.
// Its command word forward prints farmwire.ForwardReadyLine and then holds while the session's stdin stays open.
// sshd answers the forward's request before it starts that command, so the line follows a forward that holds.
func farmForwardCommand(ctx context.Context, keyPath, destination, listen string, port int) *exec.Cmd {
	// The config load has checked that listen is host:port.
	host, listenPort, _ := net.SplitHostPort(listen)
	if bindsEveryInterface(host) {
		host = loopbackHost
	}
	forward := strconv.Itoa(port) + ":" + net.JoinHostPort(host, listenPort)
	return peerengine.SSHCommand(ctx, keyPath, destination, []string{
		"-o", "ExitOnForwardFailure=yes",
		"-o", "ServerAliveInterval=" + strconv.Itoa(sshAliveSeconds), "-o", "ServerAliveCountMax=" + strconv.Itoa(sshAliveCount),
		"-R", forward,
	}, peerengine.EntryForward)
}

// awaitFarmForward waits until the live listener of paths records that its SSH forward to peer's destination holds.
// It returns the loopback port that forward holds on the farm machine.
// The farm's server dials the listener through that port.
// So a start under the SSH transport waits for it.
// It fails once forwardUpBound passes, with the forward's last cause and its way forward.
// It fails at once for a listener that keeps no forward of peer to destination.
// Such a listener drains for the config it no longer serves.
func awaitFarmForward(ctx context.Context, paths farmlisten.Paths, peer, destination string) (int, error) {
	deadline := time.Now().Add(forwardUpBound)
	for {
		record, live, err := readListener(paths)
		chosen := record.For(peer)
		switch {
		case err != nil:
			return 0, fmt.Errorf("read the farm listener's state: %w; way forward: re-run the same command", err)
		case !live:
			return 0, errors.New("no farm listener is live to keep the SSH forward that carries the farm's connection; way forward: re-run the same command")
		case chosen.Forward == nil || chosen.Forward.Destination != destination:
			return 0, fmt.Errorf("the farm listener keeps no SSH forward to %s, since it started under another %s or %s, and it drains for that; way forward: re-run the same command once it has ended",
				destination, keyName(gateslot.FarmTransportKey), keyName(gateslot.FarmSSHKey))
		case chosen.Forward.Up:
			return chosen.Forward.Port, nil
		case time.Now().After(deadline):
			return 0, fmt.Errorf("the SSH forward to %s did not hold within %s: %s", destination, forwardUpBound, chosen.DownReason(live))
		}
		select {
		case <-ctx.Done():
			return 0, fmt.Errorf("wait for the SSH forward to %s: %w; way forward: re-run the same command", destination, ctx.Err())
		case <-time.After(time.Second):
		}
	}
}

// sshRefusal returns the error of a login on destination whose ssh reached no shell there, printed being ssh's stderr.
// A changed host key and a refused key each name their own way forward.
// A refused key's error wraps errFarmKeyRefused.
// Every other cause returns an error wrapping errFarmUnreachable.
// A farm machine whose peer setup script has not run holds no line for this machine's key, so it refuses the login.
func sshRefusal(destination string, target sshTarget, printed string) error {
	switch {
	case strings.Contains(printed, "Host key verification failed"):
		// known_hosts names a host on another port than ssh's own in brackets.
		known := target.host
		if target.port != "22" {
			known = "[" + target.host + "]:" + target.port
		}
		return fmt.Errorf("ssh refuses the host key of %s: %s; way forward: when the farm machine's distribution was reinstalled, remove the old key with `ssh-keygen -R '%s'`, then re-run the same command",
			destination, printed, known)
	// The bracket tells a refused login from a connect the system denies, which names no authentication methods.
	case strings.Contains(printed, "Permission denied ("):
		return fmt.Errorf("the farm machine at %s %w: %s; way forward: the operator runs `lym peer approve` for this machine on the farm machine, "+
			"then that machine's peer setup script, each from a shell outside any lym session, then re-run the same command",
			destination, errFarmKeyRefused, printed)
	}
	return fmt.Errorf("%w at %s: %s", errFarmUnreachable, destination, printed)
}

// entryFailure returns the error of a login to destination that failed with err.
// what names the request the login made, and printed is ssh's stderr.
// Exit 255 is sshRefusal's.
// Exit farmUsageExit says the installed lym there is older than the farm entry, and names the ways past it.
// An exit whose stderr holds a farm line carries that line, which names its way forward.
// Any other exit names the operator's run of the peer setup script.
// A forced command whose installed lym is missing, cut short or crashing prints no farm line.
func entryFailure(what, destination string, target sshTarget, err error, printed string) error {
	printed = strings.TrimSpace(printed)
	var exited *exec.ExitError
	if errors.As(err, &exited) {
		switch exited.ExitCode() {
		case sshUnreachableExit:
			return sshRefusal(destination, target, printed)
		case farmUsageExit:
			return fmt.Errorf("%s on %s failed: the lym installed there is older than the farm entry: %s; "+
				"way forward: install a signed release of this build or later there, "+
				"or the operator runs that machine's peer setup script with the operator's lym of this build, from a shell outside any lym session",
				what, destination, printed)
		}
		for line := range strings.Lines(printed) {
			if line = strings.TrimSpace(line); strings.HasPrefix(line, farmLinePrefix) {
				return fmt.Errorf("%s on %s failed: %s", what, destination, line)
			}
		}
	}
	return fmt.Errorf("%s on %s failed: %v: %s; way forward: the operator runs that machine's peer setup script, "+
		"which installs the lym the forced command runs, from a shell outside any lym session, then re-run the same command",
		what, destination, err, printed)
}

// startFarmOverSSH starts the farm's server of the hub of location on the farm machine of the hub's chosen peer.
// The peer's destination replaces cfg's SSH destination.
// It refuses while no peer is chosen, with the cause that peerCause words.
// It refuses a hub whose prime has no origin remote, since the pairing names the hub's origin.
// It logs in as the chosen peer with this machine's key for that peer, and sends the word `start`.
// The login's stdin holds a farmwire.Handoff: the hub's pairing and the slot count of gate.farm.slots.
// The farm machine's entry starts the farm's server there, which dials the listener.
// A farm server already running there takes the pairing instead, and the started one ends.
// It fetches no build: the farm's lym changes by a signed release or by the operator's run of the peer setup script.
// It removes the hub's kept farm server builds that neither the start nor a connected farm uses.
// It starts the hub's listener first when none runs.
// Under the SSH transport it then waits for the listener's SSH forward to hold, through which the server dials.
// The login, the wait and the handoff are those of handFarmPairing.
// Unless evenIfConnected is set, a connected farm of the chosen peer with cfg's slot count or more gets no start;
// set, it hands a connected farm's server the pairing again.
// A connected farm that offers fewer slots than cfg names gets a start, so its server drains for the one started.
// It returns a line saying what it did, which holds the line the entry printed.
// A failed login is an error that entryFailure words.
// One wrapping errFarmUnreachable says the farm machine did not answer over SSH.
// A caller holds the farm directory's start lock, so two starts never run at once.
func startFarmOverSSH(ctx context.Context, location *lymcwd.Location, cfg gateslot.Config, evenIfConnected bool) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, sshStartBound)
	defer cancel()
	cfg, peer := choosePeerFarm(cfg)
	if peer.Bar != farmcore.PeerChosen {
		return "", errors.New(peerCause(peer, cfg))
	}
	if err := ensureFarmListener(location); err != nil {
		return "", fmt.Errorf("start the farm listener: %w; way forward: re-run the same command", err)
	}
	record, live, err := readListener(farmPaths(location))
	if err != nil {
		return "", fmt.Errorf("read the farm listener's state: %w; way forward: re-run the same command", err)
	}
	chosen := record.For(peer.Name)
	if live && len(chosen.Farms) > 0 && !evenIfConnected && chosen.Farms[0].Peer == peer.Name && offersSlots(chosen.Farms[0], cfg.Farm.Slots) {
		return fmt.Sprintf("the farm on %s is connected, so nothing was started", chosen.Farms[0].Machine), nil
	}
	binary, err := selfexec.LymBinary()
	if err != nil {
		return "", fmt.Errorf("locate the running lym: %w", err)
	}
	digest, err := keepFarmServer(binary, farmServerBinDir(location))
	if err != nil {
		return "", fmt.Errorf("keep the farm server: %w; way forward: re-run the same command", err)
	}
	inUse := []string{digest}
	if live {
		for _, farm := range record.HeldFarms() {
			inUse = append(inUse, farm.BuildID)
		}
	}
	if err := pruneFarmServers(farmServerBinDir(location), inUse); err != nil {
		logger.Warn("gate farm: kept farm server builds that no farm uses stay in the hub", "err", err)
	}
	return handFarmPairing(ctx, location, cfg, farmcore.PeerEntry{Name: peer.Name, Destination: peer.Destination}, digest)
}

// handFarmPairing hands the hub's pairing to the farm machine of peer, which starts the farm's server there.
// digest names the kept farm server build the pairing carries, and the hub's listener already runs.
// It logs in at peer's destination with this machine's key for peer.
// It sends the word `start`, with the handoff on stdin.
// Under the SSH transport it first waits for the listener's SSH forward to peer's farm machine to hold.
// It returns a line saying what it did, and a failed login is an error that entryFailure words.
func handFarmPairing(ctx context.Context, location *lymcwd.Location, cfg gateslot.Config, peer farmcore.PeerEntry, digest string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, sshStartBound)
	defer cancel()
	cfg.Farm.SSH = peer.Destination
	target, err := resolveSSHTarget(ctx, cfg.Farm.SSH)
	if err != nil {
		return "", err
	}
	// Under the SSH transport the farm dials the port the listener's forward holds, which the pairing names once it holds.
	var candidates []string
	if !cfg.Farm.OverSSH() {
		if candidates, err = farmCandidates(cfg.Farm, machinename.Hostname, upInterfaceAddrs); err != nil {
			return "", fmt.Errorf("%w; way forward: re-run the same command", err)
		}
	}
	pairing, err := hubFarmPairing(location, peer.Name, cfg.Scoper, digest, candidates)
	if err != nil {
		return "", err
	}
	if cfg.Farm.OverSSH() {
		port, err := awaitFarmForward(ctx, farmPaths(location), peer.Name, cfg.Farm.SSH)
		if err != nil {
			return "", err
		}
		pairing.Candidates = []string{net.JoinHostPort(loopbackHost, strconv.Itoa(port))}
	}
	keyPath, err := peerKeyPath(peer.Name)
	if err != nil {
		return "", fmt.Errorf("locate this machine's key for peer %s: %w; way forward: set HOME, or on Windows LOCALAPPDATA, to an absolute path, then re-run the same command", peer.Name, err)
	}
	handoff, err := json.Marshal(farmwire.Handoff{HandshakeVersion: farmwire.HandshakeVersion, Pairing: pairing, Slots: cfg.Farm.Slots})
	if err != nil {
		return "", fmt.Errorf("encode the handoff: %w", err)
	}

	// The pairing travels on the encrypted connection's stdin alone, never in a command line.
	cmd := peerengine.SSHCommand(ctx, keyPath, cfg.Farm.SSH, nil, peerengine.EntryStart)
	cmd.Stdin = bytes.NewReader(handoff)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	logger.Info("gate farm: starting the farm's server over SSH", "destination", cfg.Farm.SSH, "peer", peer.Name)
	err = cmd.Run()
	logger.Info("gate farm: the SSH start ended", "destination", cfg.Farm.SSH, "exit", cmd.ProcessState.ExitCode(), "err", err)
	if err != nil {
		return "", entryFailure("the start", cfg.Farm.SSH, target, err, stderr.String())
	}
	return fmt.Sprintf("started the farm's server at %s, which dials this machine once its start probe passes; the farm machine says: %s",
		cfg.Farm.SSH, strings.TrimSpace(stdout.String())), nil
}

// offersSlots reports whether farm, a connected farm, offers at least slots, the run slot count the hub's config names.
// A farm that offers more keeps them, since its server keeps the larger count another paired hub names.
// A count of 0 keeps the farm's own count, which every farm offers.
func offersSlots(farm farmlisten.Farm, slots int) bool {
	return farm.Slots >= slots
}

// farmStartFromHost is the way past a refusal, inside a tent, to start the farm's listener or its server.
const farmStartFromHost = "run `lym gate farm start` from a host shell outside any tent"

// farmStartCmd builds `lym gate farm start`.
func farmStartCmd() *cobra.Command {
	var repin bool
	cmd := &cobra.Command{
		Use:         "start",
		Short:       "start the farm's server over SSH unless a farm is connected",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `start reaches the farm machine of the hub's chosen peer over SSH as the farm user, with this machine's key for that peer.
It sends the word start, with the hub's pairing and ` + keyName(gateslot.FarmSlotsKey) + ` on stdin, and the farm machine's entry starts the farm's server there.
The chosen peer's destination replaces ` + keyName(gateslot.FarmSSHKey) + `, and start refuses while no peer is chosen, naming the way forward.
A hub with several live peers starts the chosen peer's server alone.
start refuses a chosen peer that serves as its own user, which dials this machine itself:
run ` + "`lym machine start`" + ` on that peer once each machine approves the other.
start refuses inside a tent, since this machine's key for the peer lies out of a tent's reach.
start fetches no lym: the farm's lym changes by a newer signed release, or by the operator's run of the farm machine's peer setup script.
start keeps this hub's lym build, and removes the kept builds that no connected farm runs.
A farm server already running there takes the pairing beside the ones it serves.
Under ` + keyName(gateslot.FarmTransportKey) + ` ssh, start first waits for the listener's SSH forward to hold,
since the farm dials through it; a forward that does not hold is a refusal naming its cause.
start first starts the hub's listener when none runs, and starts nothing while the chosen peer's farm is connected,
unless that farm offers fewer slots than ` + keyName(gateslot.FarmSlotsKey) + ` names:
its server then drains, ending once its active runs have, and the server started serves with the new count.
Concurrent starts run one, and a later one answers that a start runs.
--repin makes the listener send the farm a repin naming the release key this machine trusts,
which is the only way the farm's release pin is replaced.
It refuses inside a tent and on a machine that trusts no release key,
and the farm takes the repin only on a connection whose hub's token passed the handshake.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runFarmStart(cmd.Context(), cmd.OutOrStdout(), repin))
			return nil
		},
	}
	cmd.Flags().BoolVar(&repin, "repin", false, "replace the farm's release pin with the key this machine trusts")
	return cmd
}

// runFarmStart starts the farm's server of the hub that contains the seam cwd over SSH, and returns the verb's exit code.
// With repin it also has the hub's listener send the farm this machine's release key to pin.
// A tented process and a machine that trusts no release key are refused that before anything else is read.
// This machine's key for the chosen peer lies in the credential directory, which no tent may read.
// So a tented start is refused.
func runFarmStart(ctx context.Context, out io.Writer, repin bool) int {
	refuse := func(format string, args ...any) int {
		return output.Err(out, "gate farm start: "+fmt.Sprintf(format, args...))
	}
	if err := hubgeom.RefuseHubDaemonInTent("farm start", farmStartFromHost); err != nil {
		return refuse("%v", err)
	}
	if repin {
		dirs, err := netstate.ReleaseDirs()
		if err != nil {
			return refuse("resolve this machine's state directory: %v; way forward: take the step it names, then re-run the same command", err)
		}
		_, linked, err := lymrelease.Trusted(dirs)
		if err != nil {
			return refuse("read this machine's release trust: %v; way forward: take the step it names, then re-run the same command", err)
		}
		if !linked {
			return refuse("--repin pins the release key this machine trusts, and it trusts none; way forward: run `lym machine release key` " +
				"on the machine that signs releases or `lym machine release trust` on a receiver, then the same command again")
		}
	}
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return refuse("cannot read the working directory: %v; way forward: re-run the same command", err)
	}
	location, inHub, err := resolveHub(cwd)
	if err != nil {
		return refuse("%v; way forward: re-run the same command", err)
	}
	if !inHub {
		return refuse("no hub contains %s; way forward: run it from a directory inside the hub's worktrees", cwd)
	}
	cfg, err := gateslot.LoadConfig(configDirs(location, true))
	if err != nil {
		return refuse("cannot read the hub's gate config: %v; way forward: take the step it names, then re-run the same command", err)
	}
	if !cfg.Farm.Enabled {
		return refuse("%s is false; way forward: run `lym config gate --set %s=true` from the prime%s", keyName(gateslot.FarmEnabledKey), gateslot.FarmEnabledKey, roleClause)
	}
	// A barred choice leaves gate.farm.ssh empty for a hub that names only peers, so it is checked before that key is.
	// A hub that names neither key has no peer cause to name.
	namesFarm := cfg.Farm.SSH != "" || len(cfg.Farm.Peers) > 0
	cfg, peer := choosePeerFarm(cfg)
	if namesFarm && peer.Bar != farmcore.PeerChosen {
		return refuse("%s", peerCause(peer, cfg))
	}
	// Ahead of the empty destination below, which this peer's reads would otherwise answer for.
	if peer.OwnUser {
		return refuse("the hub's chosen peer %s serves as its own user, so it dials this machine itself and no login here starts its server; "+
			"way forward: run `lym machine start` on %s, once each machine approves the other", peer.Name, peer.Name)
	}
	if cfg.Farm.Listen == "" || cfg.Farm.SSH == "" {
		return refuse("%s or %s is empty; way forward: run `lym gate farm pair --ssh ssh://%s@<farm machine>:2222` from the prime",
			keyName(gateslot.FarmListenKey), keyName(gateslot.FarmSSHKey), lymdirs.FarmUserName)
	}
	farmDir := filepath.Dir(farmPaths(location).Lock)
	if err := os.MkdirAll(farmDir, 0o700); err != nil {
		return refuse("create the farm directory: %v; way forward: re-run the same command", err)
	}
	// Marked ahead of the start lock, so the farm a running start brings up is sent the repin.
	if repin {
		if err := farmlisten.MarkRepin(farmPaths(location)); err != nil {
			return refuse("%v; way forward: re-run the same command", err)
		}
	}
	held, acquired, err := lock.TryAcquireWriteLock(filepath.Join(farmDir, lymdirs.FarmStartLockName))
	if err != nil {
		return refuse("lock the farm's start: %v; way forward: re-run the same command", err)
	}
	if !acquired {
		if repin {
			return refuse("another start of the farm's server runs, so the listener is not asked for the repin; " +
				"way forward: run the same command again once that start ends")
		}
		return output.Ok(out, map[string]any{"started": false, "outcome": "another start of the farm's server runs"})
	}
	defer held.Release()
	if err := runproc.Register(fabriclayout.RunProcDir(location.HubPath), runproc.HubOwner, runproc.SelfRecord(runproc.RoleFarmStarter)); err != nil {
		logger.Warn("gate farm start: could not register the start as a hub process", "err", err)
	}

	outcome, err := startFarmOverSSH(ctx, location, cfg, false)
	switch {
	case errors.Is(err, errFarmUnreachable):
		return refuse("%v; way forward: check that the farm machine is on and has run the setup script `lym gate farm pair` writes, then re-run the same command", err)
	case err != nil:
		return refuse("%v", err)
	}
	if repin {
		if err := farmlisten.AskRepin(ctx, farmPaths(location)); err != nil {
			return refuse("the farm's listener did not take the repin: %v; "+
				"way forward: run the same command again; the next farm connection sends the repin anyway", err)
		}
	}
	return output.Ok(out, map[string]any{"started": true, "outcome": outcome})
}

// farmStartStamp returns the start stamp in the farm directory of paths.
// Its modification time is when a gate call last started the farm's server.
func farmStartStamp(paths farmlisten.Paths) string {
	return filepath.Join(filepath.Dir(paths.Lock), lymdirs.FarmStartStampName)
}

// lastFarmStart returns when a gate call last started the farm's server of the listener of paths.
// It returns the zero time when none did.
func lastFarmStart(paths farmlisten.Paths) time.Time {
	return stampTime(farmStartStamp(paths))
}

// stampTime returns the modification time of the stamp file at path, the zero time when there is none.
func stampTime(path string) time.Time {
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

// touchStamp writes the stamp file at path and dates it now.
func touchStamp(path string, now time.Time) error {
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		return err
	}
	return os.Chtimes(path, now, now)
}

// startDetachedFarmVerb starts `lym gate farm` with args, detached, in the anchor worktree of location.
// Its output goes to the log logName names in the hub's farm directory, emptied first once it passes farmStartLogCap.
func startDetachedFarmVerb(location *lymcwd.Location, logName string, args ...string) error {
	lym, err := selfexec.LymBinary()
	if err != nil {
		return err
	}
	logPath := filepath.Join(filepath.Dir(farmPaths(location).Lock), logName)
	flags := os.O_WRONLY | os.O_CREATE | os.O_APPEND
	if info, err := os.Stat(logPath); err == nil && info.Size() > farmStartLogCap {
		flags |= os.O_TRUNC
	}
	log, err := os.OpenFile(logPath, flags, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := exec.Command(lym, append([]string{"gate", "farm"}, args...)...)
	cmd.Dir = location.AnchorPath()
	cmd.Stdout = log
	cmd.Stderr = log
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	logger.Info("gate farm: started a detached farm verb", "args", args, "pid", cmd.Process.Pid, "log", logPath)
	proc.Reap(cmd)
	return nil
}

// joinFarmInBackground starts `lym gate farm pair` detached in the hub of location when a pairing of the hub is due.
// One is due once the hub has a chosen peer, peer, whether it names a destination or serves as its own user and dials in.
// listed is the hub's gate.farm.peers.
// With it empty, the one farm machine paired with this machine makes a pairing due too.
// That machine's record must name its SSH destination and list a paired hub.
// It is not due while the join stamp dates a pairing a gate call started less than the join retry span ago.
// The pairing takes that destination, so the hub's later calls use the farm the hub is paired with.
// It touches the join stamp first, so the gate calls of the next retry span start none.
// A call that finds a pairing due decides again under the farm directory's join lock, so concurrent calls start one.
// The pairing's output goes to the join log in the hub's farm directory.
// Inside a tent it refuses a due pairing, since the listener the pairing starts would end with the tent's session.
func joinFarmInBackground(location *lymcwd.Location, peer farmcore.PeerChoice, listed []string) error {
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return err
	}
	_, unpaired := pairedFarmDestination(stateDir)
	farmDir := filepath.Dir(farmPaths(location).Lock)
	stamp := filepath.Join(farmDir, lymdirs.FarmJoinStampName)
	due := func(now time.Time) bool {
		return farmcore.JoinDue(farmcore.JoinFacts{
			MachinePaired: peer.Name != "" || (len(listed) == 0 && unpaired == nil),
			SinceLastJoin: now.Sub(stampTime(stamp)),
		})
	}
	if !due(time.Now()) {
		return nil
	}
	if err := hubgeom.RefuseHubDaemonInTent("farm pairing", "run `lym gate farm pair` from a host shell outside any tent"); err != nil {
		return err
	}
	if err := os.MkdirAll(farmDir, 0o700); err != nil {
		return err
	}
	held, err := lock.AcquireWriteLock(filepath.Join(farmDir, lymdirs.FarmJoinLockName))
	if err != nil {
		return err
	}
	defer held.Release()
	now := time.Now()
	if !due(now) {
		return nil
	}
	if err := touchStamp(stamp, now); err != nil {
		return err
	}
	return startDetachedFarmVerb(location, lymdirs.FarmJoinLogName, "pair")
}

// startFarmInBackground starts `lym gate farm start` detached when cfg names an SSH destination and a start is due.
// It starts nothing while peer, the call's chosen peer, is barred.
// A chosen peer that serves as its own user leaves cfg with no SSH destination, so nothing starts for it either.
// A start is due while the listener is live with no farm, neither draining nor expecting a lost farm to dial again,
// and no gate call started the server within the start retry span.
// It touches the start stamp first, so the gate calls of the next retry span start none.
// The start's output goes to the start log in the hub's farm directory, emptied first once it passes farmStartLogCap.
// When a start is due inside a tent, it refuses, since the start would end with the tent's session.
func startFarmInBackground(location *lymcwd.Location, cfg gateslot.Config, peer farmcore.PeerChoice) error {
	if cfg.Farm.SSH == "" || peer.Bar != farmcore.PeerChosen {
		return nil
	}
	paths := farmPaths(location)
	record, live, err := readListener(paths)
	if err != nil {
		return err
	}
	record = record.For(peer.Name)
	stamp := farmStartStamp(paths)
	now := time.Now()
	due := farmcore.StartDue(farmcore.StartFacts{
		// A held farm that names no peer takes no run until a start hands it its name.
		Live: live, FarmConnected: len(record.Farms) > 0 && record.Farms[0].Peer != "", Draining: record.Draining, Redialing: record.Redialing(now),
		SinceLastStart: now.Sub(lastFarmStart(paths)),
	})
	if !due {
		return nil
	}
	if err := hubgeom.RefuseHubDaemonInTent("farm start", farmStartFromHost); err != nil {
		return err
	}
	if err := touchStamp(stamp, now); err != nil {
		return err
	}
	return startDetachedFarmVerb(location, lymdirs.FarmStartLogName, "start")
}
