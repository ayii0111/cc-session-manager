# cr 一鍵安裝（Windows PowerShell 5.1 / PowerShell 7）
#   從 repo 內執行（.\install.ps1）：以當前原始碼編譯後安裝（需要 Go）
#   透過 irm <url> | iex 執行：下載 GitHub Release 中的 Windows 執行檔後安裝
# 環境變數 CR_DOWNLOAD_URL：指定執行檔網址，並強制走下載模式
$ErrorActionPreference = 'Stop'

$ReleaseUrl = 'https://github.com/ayii0111/cc-session-manager/releases/latest/download'
$InstallDir = Join-Path $env:LOCALAPPDATA 'cr'
$ExePath = Join-Path $InstallDir 'cr.exe'
$BlockStart = '# >>> cr shell integration >>>'
$BlockEnd = '# <<< cr shell integration <<<'

# Both editions read their own profile: Windows PowerShell 5.1 and PowerShell 7.
function Get-CrProfiles {
  $docs = [Environment]::GetFolderPath('MyDocuments')
  @(
    (Join-Path $docs 'WindowsPowerShell\profile.ps1'),
    (Join-Path $docs 'PowerShell\profile.ps1')
  )
}

function Get-RepoDir {
  if ($env:CR_DOWNLOAD_URL -or -not $PSScriptRoot) { return $null }
  if ((Test-Path (Join-Path $PSScriptRoot 'go.mod')) -and (Test-Path (Join-Path $PSScriptRoot 'main.go'))) {
    return $PSScriptRoot
  }
  return $null
}

function Build-FromSource($repo, $out) {
  if (-not (Get-Command go -ErrorAction SilentlyContinue)) { throw '從原始碼安裝需要 Go（https://go.dev/dl/）' }
  $version = 'dev'
  if (Get-Command git -ErrorAction SilentlyContinue) {
    $v = git -C $repo describe --tags --match 'v*' --always --dirty 2>$null
    if ($LASTEXITCODE -eq 0 -and $v) { $version = $v }
  }
  Push-Location $repo
  try {
    go build -trimpath -ldflags "-s -w -X main.version=$version" -o $out .
    if ($LASTEXITCODE -ne 0) { throw '編譯失敗' }
  } finally {
    Pop-Location
  }
}

function Get-ReleaseFile($out) {
  $arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64') { 'arm64' } else { 'amd64' }
  $url = if ($env:CR_DOWNLOAD_URL) { $env:CR_DOWNLOAD_URL } else { "$ReleaseUrl/cr-windows-$arch.exe" }
  [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12
  Invoke-WebRequest -Uri $url -OutFile $out -UseBasicParsing
  if (-not (Test-Path $out) -or (Get-Item $out).Length -eq 0) { throw "下載執行檔失敗：$url" }
}

function Add-UserPath {
  $userPath = [Environment]::GetEnvironmentVariable('Path', 'User')
  $parts = @($userPath -split ';' | Where-Object { $_ })
  if ($parts -notcontains $InstallDir) {
    [Environment]::SetEnvironmentVariable('Path', (($parts + $InstallDir) -join ';'), 'User')
    Write-Host "✓ 已加入使用者 PATH：$InstallDir"
  }
}

function Install-ShellBlock {
  $block = @"
$BlockStart
function cr {
  `$crCwd = Join-Path ([IO.Path]::GetTempPath()) 'cr-cwd'
  Remove-Item -LiteralPath `$crCwd -ErrorAction SilentlyContinue
  & (Join-Path `$env:LOCALAPPDATA 'cr\cr.exe') @args
  if (Test-Path -LiteralPath `$crCwd) {
    `$dir = Get-Content -LiteralPath `$crCwd -Raw
    Remove-Item -LiteralPath `$crCwd -ErrorAction SilentlyContinue
    if (`$dir) { Set-Location -LiteralPath `$dir.Trim() }
  }
}
$BlockEnd
"@
  foreach ($profilePath in Get-CrProfiles) {
    if ((Test-Path $profilePath) -and (Select-String -LiteralPath $profilePath -SimpleMatch $BlockStart -Quiet)) {
      Write-Host "✓ shell 整合已存在：$profilePath"
      continue
    }
    New-Item -ItemType Directory -Force -Path (Split-Path $profilePath) | Out-Null
    $prefix = ''
    if ((Test-Path $profilePath) -and (Get-Item $profilePath).Length -gt 0) {
      $existing = [IO.File]::ReadAllText($profilePath)
      if (-not $existing.EndsWith("`n")) { $prefix = "`r`n" }
    }
    [IO.File]::AppendAllText($profilePath, $prefix + ($block -replace "`r?`n", "`r`n") + "`r`n")
    Write-Host "✓ 已寫入 shell 整合：$profilePath"
  }
  $policy = Get-ExecutionPolicy
  if ($policy -eq 'Restricted' -or $policy -eq 'AllSigned') {
    Write-Host "! 目前的執行原則是 $policy，PowerShell 不會載入 profile，離開 cr 後無法自動 cd" -ForegroundColor Yellow
    Write-Host '  可執行：Set-ExecutionPolicy -Scope CurrentUser RemoteSigned' -ForegroundColor Yellow
  }
}

function Install-Cr {
  New-Item -ItemType Directory -Force -Path $InstallDir | Out-Null
  $tmp = "$ExePath.tmp"
  try {
    $repo = Get-RepoDir
    if ($repo) {
      Write-Host '→ 從原始碼編譯'
      Build-FromSource $repo $tmp
    } else {
      Write-Host '→ 下載執行檔'
      Get-ReleaseFile $tmp
    }
    Move-Item -Force $tmp $ExePath
  } finally {
    Remove-Item -LiteralPath $tmp -ErrorAction SilentlyContinue
  }
  Write-Host "✓ 已安裝：$ExePath"

  Add-UserPath
  Install-ShellBlock

  if (-not (Get-Command claude -ErrorAction SilentlyContinue)) {
    Write-Host '! 找不到 claude 指令，接續或新開會話需要 Claude Code' -ForegroundColor Yellow
  }
  Write-Host '✅ 完成！開新的 PowerShell 視窗後執行 cr 即可使用'
}

# Everything runs from here, so a truncated `irm | iex` download can't half-execute.
Install-Cr
