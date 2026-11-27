# Compila huddle.exe y huddlew.exe en Windows (requiere Go). Uso: .\scripts\build-windows.ps1 0.4.0
param([string]$Version = "0.4.0-dev")
$ErrorActionPreference = "Stop"
Set-Location (Join-Path $PSScriptRoot "..")
$env:CGO_ENABLED = "0"
$ld = "-s -w -X main.version=$Version"
go test ./...
go build -trimpath -ldflags "$ld" -o huddle.exe ./cmd/huddle
go build -trimpath -ldflags "$ld -X main.silentBuild=true -H windowsgui" -o huddlew.exe ./cmd/huddle
Write-Host "Listo: huddle.exe y huddlew.exe. Para instalar: .\huddle.exe setup"
