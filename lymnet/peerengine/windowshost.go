// windowshost.go renders the PowerShell scripts that stay on the Windows host of a WSL distribution.
// One turns a farm on and off, and the other serves a distribution that is no farm.
// Both hand the distribution the tailnet status and stand in for it on the local network.
// It also renders the commands that put them there.

package peerengine

import (
	"encoding/base64"
	"encoding/binary"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/Knatte18/lymnet/netdirs"
)

const (
	// FarmShortcutName is the shortcut on the operator's Windows desktop that turns a farm on and off.
	FarmShortcutName = "Farm on-off"
	// TailnetFeedTask is the scheduled task that hands a distribution that is no farm the tailnet status while it runs.
	TailnetFeedTask = "lym tailnet feed"
	// hostScriptDir is the directory of the host scripts under the Windows Program Files directory.
	// Only an administrator writes there, and both scripts run with an administrator's rights.
	hostScriptDir = "lym-farm"
	// farmHostScriptName is the file name of the script that turns a farm on and off.
	farmHostScriptName = "farm.ps1"
	// feedHostScriptName is the file name of the script TailnetFeedTask runs.
	feedHostScriptName = "feed.ps1"
	// HostScriptLog is the file the host scripts append their errors to, as a path under the Windows ProgramData directory.
	HostScriptLog = netdirs.FarmUserName + "\\farm.log"
	// sshRulePrefix opens the name of the firewall rule of the SSH port, which the port ends.
	// Farm machines hold rules of this name, by which the rule of an earlier port is found, so it never changes.
	sshRulePrefix = "lym farm logon"
	// farmWindowTitle is the title of the window that holds WSL up and shows the farm's state.
	// It differs from the title of every window an earlier build opened, so none of those passes for it.
	farmWindowTitle = "lym farm - keep open"
	// localNetworkRule is the name of the firewall rule that lets announcements of the local network in.
	localNetworkRule = "lym local network"
	// noSSHPort is the port word of a host that points no SSH port at its distribution.
	noSSHPort = "0"
	// addressWaitSeconds bounds each wait of a farm's start: for WSL's address and for the host's tailnet address.
	addressWaitSeconds = 30
	// gamingPollSeconds is the wait between two looks at the running programs and at the CPUs the farm has.
	gamingPollSeconds = 5
	// byteOrderMark has Windows PowerShell read a script file as UTF-8.
	byteOrderMark = "\ufeff"
)

// farmHostScript is the script that turns a farm on and off.
// With no argument it turns the farm on, or asks and turns it off when the farm window is open.
// With `on` it turns the farm on or points the ports of a running one anew, and never asks.
// With `feed` it hands WSL the tailnet status each minute for as long as the farm window is open.
// It then keeps the discovery port pointed too, and stands in for WSL on the local network.
// It also keeps gaming mode and holds the farm to its thread count.
// With `window` it runs the farm window's script in the console it was started in.
const farmHostScript = `param([ValidateSet('switch','on','feed','window')][string]$Mode='switch')
` + hostFunctions + localNetworkFunctions + farmFunctions + farmGamingFunctions + farmFeedMode + farmWindowMode + farmOffMode + farmOnMode

// feedHostScript is the script of a distribution that is no farm.
// It ends once the distribution is stopped, and after ten rounds a minute apart.
// Its socket on the local network so stays open between rounds, and a run that hangs is replaced before long.
// It exits 1 when a step failed, and logs a step's failure once until that step fails in another way.
const feedHostScript = hostFunctions + localNetworkFunctions + `function Write-NewFault($name,$fault){
$line=[string]$fault -replace '\s+',' '
$previous=@(Get-Content $log -ea 0)|?{$_.Contains(' '+$name+': ')}|select -Last 1
if(-not ($previous -and $previous.EndsWith(' '+$name+': '+$line))){Write-Fault $name $line}}
$failed=$false
for($round=1;;$round++){
$next=(Get-Date).AddMinutes(1)
if(-not (Test-Running)){break;}
try{Send-Status}catch{$failed=$true;Write-NewFault 'Hand WSL the tailnet status' $_}
try{Update-DiscoveryPort}catch{$failed=$true;Write-NewFault 'Point the discovery port at WSL' $_}
try{Update-LocalNetwork}catch{$failed=$true;Write-NewFault 'Stand in for WSL on the local network' $_}
if($round -ge 10){break;}
Start-Sleep ([Math]::Max(1,[int]($next-(Get-Date)).TotalSeconds))}
if($failed){exit 1}
`

// hostFunctions are the functions both host scripts hold.
// Write-Fault appends an error to the scripts' log with its time.
// Test-Running reads the list of running distributions, which starts none.
// Update-DiscoveryPort points the discovery port of a running distribution anew when its row is missing.
// Send-Status hands the status through cmd's own pipe, which leaves the bytes as they are.
const hostFunctions = `$ErrorActionPreference='Stop'
$env:WSL_UTF8='1'
$log=Join-Path $env:ProgramData '{log}'
function Write-Fault($name,$fault){
New-Item -ItemType Directory -Force -Path (Split-Path $log) -ea 0|Out-Null
Add-Content -Path $log -Value ((Get-Date -Format o)+' '+$name+': '+$fault) -ea 0}
function Test-Running{@(wsl.exe --list --running --quiet|%{$_.Replace([string][char]0,'').Trim()}) -contains '{distro}'}
function Get-Address{
$ip=([string](wsl.exe -d {distro} -u {user} -e hostname -I)) -split '\s+'|?{$_ -match '^\d{1,3}(\.\d{1,3}){3}$'}|select -First 1
if(-not $ip){throw 'WSL has no address'}
$ip}
function Get-TailnetAddress{
try{([string](&{$ErrorActionPreference='Continue';tailscale ip -4 2>$null})) -split '\s+'|?{$_ -match '^\d{1,3}(\.\d{1,3}){3}$'}|select -First 1}catch{''}}
function Set-DiscoveryPort($tail,$ip){
netsh interface portproxy delete v4tov4 listenport={disc} listenaddress=$tail|Out-Null
netsh interface portproxy add v4tov4 listenport={disc} listenaddress=$tail connectport={disc} connectaddress=$ip|Out-Null
if($LASTEXITCODE -ne 0){throw 'netsh did not point port {disc} at WSL'}
Get-NetFirewallRule -DisplayName 'lym farm discovery {disc}' -ea 0|Remove-NetFirewallRule
New-NetFirewallRule -DisplayName 'lym farm discovery {disc}' -Direction Inbound -Protocol TCP -LocalPort {disc} -LocalAddress $tail -Action Allow|Out-Null}
function Update-DiscoveryPort{
$tail=Get-TailnetAddress
if($tail -and (Test-Running)){
$ip=Get-Address
$row='^'+[regex]::Escape($tail)+'\s+{disc}\s+'+[regex]::Escape($ip)+'\s+{disc}\s*$'
if(-not (@(netsh interface portproxy show v4tov4) -match $row)){Set-DiscoveryPort $tail $ip}}}
function Send-Status{
if(-not (Get-Command tailscale -ea 0)){return}
if(-not (Test-Running)){return}
$feed=Start-Process cmd.exe -NoNewWindow -PassThru -ArgumentList '/d /c "tailscale status --json | wsl.exe -d {distro} -u {user} --exec "{lym}" farm {mode}"'
$null=$feed.Handle
if(-not $feed.WaitForExit(50000)){taskkill.exe /T /F /PID $feed.Id|Out-Null;throw 'the tailnet status was not handed over within 50 seconds'}
if($feed.ExitCode -ne 0){throw ('handing over the tailnet status failed with exit code '+$feed.ExitCode)}}
`

// localNetworkFunctions are the functions by which both host scripts stand in for WSL on the local network.
// Update-LocalNetwork hands a running distribution what the host heard since the last call.
// It then announces the packet the distribution answers with.
// The addresses are the private ones of the host, without that of the network WSL itself lies on.
// The socket is opened once and never closed, and a failed open is tried again at the next call.
// New-LocalNetworkSocket keeps it from the processes the script starts.
// One that inherited it would hold its port for as long as that process runs, also after the script has ended.
// Each call joins the group anew at each address, which follows a change of networks.
// The system keeps the packets that arrive between two calls.
// Receive-LocalNetwork takes what has arrived, and answers each question with the packet last announced, if any.
// It keeps a few other packets of each address and stays below the length Windows allows a command line.
// A receive fails when an earlier answer reached no one, which says nothing of the next packet.
// Read-LocalNetwork returns what was kept since its last call.
// Invoke-EachAddress fails only when its body failed at every address.
const localNetworkFunctions = `$lan=@{socket=$null;allowed=$false;packet=$null;heard=(New-Object 'Collections.Generic.HashSet[string]');counts=@{};size=0}
function Get-LocalAddresses{
Get-NetIPAddress -AddressFamily IPv4 -AddressState Preferred -ea 0|?{$_.InterfaceAlias -notlike 'vEthernet (WSL*' -and $_.IPAddress -match '^(10|192\.168|172\.(1[6-9]|2\d|3[01]))\.'}|%{$_.IPAddress}}
function Invoke-EachAddress($addresses,$body){
$fault=$null;$done=0
foreach($address in $addresses){try{& $body $address;$done++}catch{$fault=$_}}
if($fault -and -not $done){throw $fault}}
function Receive-LocalNetwork{
if(-not $lan.socket){return}
for($read=0;$read -lt 1000 -and $lan.socket.Available;$read++){
$from=New-Object Net.IPEndPoint([Net.IPAddress]::Any,0)
try{$packet=$lan.socket.Receive([ref]$from)}catch{continue;}
if($packet.Length -gt 512){continue;}
if([Text.Encoding]::UTF8.GetString($packet).Contains('"{lanask}"')){
if($lan.packet){try{$null=$lan.socket.Send($lan.packet,$lan.packet.Length,$from)}catch{}}
continue;}
$source=[string]$from.Address
$entry=$source+','+[Convert]::ToBase64String($packet)
if($lan.counts[$source] -ge 4 -or $lan.size+$entry.Length -gt 24000){continue;}
if($lan.heard.Add($entry)){$lan.counts[$source]++;$lan.size+=$entry.Length+1}}}
function Read-LocalNetwork{
Receive-LocalNetwork
$heard=@($lan.heard)
$lan.heard.Clear();$lan.counts=@{};$lan.size=0
$heard}
function New-LocalNetworkSocket{
# The compiler is a process that would inherit the socket, so the type is compiled before the bind.
if(-not ('LocalNetwork.Handles' -as [type])){Add-Type -Namespace LocalNetwork -Name Handles -MemberDefinition '[DllImport("kernel32.dll")] public static extern bool SetHandleInformation(IntPtr handle,uint mask,uint flags);'}
$socket=New-Object Net.Sockets.UdpClient({lanport})
if(-not [LocalNetwork.Handles]::SetHandleInformation($socket.Client.Handle,1,0)){$socket.Close();throw 'Windows did not keep the socket from the processes this script starts'}
$socket}
function Open-LocalNetwork($addresses){
if(-not $lan.allowed){
if(-not (Get-NetFirewallRule -DisplayName '{lanrule}' -ea 0)){New-NetFirewallRule -DisplayName '{lanrule}' -Direction Inbound -Protocol UDP -LocalPort {lanport} -RemoteAddress LocalSubnet -Action Allow|Out-Null}
$lan.allowed=$true}
if(-not $lan.socket){$lan.socket=New-LocalNetworkSocket}
Invoke-EachAddress $addresses {param($address)
$group=[Net.IPAddress]'{langroup}'
$member=New-Object Net.Sockets.MulticastOption($group,[Net.IPAddress]$address)
try{$lan.socket.Client.SetSocketOption([Net.Sockets.SocketOptionLevel]::IP,[Net.Sockets.SocketOptionName]::DropMembership,$member)}catch{}
$lan.socket.JoinMulticastGroup($group,[Net.IPAddress]$address)}}
function Send-LocalNetwork($addresses,$packet){
Invoke-EachAddress $addresses {param($address)
$sender=[Net.Sockets.UdpClient]::new([Net.IPEndPoint]::new([Net.IPAddress]$address,0))
try{
$sender.Client.SetSocketOption([Net.Sockets.SocketOptionLevel]::IP,[Net.Sockets.SocketOptionName]::MulticastInterface,[BitConverter]::ToInt32(([Net.IPAddress]$address).GetAddressBytes(),0))
$null=$sender.Send($packet,$packet.Length,'{langroup}',{lanport})}finally{$sender.Close()}}}
function Update-LocalNetwork{
if(-not (Test-Running)){$lan.packet=$null;return}
$addresses=@(Get-LocalAddresses)
if(-not $addresses.Count){throw 'this host has no private IPv4 address, so it is on no local network'}
try{$heard=@(Read-LocalNetwork)}finally{$lan.packet=$null;Open-LocalNetwork $addresses}
if(-not (Test-Running)){return}
$packet=wsl.exe -d {distro} -u {user} --exec '{lym}' farm {lanmode} {lansshport} $heard
if($LASTEXITCODE -ne 0){throw ('handing WSL the announcements failed with exit code '+$LASTEXITCODE)}
if($packet){
$lan.packet=[Convert]::FromBase64String($packet)
Send-LocalNetwork $addresses $lan.packet}}
`

// farmFunctions are the functions only the farm's script holds.
// Get-Window returns the farm window's process, and Stop-Feeder ends an earlier run of the feed mode.
// Wait-Address reads an address until there is one: right after a start of Windows, WSL and tailscale may have none yet.
const farmFunctions = `$global:failed=$false
function Invoke-Step($name,$body){
Write-Host $name
try{& $body}catch{$global:failed=$true;Write-Host ('Failed: '+$_);Write-Fault $name $_}}
function Wait-Address($source,$read){
$deadline=(Get-Date).AddSeconds({seconds})
while($true){
try{$address=&$read}catch{$address=''}
if($address){return $address}
if((Get-Date) -ge $deadline){throw ($source+' gave no IPv4 address within {seconds} seconds')}
Start-Sleep 2}}
function Get-Window{Get-CimInstance Win32_Process -Filter "Name='cmd.exe'"|?{$_.CommandLine -match '{window}'}}
function Stop-Feeder{Get-CimInstance Win32_Process -Filter "Name='powershell.exe'"|?{$_.ProcessId -ne $PID -and $_.CommandLine -match '{scriptfile}" feed'}|%{taskkill.exe /T /F /PID $_.ProcessId|Out-Null}}
`

// farmGamingFunctions are the functions by which the feed mode holds the farm to the CPUs the settings give it.
// Get-Playing returns the file name of a running program that is listed or lies under a listed folder, empty for none.
// It stays with the program it returned before for as long as that one runs.
// It also keeps the earliest start it has seen of the name it returns, for as long as it keeps returning that name.
// Read-Share reads the host's CPUs, with their cores and caches, and the ones the process that runs WSL has now.
// Send-Playing tells WSL the program, how long it has run and what Read-Share read, and returns the settings.
// Both cross as base64, which no quoting or code page changes.
// Update-Playing does so at each change and each minute, which keeps the report from running out.
// It also does so once the operator chose anew.
// A report that fails is tried again at the next minute.
// Start-Follower runs a process in WSL that writes a line at each such choice, and Wait-Round ends early on one.
// The follower ends once its input closes, and one that ended is started again at the next minute.
// Update-Preference sets the CPUs at a change only.
// Its first call with settings sets the preference even when they name no CPU.
// That clears one that an earlier run of the feed may have left.
// Update-Share reads the CPUs back and reports them once they changed.
// The C# class reads and sets the default CPU sets of a process, which no PowerShell command does.
// Update-LinuxCpus has the farm user's processes keep to as many CPUs in Linux as the preference names on Windows.
// Linux would otherwise spread them over every CPU it counts, and each would wait for its turn on the few.
// It tries a hold that failed again at the next minute.
// Its first call with settings clears a hold that an earlier run of the feed may have left, whatever they name.
// Set-LinuxCpus sets that hold as root until the distribution stops, and a count of 0 gives every CPU back.
const farmGamingFunctions = `$faults=@{}
$gaming=@{open=$true;settings=$null;program='';started=$null;told=$null;held=$null;linux=$null;tried=$null;share=$null;seen=$null;asked=$false;follower=$null;line=$null}
$cpuPreference=@'
using System;
using System.Collections.Generic;
using System.ComponentModel;
using System.Runtime.InteropServices;
public static class CpuPreference {
[DllImport("kernel32.dll",SetLastError=true)] static extern IntPtr OpenProcess(uint access,bool inherit,int id);
[DllImport("kernel32.dll",SetLastError=true)] static extern bool CloseHandle(IntPtr handle);
[DllImport("kernel32.dll",SetLastError=true)] static extern bool SetProcessDefaultCpuSets(IntPtr process,uint[] ids,uint count);
[DllImport("kernel32.dll",SetLastError=true)] static extern bool GetProcessDefaultCpuSets(IntPtr process,[Out] uint[] ids,uint count,out uint needed);
[DllImport("kernel32.dll",SetLastError=true)] static extern bool GetSystemCpuSetInformation(IntPtr info,uint length,out uint needed,IntPtr process,uint flags);
class Cpu { public int Number; public uint Id; public int Core; public int Cache; }
static List<Cpu> Cpus() {
uint needed; GetSystemCpuSetInformation(IntPtr.Zero,0,out needed,IntPtr.Zero,0);
IntPtr info=Marshal.AllocHGlobal((int)needed);
try {
if (!GetSystemCpuSetInformation(info,needed,out needed,IntPtr.Zero,0)) throw new Win32Exception();
var cpus=new List<Cpu>();
for (int at=0; at<needed; at+=Marshal.ReadInt32(info,at)) {
int group=Marshal.ReadInt16(info,at+12);
cpus.Add(new Cpu { Number=group*64+Marshal.ReadByte(info,at+14), Id=(uint)Marshal.ReadInt32(info,at+8), Core=group*256+Marshal.ReadByte(info,at+15), Cache=group*256+Marshal.ReadByte(info,at+16) });
}
return cpus;
} finally { Marshal.FreeHGlobal(info); }
}
public static string Machine() {
var parts=new List<string>();
foreach (var cpu in Cpus()) parts.Add(cpu.Number+":"+cpu.Core+":"+cpu.Cache);
return string.Join(",",parts);
}
public static int[] Get(int id) {
var known=Cpus(); var sets=new uint[known.Count]; uint count;
IntPtr process=OpenProcess(0x1000,false,id);
if (process==IntPtr.Zero) throw new Win32Exception();
try { if (!GetProcessDefaultCpuSets(process,sets,(uint)sets.Length,out count)) throw new Win32Exception(); }
finally { CloseHandle(process); }
var held=new List<int>();
foreach (var cpu in known) if (count==0 || Array.IndexOf(sets,cpu.Id,0,(int)count)>=0) held.Add(cpu.Number);
return held.ToArray();
}
public static void Set(int id,int[] cpus) {
var known=new Dictionary<int,uint>(); foreach (var cpu in Cpus()) known[cpu.Number]=cpu.Id;
var sets=new uint[cpus.Length];
for (int i=0; i<cpus.Length; i++) if (!known.TryGetValue(cpus[i],out sets[i])) throw new ArgumentException("this machine has no CPU "+cpus[i]);
IntPtr process=OpenProcess(0x2000,false,id);
if (process==IntPtr.Zero) throw new Win32Exception();
try { if (!SetProcessDefaultCpuSets(process,sets.Length==0 ? null : sets,(uint)sets.Length)) throw new Win32Exception(); }
finally { CloseHandle(process); }
}
}
'@
function Invoke-Logged($name,$body){
try{& $body;$faults[$name]=''}catch{if([string]$_ -ne $faults[$name]){$faults[$name]=[string]$_;Write-Fault $name $_}}}
function Get-Playing($programs){
if(-not $programs.Count){$gaming.started=$null;return ''}
$found='';$starts=@{}
foreach($process in Get-CimInstance Win32_Process -Property Name,ExecutablePath,CreationDate){
foreach($entry in $programs){
if($entry.Contains(':')){$listed=([string]$process.ExecutablePath).StartsWith($entry+'\',[StringComparison]::OrdinalIgnoreCase)}else{$listed=$process.Name -eq $entry}
if(-not $listed){continue;}
$name=[string]$process.Name
if(-not $found -or $name -eq $gaming.told){$found=$name}
if($process.CreationDate -and (-not $starts[$name] -or $process.CreationDate -lt $starts[$name])){$starts[$name]=$process.CreationDate}}}
$started=$starts[$found]
if($found -and $found -eq $gaming.program -and $gaming.started -and $gaming.started -lt $started){$started=$gaming.started}
$gaming.started=$started
$found}
function Add-Preference{if(-not ('CpuPreference' -as [type])){Add-Type -TypeDefinition $cpuPreference}}
function Read-Share{
$share=@{cpus='';held='';fault=''}
try{
Add-Preference
$share.cpus=[CpuPreference]::Machine()
$machines=@(Get-Process vmmemWSL -ea 0)
if(-not $machines.Count){throw 'the process vmmemWSL is not there'}
$share.held=@($machines|%{[CpuPreference]::Get($_.Id)}|sort -Unique) -join ','
}catch{$share.fault=[string]$_}
$share}
function Send-Playing($program){
$age=$null
if($program -and $gaming.started){$age=[long][Math]::Max(0,[Math]::Floor(([DateTime]::UtcNow-$gaming.started.ToUniversalTime()).TotalSeconds))}
$report=@{program=[string]$program;age=$age;cpus=$gaming.share.cpus;held=$gaming.share.held;fault=$gaming.share.fault}|ConvertTo-Json -Compress
$answer=wsl.exe -d {distro} -u {user} --exec '{lym}' farm {gamingmode} {reportflag} ([Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($report)))
if($LASTEXITCODE -ne 0){throw ('telling WSL of gaming mode failed with exit code '+$LASTEXITCODE)}
[Text.Encoding]::UTF8.GetString([Convert]::FromBase64String($answer))|ConvertFrom-Json}
function Update-Playing($minutely){
if($gaming.settings){$gaming.program=Get-Playing $gaming.settings.programs}
if($minutely -or $gaming.asked -or $gaming.program -ne $gaming.told){
$gaming.asked=$false
$gaming.told=$gaming.program
if(-not (Test-Running)){return}
$gaming.settings=Send-Playing $gaming.program}}
function Update-Share{
$gaming.share=Read-Share
$seen=$gaming.share.held+'|'+$gaming.share.fault
if($seen -eq $gaming.seen){return}
$gaming.seen=$seen
if(-not (Test-Running)){return}
$gaming.settings=Send-Playing $gaming.told}
function Start-Follower{
if($gaming.follower -or -not (Test-Running)){return}
$start=New-Object Diagnostics.ProcessStartInfo
$start.FileName='wsl.exe'
$start.Arguments='-d {distro} -u {user} --exec "{lym}" farm {followmode}'
$start.UseShellExecute=$false;$start.CreateNoWindow=$true
$start.RedirectStandardInput=$true;$start.RedirectStandardOutput=$true
$gaming.follower=[Diagnostics.Process]::Start($start)
$gaming.line=$gaming.follower.StandardOutput.ReadLineAsync()}
function Stop-Follower{
$follower=$gaming.follower
$gaming.follower=$null;$gaming.line=$null
if($follower){try{$follower.StandardInput.Close();if(-not $follower.WaitForExit(2000)){$follower.Kill()}}catch{}}}
function Wait-Round{
if(-not $gaming.line){Start-Sleep {poll};return}
$line=$null
try{
if(-not $gaming.line.Wait({poll}*1000)){return}
$line=$gaming.line.Result}catch{}
if($null -eq $line){Stop-Follower;Start-Sleep {poll};return}
$gaming.asked=$true
$gaming.line=$gaming.follower.StandardOutput.ReadLineAsync()}
function Set-Preference($cpus){
Add-Preference
$machines=@(Get-Process vmmemWSL -ea 0)
if($cpus.Count -and -not $machines.Count){throw 'the process vmmemWSL is not there'}
foreach($machine in $machines){[CpuPreference]::Set($machine.Id,[int[]]$cpus)}}
function Update-Preference{
if(-not $gaming.settings){return}
$cpus=@($gaming.settings.cpus)
$wanted=$cpus -join ','
if($wanted -ne $gaming.held){
Set-Preference $cpus
$gaming.held=$wanted}}
function Set-LinuxCpus($count){
if(-not (Test-Running)){return}
$allowed=if($count){'0-'+($count-1)}else{'$(cat {onlinecpus})'}
wsl.exe -d {distro} -u root -e sh -c ('systemctl set-property --runtime user-$(id -u {farmuser}).slice AllowedCPUs='+$allowed)
if($LASTEXITCODE -ne 0){throw ('setting the CPUs of the farm user in WSL failed with exit code '+$LASTEXITCODE)}}
function Update-LinuxCpus($minutely){
if(-not $gaming.settings){return}
$wanted=[string]$gaming.held
if($wanted -eq $gaming.linux -or ($wanted -eq $gaming.tried -and -not $minutely)){return}
$gaming.tried=$wanted
$count=@($wanted -split ','|?{$_}).Count
Set-LinuxCpus $count
$gaming.linux=$wanted}
`

// farmFeedMode does the work of the feed mode while the farm window is open.
// It looks at the running programs only while gaming mode lists any.
// The looks for the farm window and at the CPUs the farm has start no process, so they follow each short wait.
// So do the answers to the questions of the local network.
// It logs a step's failure once until that step fails in another way.
// It clears a CPU preference and a hold in Linux it set when it ends, since another window may still hold WSL up.
const farmFeedMode = `if($Mode -eq 'feed'){
$gaming.share=Read-Share
$due=[DateTime]::UtcNow
while($true){
Invoke-Logged 'Look for the farm window' {$gaming.open=[bool](Get-Window)}
if(-not $gaming.open){break;}
$minutely=[DateTime]::UtcNow -ge $due
if($minutely){
$due=[DateTime]::UtcNow.AddMinutes(1)
Invoke-Logged 'Feed the running farm' {try{Send-Status}finally{Update-DiscoveryPort}}
Invoke-Logged 'Stand in for WSL on the local network' {Update-LocalNetwork}
Invoke-Logged 'Follow the choices of the farm window' {Start-Follower}}
Invoke-Logged 'Answer on the local network' {Receive-LocalNetwork}
Invoke-Logged 'Tell WSL of gaming mode' {Update-Playing $minutely}
Invoke-Logged 'Set the CPUs the farm prefers' {Update-Preference}
Invoke-Logged 'Hold Linux to as many CPUs' {Update-LinuxCpus $minutely}
Invoke-Logged 'Tell WSL which CPUs the farm has' {Update-Share}
Wait-Round}
Stop-Follower
if($gaming.held){Invoke-Logged 'Give the farm every CPU back' {Set-Preference @()}}
if($gaming.linux){Invoke-Logged 'Give Linux every CPU back' {Set-LinuxCpus 0}}
exit 0}
`

// farmWindowMode runs the farm window's script, in a console whose QuickEdit is off.
// With QuickEdit on, a click starts a text selection, and Windows holds the console's output until that ends.
// The mode belongs to this console alone, so the operator's default stays.
// A failure to set it is logged, and the script runs all the same, since it holds WSL up.
// Of the console's mode flags, 0x40 is QuickEdit, and 0x80 has Windows heed that flag.
const farmWindowMode = `if($Mode -eq 'window'){
try{
Add-Type -Namespace FarmWindow -Name Console -MemberDefinition '[DllImport("kernel32.dll")] public static extern IntPtr GetStdHandle(int which);[DllImport("kernel32.dll")] public static extern bool GetConsoleMode(IntPtr console,out uint mode);[DllImport("kernel32.dll")] public static extern bool SetConsoleMode(IntPtr console,uint mode);'
$console=[FarmWindow.Console]::GetStdHandle(-10)
$flags=[uint32]0
if(-not [FarmWindow.Console]::GetConsoleMode($console,[ref]$flags)){throw 'Windows did not tell the mode of the console'}
if(-not [FarmWindow.Console]::SetConsoleMode($console,[uint32](($flags -bor 0xC0) -bxor 0x40))){throw 'Windows did not set the mode of the console'}
}catch{Write-Fault 'Turn QuickEdit off in the farm window' $_}
wsl.exe -d {distro} -u {user} -e sh '{windowscript}'
exit $LASTEXITCODE}
`

// farmOffMode turns off a farm whose window is open, once the operator agrees.
// It ends the feed first, which could otherwise start WSL again.
const farmOffMode = `if($Mode -eq 'switch' -and (Get-Window)){
if((Read-Host 'The farm is on. Turn it off and stop WSL? (y/n)') -ne 'y'){exit 0}
Stop-Feeder
wsl.exe --shutdown
if($LASTEXITCODE -ne 0){Read-Host 'WSL did not stop, and the farm gets no tailnet status now. Press Enter to close, and double-click the shortcut to try again'|Out-Null;exit 1}
exit 0}
`

// farmOnMode turns the farm on.
// Each step records its error, and the script exits 1 when a step failed.
// The farm window opens only once WSL has an address and the SSH port points at it,
// so a farm whose window is open can be reached over SSH, and a run after one that opened none tries the start again.
// A failure to point the discovery port does not hold the window back.
// The address read after the window opens holds the feed back until the distribution runs.
const farmOnMode = `Invoke-Step 'Read the WSL address' {$global:ip=Wait-Address 'WSL' {Get-Address}}
Invoke-Step 'Point the SSH port at WSL' {
if(-not $global:ip){throw 'no WSL address to point at'}
Get-NetFirewallRule -DisplayName '{rule} *' -ea 0|?{$_.DisplayName -ne '{rule} {port}'}|%{$stale=$_.DisplayName.Substring('{rule} '.Length);netsh interface portproxy delete v4tov4 listenport=$stale listenaddress=0.0.0.0|Out-Null;Remove-NetFirewallRule -Name $_.Name}
netsh interface portproxy delete v4tov4 listenport={port} listenaddress=0.0.0.0|Out-Null
netsh interface portproxy add v4tov4 listenport={port} listenaddress=0.0.0.0 connectport={port} connectaddress=$global:ip|Out-Null
if($LASTEXITCODE -ne 0){throw 'netsh did not point port {port} at WSL'}
if(-not (Get-NetFirewallRule -DisplayName '{rule} {port}' -ea 0)){New-NetFirewallRule -DisplayName '{rule} {port}' -Direction Inbound -Protocol TCP -LocalPort {port} -Action Allow|Out-Null}}
$ready=-not $global:failed
Invoke-Step 'Point the discovery port at WSL' {
if(-not (Get-Command tailscale -ea 0)){return}
if(-not $global:ip){throw 'no WSL address to point at'}
$tail=Wait-Address 'tailscale' {Get-TailnetAddress}
Set-DiscoveryPort $tail $global:ip}
if($ready){
Invoke-Step 'Open the farm window' {
if(-not (Get-Window)){Start-Process cmd.exe -ArgumentList ('/c title {window} & powershell.exe -NoProfile -ExecutionPolicy Bypass -File "'+$PSCommandPath+'" window')}
$null=Wait-Address 'WSL' {Get-Address}}
Invoke-Step 'Start handing WSL the tailnet status' {
Stop-Feeder
Start-Process powershell.exe -WindowStyle Hidden -ArgumentList ('-NoProfile -ExecutionPolicy Bypass -File "'+$PSCommandPath+'" feed')}}
if($global:failed){
if($Mode -eq 'switch'){Read-Host 'A step failed, see above. Press Enter to close'|Out-Null}
exit 1}
`

// writeHostScriptCommand is the PowerShell command that writes the host script to its file.
// The script comes in the variables lymscript1 to lymscript4.
const writeHostScriptCommand = `$ErrorActionPreference='Stop'
$dir=Join-Path $env:ProgramFiles '{hostdir}'
New-Item -ItemType Directory -Force -Path $dir|Out-Null
$script=Join-Path $dir '{scriptfile}'
[IO.File]::WriteAllBytes($script,[Convert]::FromBase64String($env:lymscript1+$env:lymscript2+$env:lymscript3+$env:lymscript4))
`

// farmInstallCommand writes the farm's host script and makes the desktop shortcut that runs it.
// Bit 0x20 of a shortcut file's byte 0x15 has Windows run it as administrator.
const farmInstallCommand = writeHostScriptCommand + `$link=Join-Path ([Environment]::GetFolderPath('Desktop')) '{shortcut}.lnk'
$shortcut=(New-Object -ComObject WScript.Shell).CreateShortcut($link)
$shortcut.TargetPath=Join-Path $PSHOME 'powershell.exe'
$shortcut.Arguments='-NoProfile -ExecutionPolicy Bypass -File "'+$script+'"'
$shortcut.Save()
$bytes=[IO.File]::ReadAllBytes($link)
$bytes[0x15]=$bytes[0x15] -bor 0x20
[IO.File]::WriteAllBytes($link,$bytes)
Write-Host 'Made the desktop shortcut {shortcut}, which turns the farm on and off'`

// feedInstallCommand writes the feed's host script, registers the task that runs it and starts the task once.
// The task runs in a console that shows no window, and with the rights netsh needs.
// Its time limit leaves room for the script's ten rounds, and a trigger while it runs starts no second one.
const feedInstallCommand = writeHostScriptCommand + `$user=[Security.Principal.WindowsIdentity]::GetCurrent().Name
$action=New-ScheduledTaskAction -Execute 'conhost.exe' -Argument ('--headless powershell.exe -NoProfile -NonInteractive -ExecutionPolicy Bypass -File "'+$script+'"')
$minutely=New-ScheduledTaskTrigger -Once -At (Get-Date) -RepetitionInterval (New-TimeSpan -Minutes 1)
$principal=New-ScheduledTaskPrincipal -UserId $user -LogonType Interactive -RunLevel Highest
$settings=New-ScheduledTaskSettingsSet -MultipleInstances IgnoreNew -ExecutionTimeLimit (New-TimeSpan -Minutes 15) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries
Register-ScheduledTask -TaskName '{feedtask}' -Action $action -Trigger $minutely -Principal $principal -Settings $settings -Force|Out-Null
Start-ScheduledTask -TaskName '{feedtask}'
Write-Host 'Registered the task {feedtask}, which hands WSL the tailnet status and the machines of the local network each minute while WSL runs'`

// hostScript is a rendered host script with the command that puts it in place.
type hostScript struct {
	// file is the script's file name.
	file string
	// content is the script as standard base64 of its UTF-8 bytes.
	content string
	// install is the command that puts it in place, as PowerShell's -EncodedCommand takes it.
	install string
}

// renderHostScript returns the host script of the machine: the farm's when steps.Farm says so, else the feed's.
func renderHostScript(dirs Dirs, steps RootSteps) hostScript {
	file, script, install, sshPort := feedHostScriptName, feedHostScript, feedInstallCommand, noSSHPort
	if steps.Farm {
		file, script, install, sshPort = farmHostScriptName, farmHostScript, farmInstallCommand, steps.Port
	}
	// A path stands in a single-quoted PowerShell string, where a quote is written twice.
	quoted := func(path string) string { return strings.ReplaceAll(path, "'", "''") }
	values := strings.NewReplacer(
		"{distro}", steps.Distro, "{user}", steps.User, "{port}", steps.Port, "{disc}", strconv.Itoa(netdirs.PeerDiscoveryPort),
		"{lym}", quoted(dirs.Lym), "{mode}", TailnetFeedMode,
		"{lanmode}", LocalNetworkMode, "{lansshport}", sshPort, "{lanrule}", localNetworkRule,
		"{langroup}", netdirs.PeerLocalGroup, "{lanport}", strconv.Itoa(netdirs.PeerLocalPort), "{lanask}", netdirs.PeerLocalQuestion,
		"{farmuser}", netdirs.FarmUserName, "{onlinecpus}", OnlineCPUsFile,
		"{gamingmode}", GamingMode, "{reportflag}", GamingReportFlag, "{followmode}", GamingFollowMode, "{poll}", strconv.Itoa(gamingPollSeconds), "{windowscript}", quoted(dirs.FarmWindowScriptPath()),
		"{window}", farmWindowTitle, "{rule}", sshRulePrefix, "{log}", HostScriptLog, "{seconds}", strconv.Itoa(addressWaitSeconds),
		"{hostdir}", hostScriptDir, "{scriptfile}", file, "{shortcut}", FarmShortcutName, "{feedtask}", TailnetFeedTask,
	)
	content := byteOrderMark + strings.ReplaceAll(values.Replace(script), "\n", "\r\n")
	return hostScript{
		file:    file,
		content: base64.StdEncoding.EncodeToString([]byte(content)),
		install: encodePowerShellCommand(values.Replace(install)),
	}
}

// encodePowerShellCommand returns command as PowerShell's -EncodedCommand takes it: the base64 of its UTF-16LE bytes.
// The encoding carries the command through the quoting of a batch line unchanged.
func encodePowerShellCommand(command string) string {
	units := utf16.Encode([]rune(command))
	encoded := make([]byte, 0, 2*len(units))
	for _, unit := range units {
		encoded = binary.LittleEndian.AppendUint16(encoded, unit)
	}
	return base64.StdEncoding.EncodeToString(encoded)
}
