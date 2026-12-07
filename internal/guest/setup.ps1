# First-logon provisioning for the Windows 11 ARM agent VM.
# Runs once, elevated, from the provisioning media (FirstLogonCommands).
# Idempotent: safe to re-run by hand. ASCII output only.
param([Parameter(Mandatory = $true)][string]$Media)

$ErrorActionPreference = 'Continue'
$ProgressPreference = 'SilentlyContinue'
$log = 'C:\Windows\Temp\box-setup.log'
function Say($text) { "[{0:HH:mm:ss}] {1}" -f (Get-Date), $text | Tee-Object -FilePath $log -Append }

Say "setup start, media=$Media"

# --- Drivers: virtio-net (NetKVM) and friends, in case offlineServicing missed them.
pnputil /add-driver "$Media\drivers\*.inf" /subdirs /install | Out-Null
Say 'drivers added'

# --- Power and noise: no hibernation (kills fast startup), no sleep.
powercfg /hibernate off
powercfg /change standby-timeout-ac 0
powercfg /change monitor-timeout-ac 0
reg add 'HKLM\SYSTEM\CurrentControlSet\Control\Session Manager\Power' /v HiberbootEnabled /t REG_DWORD /d 0 /f | Out-Null

# Background I/O that skews timing. Windows Update is paused by the
# documented policy only; its services are left alone.
foreach ($svc in 'SysMain', 'WSearch', 'DiagTrack', 'MapsBroker') {
	Stop-Service -Name $svc -Force -ErrorAction SilentlyContinue
	Set-Service -Name $svc -StartupType Disabled -ErrorAction SilentlyContinue
}
reg add 'HKLM\SOFTWARE\Policies\Microsoft\Windows\WindowsUpdate\AU' /v NoAutoUpdate /t REG_DWORD /d 1 /f | Out-Null
reg add 'HKLM\SOFTWARE\Policies\Microsoft\WindowsStore' /v AutoDownload /t REG_DWORD /d 2 /f | Out-Null
reg add 'HKLM\SOFTWARE\Policies\Microsoft\Windows\CloudContent' /v DisableWindowsConsumerFeatures /t REG_DWORD /d 1 /f | Out-Null
schtasks /Change /TN '\Microsoft\Windows\Defrag\ScheduledDefrag' /Disable 2>$null | Out-Null
# Edge preloads and keeps running in the background; on a 2.5 GB guest that
# competes with the agent's tools right after a restore.
reg add 'HKLM\SOFTWARE\Policies\Microsoft\Edge' /v StartupBoostEnabled /t REG_DWORD /d 0 /f | Out-Null
reg add 'HKLM\SOFTWARE\Policies\Microsoft\Edge' /v BackgroundModeEnabled /t REG_DWORD /d 0 /f | Out-Null
Say 'services trimmed'

# --- Defender stays on (real-time included). Exclude only the test
# workspace (C:\box), so scans do not skew timings. Nothing else is excluded:
# agents run untrusted code and Defender must keep seeing it.
# An earlier version also turned real-time scanning off and excluded all of
# C:\; Defender's AMSI flagged that script as malicious and blocked it.
Add-MpPreference -ExclusionPath 'C:\box' -ErrorAction SilentlyContinue
Say 'defender exclusions set (C:\box)'

# --- Developer Mode: symlinks without admin, and local .ps1 shims allowed the
# way Developer Mode's PowerShell toggle does it.
Set-ExecutionPolicy -Scope LocalMachine -ExecutionPolicy RemoteSigned -Force -ErrorAction SilentlyContinue
reg add 'HKLM\SOFTWARE\Microsoft\Windows\CurrentVersion\AppModelUnlock' /v AllowDevelopmentWithoutDevLicense /t REG_DWORD /d 1 /f | Out-Null
# Long paths ON: deep dependency trees and generated paths exceed 260
# chars, and agents hit that limit without it (a documented Windows edge case).
reg add 'HKLM\SYSTEM\CurrentControlSet\Control\FileSystem' /v LongPathsEnabled /t REG_DWORD /d 1 /f | Out-Null

# --- Toolchain from the verified installers on the media.
Say 'installing git'
Start-Process "$Media\installers\git.exe" -Wait -ArgumentList '/VERYSILENT', '/NORESTART', '/NOCANCEL', '/SP-', '/SUPPRESSMSGBOXES', '/o:PathOption=Cmd'
Say 'installing pwsh 7'
$pwshDir = 'C:\Program Files\PowerShell\7'
if (-not (Test-Path "$pwshDir\pwsh.exe")) { Expand-Archive -Path "$Media\installers\pwsh.zip" -DestinationPath $pwshDir -Force }
$machinePath = [Environment]::GetEnvironmentVariable('Path', 'Machine')
if ($machinePath -notlike "*$pwshDir*") { [Environment]::SetEnvironmentVariable('Path', "$machinePath;$pwshDir", 'Machine') }

# --- OpenSSH Server, key-only. The capability ships as a Feature on Demand.
Say 'installing OpenSSH Server'
$cap = Get-WindowsCapability -Online -Name 'OpenSSH.Server*' | Select-Object -First 1
if ($cap.State -eq 'NotPresent') { Add-WindowsCapability -Online -Name $cap.Name | Out-Null }
$cap = Get-WindowsCapability -Online -Name 'OpenSSH.Server*' | Select-Object -First 1
$reboots = 'C:\box\setup.reboots'
$rebootCount = if (Test-Path $reboots) { [int](Get-Content $reboots) } else { 0 }
if ($cap.State -ne 'Installed' -and $rebootCount -ge 2) { throw "OpenSSH Server still $($cap.State) after $rebootCount reboots" }
if ($cap.State -ne 'Installed') {
	Set-Content -Path $reboots -Value ($rebootCount + 1)
	# The Feature on Demand lands as InstallPending: the sshd service only
	# exists after a reboot. Resume this script at startup as SYSTEM.
	Say "OpenSSH Server is $($cap.State); rebooting to finish"
	$resume = New-ScheduledTaskAction -Execute 'powershell.exe' -Argument "-NoProfile -ExecutionPolicy Bypass -Command `"& '$PSCommandPath' -Media '$Media'`""
	Register-ScheduledTask -TaskName 'box-setup-resume' -Action $resume -Trigger (New-ScheduledTaskTrigger -AtStartup) -User 'SYSTEM' -RunLevel Highest -Force | Out-Null
	Restart-Computer -Force
	exit 0
}
Unregister-ScheduledTask -TaskName 'box-setup-resume' -Confirm:$false -ErrorAction SilentlyContinue
$sshDir = 'C:\ProgramData\ssh'
New-Item -ItemType Directory -Force -Path $sshDir | Out-Null
Start-Service sshd -ErrorAction SilentlyContinue  # generates host keys + default config
Stop-Service sshd -ErrorAction SilentlyContinue
@'
Port 22
ListenAddress 0.0.0.0
PasswordAuthentication no
KbdInteractiveAuthentication no
PubkeyAuthentication yes
PermitEmptyPasswords no
AllowUsers agent
AuthorizedKeysFile .ssh/authorized_keys
ClientAliveInterval 15
ClientAliveCountMax 4
UseDNS no
Subsystem sftp sftp-server.exe
Match Group administrators
       AuthorizedKeysFile __PROGRAMDATA__/ssh/administrators_authorized_keys
'@ | Set-Content -Encoding ascii "$sshDir\sshd_config"
Copy-Item "$Media\authorized_keys" "$sshDir\administrators_authorized_keys" -Force
icacls "$sshDir\administrators_authorized_keys" /inheritance:r /grant 'Administrators:F' /grant 'SYSTEM:F' | Out-Null
Set-Service sshd -StartupType Automatic
# Start sshd before the rest of the auto-start services.
sc.exe config sshd start= auto | Out-Null
sc.exe failure sshd reset= 0 actions= restart/1000 | Out-Null
# cmd, not PowerShell: sshd runs every SSH command through DefaultShell, and
# powershell.exe costs ~1.7 s to start in the guest; cmd.exe costs ~0.1 s.
# Measured: a trivial command over the shared connection took 2.0 s with
# PowerShell as DefaultShell and 0.1 s with cmd. Callers that need
# PowerShell start it by full path.
New-ItemProperty -Path 'HKLM:\SOFTWARE\OpenSSH' -Name DefaultShell -Value 'C:\Windows\System32\cmd.exe' -PropertyType String -Force | Out-Null
if (-not (Get-NetFirewallRule -Name 'box-sshd' -ErrorAction SilentlyContinue)) {
	New-NetFirewallRule -Name 'box-sshd' -DisplayName 'box sshd' -Direction Inbound -Protocol TCP -LocalPort 22 -Action Allow | Out-Null
}
Start-Service sshd
Say "sshd: $((Get-Service sshd).Status)"

# --- Desktop agent: SSH sessions cannot open windows on the logged-in
# desktop, so a logon task in the interactive session launches WT/conhost
# on request (see desktop-agent.ps1).
$agentDir = 'C:\box'
New-Item -ItemType Directory -Force -Path "$agentDir\launch", "$agentDir\runs" | Out-Null
icacls "$agentDir\launch" /inheritance:r /grant 'agent:(OI)(CI)F' /grant 'Administrators:(OI)(CI)F' /grant 'SYSTEM:(OI)(CI)F' | Out-Null
Copy-Item "$Media\desktop-agent.ps1" "$agentDir\desktop-agent.ps1" -Force
$action = New-ScheduledTaskAction -Execute 'powershell.exe' -Argument "-NoProfile -WindowStyle Hidden -ExecutionPolicy Bypass -File $agentDir\desktop-agent.ps1"
$trigger = New-ScheduledTaskTrigger -AtLogOn -User 'agent'
$principal = New-ScheduledTaskPrincipal -UserId 'agent' -LogonType Interactive -RunLevel Limited
$settings = New-ScheduledTaskSettingsSet -ExecutionTimeLimit ([TimeSpan]::Zero) -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries
Register-ScheduledTask -TaskName 'box-desktop-agent' -Action $action -Trigger $trigger -Principal $principal -Settings $settings -Force | Out-Null
if (-not (Get-ScheduledTask -TaskName 'box-desktop-agent' -ErrorAction SilentlyContinue)) {
	# The agent account may not exist yet under SetupComplete; leave
	# setup.done unwritten so the first-logon fallback runs this again.
	Say 'desktop agent not registered yet; will retry at first logon'
	exit 0
}

# --- Quiet desktop: no lock screen, no notifications.
reg add 'HKLM\SOFTWARE\Policies\Microsoft\Windows\Personalization' /v NoLockScreen /t REG_DWORD /d 1 /f | Out-Null
reg add 'HKCU\Software\Microsoft\Windows\CurrentVersion\PushNotifications' /v ToastEnabled /t REG_DWORD /d 0 /f | Out-Null

Say 'setup done'
New-Item -ItemType File -Force -Path 'C:\box\setup.done' | Out-Null
