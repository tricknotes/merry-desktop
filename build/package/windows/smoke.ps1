# Installs the app from dist/, starts it, waits until its window works, takes
# a screenshot and uninstalls it. For CI.
$ErrorActionPreference = 'Stop'
New-Item -ItemType Directory -Force smoke | Out-Null
$setup = Get-Item dist/*-setup.exe
Start-Process $setup.FullName -ArgumentList '/S' -Wait
$dir = "$env:LOCALAPPDATA\Programs\Merry Desktop"
$exe = Get-Item "$dir\merry-desktop.exe"
Write-Host "installed: $($exe.VersionInfo.ProductVersion)"
& "$dir\merry.exe" version
if ($LASTEXITCODE -ne 0) { throw 'merry.exe failed' }
# The runner has an English Windows (F-47).
$language = & "$dir\merry.exe" lang
Write-Host "language: $language"
if ($language -notmatch 'English') { throw 'not in the language of Windows' }

$process = Start-Process $exe.FullName -PassThru
$log = "$env:LOCALAPPDATA\merry-desktop\logs\app.log"
$ready = $false
foreach ($i in 1..60) {
  Start-Sleep 1
  if ($process.HasExited) { break }
  if ((Test-Path $log) -and (Select-String -Quiet 'window ready' $log)) { $ready = $true; break }
}
Start-Sleep 5
Add-Type -AssemblyName System.Windows.Forms, System.Drawing
$bounds = [System.Windows.Forms.Screen]::PrimaryScreen.Bounds
$image = New-Object System.Drawing.Bitmap $bounds.Width, $bounds.Height
[System.Drawing.Graphics]::FromImage($image).CopyFromScreen($bounds.Location, [System.Drawing.Point]::Empty, $bounds.Size)
$image.Save("$PWD\smoke\windows.png")
if (Test-Path $log) { Get-Content $log | Tee-Object smoke/app.log } else { Write-Host 'no log file' }
if (-not $ready) { throw 'the window did not get ready' }
if ($process.HasExited) { throw "the app ended with $($process.ExitCode)" }

Start-Process "$dir\uninstall.exe" -ArgumentList '/S' -Wait
foreach ($i in 1..20) { if (-not (Test-Path $dir)) { break }; Start-Sleep 1 }
if (Test-Path $dir) { throw 'files are left after the uninstall' }
Write-Host 'ok'
