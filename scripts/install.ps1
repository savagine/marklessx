# Installs the latest MarklessX release, or $env:VERSION, for the current user.
$ErrorActionPreference = 'Stop'
$arch = switch ($env:PROCESSOR_ARCHITECTURE) { 'ARM64' { 'arm64' } 'x86' { '386' } default { 'amd64' } }
$name = "marklessx_windows_$arch"
$base = 'https://github.com/savagine/marklessx/releases'
$url = if ($env:VERSION) { "$base/download/$env:VERSION" } else { "$base/latest/download" }
$dir = if ($env:BIN_DIR) { $env:BIN_DIR } else { Join-Path $env:LOCALAPPDATA 'Programs\marklessx' }
$tmp = Join-Path ([IO.Path]::GetTempPath()) ([Guid]::NewGuid())
New-Item -ItemType Directory $tmp | Out-Null
try {
  Invoke-WebRequest "$url/$name.zip" -OutFile "$tmp\$name.zip" -UseBasicParsing
  Invoke-WebRequest "$url/SHA256SUMS" -OutFile "$tmp\SHA256SUMS" -UseBasicParsing
  $line = Get-Content "$tmp\SHA256SUMS" | Where-Object { $_ -match "\s\*?$([regex]::Escape($name)).zip$" }
  $have = (Get-FileHash "$tmp\$name.zip" -Algorithm SHA256).Hash
  if (-not $line -or ($line -split '\s+')[0] -ne $have) { throw 'Checksum mismatch, nothing was installed.' }
  Expand-Archive "$tmp\$name.zip" $tmp
  New-Item -ItemType Directory -Force $dir | Out-Null
  Copy-Item "$tmp\$name\marklessx.exe" $dir -Force
} finally { Remove-Item -Recurse -Force $tmp }
$path = [Environment]::GetEnvironmentVariable('Path', 'User')
if (($path -split ';') -notcontains $dir) {
  [Environment]::SetEnvironmentVariable('Path', "$path;$dir", 'User')
  Write-Host "Added $dir to your PATH. Open a new terminal to use marklessx."
}
& "$dir\marklessx.exe" version
