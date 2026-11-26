# Runs in the logged-in desktop session (logon scheduled task). SSH sessions
# live in a non-interactive window station and cannot open windows, so the
# host drops a request file here and this agent launches the real terminal:
#   C:\box\launch\<id>.json  {"host":"wt"|"conhost","command":"...","cwd":"..."}
#                             or {"type":"clipboard"} -> <id>.clip
# It answers with <id>.started containing the launched pid, or <id>.error.
# Only files written by the agent account are honoured (the dir is ACL'd
# by setup.ps1 to agent + Administrators).
$ErrorActionPreference = 'Stop'
$dir = 'C:\box\launch'
New-Item -ItemType Directory -Force -Path $dir | Out-Null

function Start-Request($file) {
	$request = Get-Content -Raw $file.FullName | ConvertFrom-Json
	$id = $file.BaseName
	# {"type":"clipboard"}: the desktop session's clipboard (SSH sessions
	# have their own, empty one), written UTF-8 to <id>.clip.
	if ($request.type -eq 'clipboard') {
		$text = Get-Clipboard -Raw
		if ($null -eq $text) { $text = '' }
		[IO.File]::WriteAllText("$dir\$id.clip", $text)
		Set-Content -Encoding ascii -Path "$dir\$id.started" -Value 0
		return
	}
	$cwd = if ($request.cwd) { $request.cwd } else { $env:USERPROFILE }
	if ($request.host -eq 'wt') {
		$process = Start-Process -PassThru -FilePath 'wt.exe' -ArgumentList @('-w', 'new', '-d', $cwd, 'cmd.exe', '/k', $request.command)
	} else {
		$process = Start-Process -PassThru -FilePath 'conhost.exe' -WorkingDirectory $cwd -ArgumentList @('cmd.exe', '/k', $request.command)
	}
	Set-Content -Encoding ascii -Path "$dir\$id.started" -Value $process.Id
}

while ($true) {
	foreach ($file in Get-ChildItem -Path $dir -Filter '*.json' -ErrorAction SilentlyContinue) {
		try { Start-Request $file }
		catch { Set-Content -Encoding ascii -Path "$dir\$($file.BaseName).error" -Value $_.Exception.Message }
		Remove-Item -Force $file.FullName
	}
	Start-Sleep -Milliseconds 250
}
