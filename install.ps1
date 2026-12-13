# Docket Agent Windows Installer
# Run as Administrator: .\install.ps1 -BinaryPath .\docket.exe -ConfigPath .\config.json

param(
    [string]$BinaryPath = ".\docket.exe",
    [string]$ConfigPath = ".\config.json"
)

$ErrorActionPreference = "Stop"

$InstallDir = "$env:ProgramFiles\Docket"
$DataDir = "$env:ProgramData\Docket"
$BinaryName = "docket.exe"

Write-Host "=== Docket Agent Windows Installer ===" -ForegroundColor Cyan

# Check for Administrator privileges
$isAdmin = ([Security.Principal.WindowsPrincipal] [Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)
if (-not $isAdmin) {
    Write-Host "Error: This script must be run as Administrator." -ForegroundColor Red
    Write-Host "Right-click PowerShell and select 'Run as Administrator', then run this script again." -ForegroundColor Yellow
    exit 1
}

# Validate binary exists
if (-not (Test-Path $BinaryPath)) {
    Write-Host "Error: Binary not found at $BinaryPath" -ForegroundColor Red
    Write-Host "Build first: make build-windows" -ForegroundColor Yellow
    exit 1
}

# Create directories
Write-Host "Creating installation directories..." -ForegroundColor Gray
New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
New-Item -ItemType Directory -Force -Path $DataDir | Out-Null

# Copy binary
Write-Host "Installing binary to $InstallDir\$BinaryName..." -ForegroundColor Gray
Copy-Item -Force $BinaryPath "$InstallDir\$BinaryName"

# Copy config
if (Test-Path $ConfigPath) {
    Write-Host "Installing config to $DataDir\config.json..." -ForegroundColor Gray
    Copy-Item -Force $ConfigPath "$DataDir\config.json"
} else {
    Write-Host "Warning: Config file not found at $ConfigPath. Skipping." -ForegroundColor Yellow
}

# Check for NSSM
$nssm = Get-Command nssm -ErrorAction SilentlyContinue
if (-not $nssm) {
    Write-Host "Warning: NSSM not found in PATH." -ForegroundColor Yellow
    Write-Host "Download NSSM from https://nssm.cc/download and add to PATH, or install the service manually." -ForegroundColor Yellow
    Write-Host ""
    Write-Host "Manual service install:" -ForegroundColor Gray
    Write-Host "  nssm install Docket `"$InstallDir\$BinaryName`" -config `"$DataDir\config.json`"" -ForegroundColor White
    Write-Host "  nssm start Docket" -ForegroundColor White
} else {
    # Stop and remove existing service if present
    $existingService = Get-Service -Name "Docket" -ErrorAction SilentlyContinue
    if ($existingService) {
        Write-Host "Stopping existing Docket service..." -ForegroundColor Gray
        nssm stop Docket 2>$null
        nssm remove Docket confirm 2>$null
    }

    # Install service
    Write-Host "Installing Docket as a Windows service..." -ForegroundColor Gray
    nssm install Docket "$InstallDir\$BinaryName" -config "$DataDir\config.json"
    nssm set Docket AppDirectory "$InstallDir"
    nssm set Docket AppStdout "$DataDir\stdout.log"
    nssm set Docket AppStderr "$DataDir\stderr.log"
    nssm set Docket Start SERVICE_AUTO_START
    # Restart on crash, and on boot (Start above). NSSM defaults to Restart, but
    # be explicit: Docket sits in the print path.
    nssm set Docket AppExit Default Restart
    nssm set Docket AppRestartDelay 5000

    Write-Host "Starting Docket service..." -ForegroundColor Gray
    nssm start Docket
}

# Firewall rule for Web GUI
Write-Host "Adding firewall rule for Docket GUI (port 3000)..." -ForegroundColor Gray
$existingRule = Get-NetFirewallRule -DisplayName "Docket GUI" -ErrorAction SilentlyContinue
if (-not $existingRule) {
    New-NetFirewallRule -DisplayName "Docket GUI" -Direction Inbound -Protocol TCP -LocalPort 3000 -Action Allow | Out-Null
} else {
    Write-Host "Firewall rule already exists." -ForegroundColor Gray
}

Write-Host ""
Write-Host "Docket installed successfully." -ForegroundColor Green
Write-Host "  Install dir : $InstallDir" -ForegroundColor White
Write-Host "  Config dir  : $DataDir" -ForegroundColor White
Write-Host "  GUI         : http://localhost:3000" -ForegroundColor White
Write-Host ""
Write-Host "Opening the setup page..." -ForegroundColor Gray
Start-Process "http://localhost:3000/setup"
Write-Host "Service management:" -ForegroundColor Gray
Write-Host "  nssm status Docket     # Check service status" -ForegroundColor White
Write-Host "  nssm restart Docket    # Restart service" -ForegroundColor White
Write-Host "  nssm stop Docket       # Stop service" -ForegroundColor White