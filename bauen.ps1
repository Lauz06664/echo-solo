# Baut die beiden Programme nach fertig\. Braucht Go (https://go.dev/dl). Mit -Paket entsteht daraus das ZIP für ein Release.
param([string]$Paket)
$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot
$old = @{}
'CGO_ENABLED', 'GOOS', 'GOARCH', 'GOARM' | ForEach-Object { $old[$_] = [Environment]::GetEnvironmentVariable($_) }
function Build([string]$os, [string]$arch, [string]$out) {
    $env:CGO_ENABLED = '0'; $env:GOOS = $os; $env:GOARCH = $arch; $env:GOARM = '7'
    & go build -trimpath -ldflags '-s -w' -o $out .
    if ($LASTEXITCODE -ne 0) { throw "$out ließ sich nicht bauen." }
    Write-Host "gebaut: $out"
}
try {
    if (-not (Get-Command go -ErrorAction SilentlyContinue)) { throw 'Go fehlt: https://go.dev/dl' }
    Build linux arm fertig\echo-solo
    Build windows amd64 fertig\echo-solo-pc.exe
    if ($Paket) {
        $zip = "echo-solo-$Paket.zip"
        $files = 'fertig', 'echo', 'bilder', 'installieren.ps1', 'entfernen.ps1', 'adb.ps1', 'einstellungen.txt', 'README.md', 'README.de.md', 'LICENSE', 'THIRD-PARTY.txt'
        for ($try = 1; ; $try++) {   # der Virenscanner hält frisch gebaute Dateien manchmal kurz fest
            try { Compress-Archive -Force -DestinationPath $zip -Path $files -ErrorAction Stop; break }
            catch { if ($try -ge 10) { throw }; Start-Sleep 2 }
        }
        Write-Host "Paket: $zip"
    }
}
catch { Write-Host $_.Exception.Message -ForegroundColor Red; exit 1 }
finally { foreach ($n in $old.Keys) { [Environment]::SetEnvironmentVariable($n, $old[$n]) } }
