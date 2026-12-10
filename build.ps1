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
& $env:ComSpec /d /c (Join-Path $PSScriptRoot 'build.bat')
if ($LASTEXITCODE -ne 0) {
    throw 'Windows 程序构建失败'
}
if ($Upload) {
    & $python $publisher --prefix image-tile-cutter --directory (Join-Path $PSScriptRoot 'build\windows-amd64') --version $configuration.version --public-key $configuration.updates.publicKey
    if ($LASTEXITCODE -ne 0) {
        throw 'R2 发布失败'
    }
}
