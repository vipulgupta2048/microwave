# Run by the warm build (as agent, elevated over SSH) before the state is
# saved: nothing may pop up, update or steal focus during a test.
# Idempotent; each step is best effort and reports what failed.
$ErrorActionPreference = 'Continue'

function Set-Reg($path, $name, $value) {
	New-Item -Path $path -Force | Out-Null
	New-ItemProperty -Path $path -Name $name -Value $value -PropertyType DWord -Force | Out-Null
}

# Windows Update: policy off, services disabled and stopped, its scheduled
# tasks off (some are SYSTEM-owned and refuse; the policy still holds).
$wu = 'HKLM:\SOFTWARE\Policies\Microsoft\Windows\WindowsUpdate'
Set-Reg "$wu\AU" 'NoAutoUpdate' 1
Set-Reg $wu 'DisableWindowsUpdateAccess' 1
Set-Reg $wu 'SetDisableUXWUAccess' 1
Set-Reg 'HKLM:\SOFTWARE\Policies\Microsoft\Windows\DeliveryOptimization' 'DODownloadMode' 0
foreach ($service in 'wuauserv', 'UsoSvc', 'DoSvc') {
	Stop-Service -Name $service -Force -ErrorAction SilentlyContinue
	Set-Service -Name $service -StartupType Disabled -ErrorAction SilentlyContinue
}
Get-ScheduledTask -TaskPath '\Microsoft\Windows\WindowsUpdate\*', '\Microsoft\Windows\UpdateOrchestrator\*' -ErrorAction SilentlyContinue |
	Disable-ScheduledTask -ErrorAction SilentlyContinue | Out-Null

# Notifications, toasts, tips and suggestions: off.
Set-Reg 'HKLM:\SOFTWARE\Policies\Microsoft\Windows\Explorer' 'DisableNotificationCenter' 1
Set-Reg 'HKCU:\Software\Policies\Microsoft\Windows\Explorer' 'DisableNotificationCenter' 1
Set-Reg 'HKCU:\Software\Microsoft\Windows\CurrentVersion\PushNotifications' 'ToastEnabled' 0
Set-Reg 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Notifications\Settings' 'NOC_GLOBAL_SETTING_TOASTS_ENABLED' 0
Set-Reg 'HKLM:\SOFTWARE\Policies\Microsoft\Windows\CloudContent' 'DisableWindowsConsumerFeatures' 1
Set-Reg 'HKLM:\SOFTWARE\Policies\Microsoft\Windows\CloudContent' 'DisableSoftLanding' 1
$cdm = 'HKCU:\Software\Microsoft\Windows\CurrentVersion\ContentDeliveryManager'
foreach ($name in 'SoftLandingEnabled', 'SystemPaneSuggestionsEnabled', 'SubscribedContent-338389Enabled', 'SubscribedContent-310093Enabled', 'SubscribedContent-338388Enabled') {
	Set-Reg $cdm $name 0
}
# Defender keeps scanning; only its toasts are hidden.
Set-Reg 'HKLM:\SOFTWARE\Policies\Microsoft\Windows Defender Security Center\Notifications' 'DisableEnhancedNotifications' 1

# Edge: no startup boost or background mode (also in setup.ps1 for new bases).
Set-Reg 'HKLM:\SOFTWARE\Policies\Microsoft\Edge' 'StartupBoostEnabled' 0
Set-Reg 'HKLM:\SOFTWARE\Policies\Microsoft\Edge' 'BackgroundModeEnabled' 0
Set-Reg 'HKLM:\SOFTWARE\Policies\Microsoft\Edge' 'HideFirstRunExperience' 1
Stop-Process -Name msedge -Force -ErrorAction SilentlyContinue

# Taskbar widgets (weather badge) and Copilot: off, so screenshots are clean.
Set-Reg 'HKLM:\SOFTWARE\Policies\Microsoft\Dsh' 'AllowNewsAndInterests' 0
Set-Reg 'HKCU:\Software\Microsoft\Windows\CurrentVersion\Explorer\Advanced' 'TaskbarDa' 0
Set-Reg 'HKCU:\Software\Policies\Microsoft\Windows\WindowsCopilot' 'TurnOffWindowsCopilot' 1

# Restart the desktop agent so it (and every terminal it opens) starts from a
# clean session after the policy changes above.
# Stop the task, not just its process: a killed process can leave the task
# "Running", and Start-ScheduledTask then does nothing (agent gone for good).
Stop-ScheduledTask -TaskName 'box-desktop-agent' -ErrorAction SilentlyContinue
Get-CimInstance Win32_Process -Filter "Name='powershell.exe'" |
	Where-Object { $_.CommandLine -like '*desktop-agent.ps1*' } |
	ForEach-Object { Stop-Process -Id $_.ProcessId -Force -ErrorAction SilentlyContinue }
Start-ScheduledTask -TaskName 'box-desktop-agent' -ErrorAction SilentlyContinue

$state = foreach ($service in 'wuauserv', 'UsoSvc') { "$service=$((Get-Service $service).StartType)" }
"quiet: $($state -join ' ')"
exit 0
