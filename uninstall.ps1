# cr 一鍵移除（Windows PowerShell 5.1 / PowerShell 7）
# 移除執行檔、使用者 PATH 項目與 profile 中的 shell 整合；不會動到 ~/.claude 內的 session 資料
$ErrorActionPreference = 'Stop'

$InstallDir = Join-Path $env:LOCALAPPDATA 'cr'
$BlockStart = '# >>> cr shell integration >>>'
$BlockEnd = '# <<< cr shell integration <<<'

function Uninstall-Cr {
  if (Test-Path $InstallDir) {
    Remove-Item -Recurse -Force $InstallDir
    Write-Host "✓ 已移除安裝檔：$InstallDir"
  }
  Remove-Item -LiteralPath (Join-Path ([IO.Path]::GetTempPath()) 'cr-cwd') -ErrorAction SilentlyContinue

  $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
  $parts = @($userPath -split ';' | Where-Object { $_ })
  if ($parts -contains $InstallDir) {
    [Environment]::SetEnvironmentVariable('Path', (($parts | Where-Object { $_ -ne $InstallDir }) -join ';'), 'User')
    Write-Host "✓ 已從使用者 PATH 移除：$InstallDir"
  }

  $docs = [Environment]::GetFolderPath('MyDocuments')
  foreach ($profilePath in @((Join-Path $docs 'WindowsPowerShell\profile.ps1'), (Join-Path $docs 'PowerShell\profile.ps1'))) {
    if (-not (Test-Path $profilePath)) { continue }
    $lines = [IO.File]::ReadAllLines($profilePath)
    if ($lines -notcontains $BlockStart) { continue }
    if ($lines -notcontains $BlockEnd) {
      Write-Host "! $profilePath 的 shell 整合區塊缺少結尾標記，請手動移除" -ForegroundColor Yellow
      continue
    }
    $kept = New-Object System.Collections.Generic.List[string]
    $skip = $false
    foreach ($line in $lines) {
      if ($line -eq $BlockStart) { $skip = $true; continue }
      if ($line -eq $BlockEnd) { $skip = $false; continue }
      if (-not $skip) { $kept.Add($line) }
    }
    [IO.File]::WriteAllLines($profilePath, $kept)
    Write-Host "✓ 已移除 shell 整合：$profilePath"
  }
  Write-Host '✅ 已移除 cr；已開啟的 PowerShell 視窗需重開，才會清掉載入中的 cr 函式'
}

Uninstall-Cr
