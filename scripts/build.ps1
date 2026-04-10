# PowerShell script to build backupsys.exe at project root
# The executable will be copied to C:\backupsys\bin during service installation
# Usage: .\build.ps1

$ErrorActionPreference = "Stop"

# Get the project root directory (where this script is located)
$ScriptDir = Split-Path -Parent $MyInvocation.MyCommand.Path
$ProjectRoot = $ScriptDir

# Change to project root directory
Push-Location $ProjectRoot
Write-Host "Building backupsys.exe..." -ForegroundColor Cyan
Write-Host "Project Root: $ProjectRoot" -ForegroundColor Gray

try {
    # Build the executable at project root (will be copied to C:\backupsys\bin during service install)
    Write-Host "`nCompiling Go application..." -ForegroundColor Yellow
    $exeName = "backupsys.exe"
    $outputPath = Join-Path $ProjectRoot $exeName
    
    # Build command
    $buildCmd = "go build -o `"$outputPath`" .\cmd\backup"
    Write-Host "Running: $buildCmd" -ForegroundColor Gray
    
    # Execute build
    Invoke-Expression $buildCmd
    
    if ($LASTEXITCODE -ne 0) {
        Write-Host "`n[ERROR] Build failed!" -ForegroundColor Red
        exit 1
    }

    # Verify the file was created
    if (Test-Path $outputPath) {
        $fileInfo = Get-Item $outputPath
        $fileSize = [math]::Round($fileInfo.Length / 1MB, 2)
        Write-Host ""
        Write-Host "[OK] Build successful!" -ForegroundColor Green
        Write-Host "  Executable: $outputPath" -ForegroundColor Cyan
        Write-Host "  Size: $fileSize MB" -ForegroundColor Gray
        Write-Host ""
        Write-Host "Note: When you run 'agent install', the executable will be" -ForegroundColor Yellow
        Write-Host "      copied to C:\backupsys\bin\backupsys.exe (from config BASE_PATH)" -ForegroundColor Yellow
        Write-Host ""
        Write-Host "You can now use:" -ForegroundColor Yellow
        Write-Host "  .\backupsys.exe agent install" -ForegroundColor White
        Write-Host "  .\backupsys.exe agent start" -ForegroundColor White
        Write-Host "  .\backupsys.exe agent status" -ForegroundColor White
    } else {
        Write-Host "`n[ERROR] Build completed but executable not found at: $outputPath" -ForegroundColor Red
        exit 1
    }
}
catch {
    Write-Host "`n[ERROR] Build error: $_" -ForegroundColor Red
    exit 1
}
finally {
    # Restore original directory
    Pop-Location
}

