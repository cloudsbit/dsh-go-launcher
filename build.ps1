$ErrorActionPreference = "Stop"
go mod tidy
New-Item -ItemType Directory -Force dist | Out-Null
go build -trimpath -ldflags="-s -w -H windowsgui" -o dist\dsh-launcher.exe .\cmd\dsh-launcher
try {
    Unblock-File -LiteralPath (Join-Path $PSScriptRoot 'dist\dsh-launcher.exe') -ErrorAction Stop
    Write-Host "Removed Mark-of-the-Web from dist\dsh-launcher.exe"
} catch {
    Write-Host "Note: could not unblock dist\dsh-launcher.exe automatically: $($_.Exception.Message)"
}
Write-Host "Built dist\dsh-launcher.exe"
