param([switch]$Upload)

$ErrorActionPreference = 'Stop'
Set-Location -LiteralPath $PSScriptRoot
Get-Command mygo -CommandType Application -ErrorAction Stop | Out-Null
$temporaryDirectory = Join-Path $PSScriptRoot '.verification\tmp'
New-Item -ItemType Directory -Path $temporaryDirectory -Force | Out-Null
foreach ($name in 'TEMP', 'TMP', 'TMPDIR', 'GOTMPDIR') {
    [Environment]::SetEnvironmentVariable($name, $temporaryDirectory, 'Process')
}
$configuration = Get-Content -LiteralPath 'mygo.json' -Raw | ConvertFrom-Json
if ([string]::IsNullOrWhiteSpace($env:MYGO_UPDATER_PRIVATE_KEY)) {
    $signingKey = Join-Path $env:APPDATA 'mygo\update-keys\mygo-update.key'
    if (Test-Path -LiteralPath $signingKey -PathType Leaf) {
        $env:MYGO_UPDATER_PRIVATE_KEY = (Get-Content -LiteralPath $signingKey -Raw).Trim()
    }
}
if ([string]::IsNullOrWhiteSpace($env:MYGO_UPDATER_PRIVATE_KEY)) { throw '缺少更新签名私钥' }
$publisher = 'C:\workspace\fanweiya相关\publish_mygo_r2.py'
if ($Upload) {
    if (-not (Test-Path -LiteralPath $publisher -PathType Leaf)) {
        throw '统一 R2 发布器不存在'
    }
    $python = (Get-Command python -ErrorAction Stop).Source
    & $python -c 'import boto3, cryptography, packaging'
    if ($LASTEXITCODE -ne 0) {
        throw '统一 R2 发布器依赖检查失败'
    }
    foreach ($name in 'AWS_ACCESS_KEY_ID', 'AWS_SECRET_ACCESS_KEY') {
        if ([string]::IsNullOrWhiteSpace([Environment]::GetEnvironmentVariable($name, 'Process'))) {
            throw ('缺少发布环境变量：' + $name)
        }
    }
}
if (@(Get-Process -Name ImageTileCutter -ErrorAction SilentlyContinue).Count -ne 0) {
    throw '请关闭 ImageTileCutter 后执行构建'
}
$legacyResource = Join-Path $PSScriptRoot 'rsrc.syso'
$savedResource = $null
if (Test-Path -LiteralPath $legacyResource -PathType Leaf) {
    $savedResource = Join-Path $temporaryDirectory ('rsrc-' + [guid]::NewGuid().ToString() + '.syso')
    Move-Item -LiteralPath $legacyResource -Destination $savedResource
}
try {
    & mygo build -skip-installer
    if ($LASTEXITCODE -ne 0) { throw 'Windows 程序构建失败' }
} finally {
    if ($savedResource) { Move-Item -LiteralPath $savedResource -Destination $legacyResource }
}
$executable = Join-Path $PSScriptRoot 'build\windows-amd64\ImageTileCutter.exe'
$version = [System.Diagnostics.FileVersionInfo]::GetVersionInfo($executable)
if ($version.FileVersion -ne $configuration.version -or $version.ProductVersion -ne $configuration.version) {
    throw ('程序版本资源与发布版本不一致：' + $version.FileVersion + ' / ' + $version.ProductVersion)
}
Copy-Item -LiteralPath $executable -Destination (Join-Path $PSScriptRoot 'ImageTileCutter.exe') -Force
if ($Upload) {
    & $python $publisher --prefix image-tile-cutter --directory (Join-Path $PSScriptRoot 'build\windows-amd64') --version $configuration.version --public-key $configuration.updates.publicKey
    if ($LASTEXITCODE -ne 0) {
        throw 'R2 发布失败'
    }
}
