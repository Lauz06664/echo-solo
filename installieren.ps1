# Bringt echo-solo auf den Echo Dot 2 (USB-Kabel). Rückgängig: entfernen.ps1
$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot
. .\adb.ps1
$tmp = Join-Path $env:TEMP ('echo-solo-' + [guid]::NewGuid().ToString('N'))
try {
    foreach ($f in 'echo-solo', 'echo-solo-pc.exe') {
        if (-not (Test-Path ".\fertig\$f")) { throw "fertig\$f fehlt. Nimm das fertige Paket (ZIP) von der Projektseite oder starte bauen.ps1." }
    }
    Assert-Echo
    Write-Host 'Echo gefunden.' -ForegroundColor Green
    $sec = Read-Host 'OpenRouter-Schlüssel einfügen und Enter drücken (er bleibt unsichtbar)' -AsSecureString
    $key = (New-Object Net.NetworkCredential('', $sec)).Password.Trim()
    if (-not $key) { throw 'Kein Schlüssel eingegeben.' }

    Write-Host "`nPasswort für die Einstellungsseite des Echo:"
    Write-Host '  Enter = ich erzeuge eines    eigenes eintippen = mindestens 8 Zeichen    ohne = kein Passwort'
    $pass = (Read-Host 'Passwort').Trim()
    if (-not $pass) { $pass = New-Password }
    elseif ($pass -eq 'ohne') { $pass = 'ohne'; Write-Host 'Ohne Passwort kann jeder in deinem Netz die Modelle ändern, auch auf teure.' -ForegroundColor Yellow }
    elseif ($pass.Length -lt 8) { throw 'Das Passwort ist zu kurz (mindestens 8 Zeichen).' }

    New-Item -ItemType Directory $tmp | Out-Null
    $text = @(Get-Content .\einstellungen.txt -Encoding UTF8 | Where-Object { $_ -notmatch '^\s*(SCHLUESSEL|PASSWORT)\s*=' }) + "SCHLUESSEL=$key" + "PASSWORT=$pass"
    [IO.File]::WriteAllText("$tmp\config", (($text -join "`n") + "`n"), (New-Object Text.UTF8Encoding $false))
    Remove-Variable key, text

    Write-Host "`nIch probiere den Schlüssel zuerst hier am PC aus (kostet unter 1 Cent) ..."
    & .\fertig\echo-solo-pc.exe -pruefen -config "$tmp\config"
    if ($LASTEXITCODE -ne 0) { throw 'Die Probe hat nicht geklappt. Am Echo wurde nichts geändert.' }

    Write-Host "`nIch kopiere das Programm auf den Echo ..."
    Invoke-Adb shell 'rm -rf /data/local/echo-solo/neu; mkdir -p /data/local/echo-solo/neu && chmod 700 /data/local/echo-solo/neu'
    Invoke-Adb push .\fertig\echo-solo .\echo\start.sh "$tmp\config" /data/local/echo-solo/neu/ | Out-Null
    Invoke-EchoScript .\echo\einrichten.sh
    $ip = "$(& $adb shell getprop dhcp.wlan0.ipaddress)".Trim()
    if ($ip -notmatch '^\d+(\.\d+){3}$') { $ip = 'ADRESSE-DES-ECHO' }
    Invoke-Adb reboot
    Write-Host "`nFertig! Der Echo startet gerade neu, das dauert ein bis zwei Minuten." -ForegroundColor Green
    Write-Host "Modelle und Stimme änderst du danach im Browser: http://${ip}:28790"
    if ($pass -ne 'ohne') { Write-Host "Passwort dafür: $pass    (als Benutzername geht irgendetwas, zum Beispiel echo)" }
}
catch { Write-Host "`nAbgebrochen: $($_.Exception.Message)" -ForegroundColor Red; exit 1 }
finally { if (Test-Path $tmp) { Remove-Item -Recurse -Force $tmp } }
