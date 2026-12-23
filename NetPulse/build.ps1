<#
.SYNOPSIS
    Builds NetPulse standalone binaries for Windows PowerShell and Ubuntu Linux.
.EXAMPLE
    .\build.ps1
.EXAMPLE
    .\build.ps1 -IncludeArm64
#>
param(
    [switch]$IncludeArm64
)

$ErrorActionPreference = "Stop"
Set-Location $PSScriptRoot

New-Item -ItemType Directory -Force -Path "bin" | Out-Null

Write-Host "==> Using Go: $(go version)" -ForegroundColor Cyan
Write-Host "==> Running tests..." -ForegroundColor Cyan
go test -v ./...

$env:CGO_ENABLED = "0"

Write-Host "==> Building Windows (amd64) -> bin\netpulse.exe" -ForegroundColor Green
$env:GOOS = "windows"; $env:GOARCH = "amd64"
go build -trimpath -ldflags="-s -w" -o bin\netpulse.exe .

Write-Host "==> Building Ubuntu / Linux (amd64) -> bin\netpulse" -ForegroundColor Green
$env:GOOS = "linux"; $env:GOARCH = "amd64"
go build -trimpath -ldflags="-s -w" -o bin\netpulse .

if ($IncludeArm64) {
    Write-Host "==> Building Windows (arm64) -> bin\netpulse-windows-arm64.exe" -ForegroundColor Green
    $env:GOOS = "windows"; $env:GOARCH = "arm64"
    go build -trimpath -ldflags="-s -w" -o bin\netpulse-windows-arm64.exe .

    Write-Host "==> Building Linux (arm64) -> bin\netpulse-linux-arm64" -ForegroundColor Green
    $env:GOOS = "linux"; $env:GOARCH = "arm64"
    go build -trimpath -ldflags="-s -w" -o bin\netpulse-linux-arm64 .
}

Remove-Item Env:GOOS, Env:GOARCH, Env:CGO_ENABLED -ErrorAction SilentlyContinue

Write-Host "`nBuild complete!" -ForegroundColor Cyan
Get-ChildItem bin | Format-Table Name, Length, LastWriteTime
