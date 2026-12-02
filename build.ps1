$ErrorActionPreference = "Stop"
go mod tidy
New-Item -ItemType Directory -Force dist | Out-Null
go build -trimpath -ldflags="-s -w -H windowsgui" -o dist\dsh-launcher.exe .\cmd\dsh-launcher
Write-Host "Built dist\dsh-launcher.exe"
