# Nimmt echo-solo und den Schlüssel wieder vom Echo. echo-dot-assist und Home Assistant bleiben, wie sie sind.
$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot
. .\adb.ps1
try {
    Assert-Echo
    Invoke-EchoScript .\echo\entfernen.sh
    Invoke-Adb reboot
    Write-Host 'Entfernt. Der Echo startet gerade neu.' -ForegroundColor Green
}
catch { Write-Host "Abgebrochen: $($_.Exception.Message)" -ForegroundColor Red; exit 1 }
