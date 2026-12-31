# Gemeinsames von installieren.ps1 und entfernen.ps1
# adb von winget, sonst eines aus dem Pfad
$adb = "$env:LOCALAPPDATA\Microsoft\WinGet\Packages\Google.PlatformTools_Microsoft.Winget.Source_8wekyb3d8bbwe\platform-tools\adb.exe"
if (-not (Test-Path $adb)) { $adb = (Get-Command adb -ErrorAction SilentlyContinue).Source }
if (-not $adb) { Write-Host 'adb fehlt. Installiere es mit: winget install Google.PlatformTools' -ForegroundColor Red; exit 1 }

function Assert-Echo {
    $said = $null
    for ($end = (Get-Date).AddMinutes(3); ; Start-Sleep 2) {
        $found = @(& $adb devices | Select-String "`tdevice$")
        if ($found.Count -eq 1) { break }
        if ($found.Count -gt 1) { throw 'Es sind mehrere Geräte verbunden. Bitte nur den Echo angesteckt lassen.' }
        if ((Get-Date) -gt $end) { throw 'Drei Minuten gewartet, aber der PC findet den Echo nicht.' }
        $broken = Get-PnpDevice -PresentOnly -InstanceId 'USB\VID_0000*' -ErrorAction SilentlyContinue
        $say = if ($broken) { 'Am USB steckt etwas, das Windows nicht erkennt. Zieh das Kabel am PC und am Echo ab und nimm einen anderen USB-Anschluss am PC.' }
               else { 'Ich warte auf den Echo. Nach dem Anstecken braucht er ein bis zwei Minuten zum Starten.' }
        if ($say -ne $said) { Write-Host $say -ForegroundColor Yellow; $said = $say }
    }
    if ("$(& $adb shell getprop ro.product.device)".Trim() -ne 'biscuit_puffin') { throw 'Das angesteckte Gerät ist kein Echo Dot 2.' }
    if ("$(& $adb shell id)" -notmatch 'uid=0') { throw 'Keine Root-Rechte auf dem Echo.' }
}

# zehn Zeichen, ohne leicht verwechselbare
function New-Password {
    $abc = 'abcdefghjkmnpqrstuvwxyz23456789'
    $b = New-Object byte[] 10
    $r = [Security.Cryptography.RandomNumberGenerator]::Create(); $r.GetBytes($b); $r.Dispose()
    -join ($b | ForEach-Object { $abc[$_ % $abc.Length] })
}

function Invoke-Adb {
    & $adb @args
    if ($LASTEXITCODE -ne 0) { throw "adb $($args[0]) ist fehlgeschlagen." }
}

function Invoke-EchoScript([string]$file) {
    Invoke-Adb push $file /data/local/tmp/echo-solo.sh | Out-Null
    $out = & $adb shell 'sh /data/local/tmp/echo-solo.sh; rm -f /data/local/tmp/echo-solo.sh'
    if ("$out" -notmatch 'FERTIG') { throw "Auf dem Echo: $out" }
}
