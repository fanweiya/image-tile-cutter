param([switch]$Upload, [switch]$ForRelease)

$ErrorActionPreference = 'Stop'
Set-Location -LiteralPath $PSScriptRoot
$config = Get-Content -LiteralPath 'mygo.json' -Encoding UTF8 -Raw | ConvertFrom-Json
$app = $config.name
$version = $config.version
$exe = "$app.exe"
$stem = $app.ToLowerInvariant()
$prefix = ([Uri]$config.updates.url).Segments[-1]
$target = Join-Path $PSScriptRoot 'build\windows-amd64'
$work = Join-Path $PSScriptRoot '.verification\tmp'
New-Item -ItemType Directory -Path $work -Force | Out-Null
foreach ($variable in 'TEMP','TMP','TMPDIR','GOTMPDIR') {
    [Environment]::SetEnvironmentVariable($variable, $work, 'Process')
}

# 发布机只下载并核验标签对应的签名产物，不重新编译。
if ($Upload) {
    if ($ForRelease) { throw '请分别执行构建和发布' }
    $publisher = 'C:\workspace\fanweiya相关\publish_mygo_r2.py'
    if (-not (Test-Path -LiteralPath $publisher -PathType Leaf)) { throw '缺少 R2 发布器' }
    $inbox = Join-Path $PSScriptRoot ('.verification\release-' + [guid]::NewGuid())
    & gh release download "v$version" --repo "fanweiya/$($prefix -replace '-v2$', '')" --dir $inbox
    if ($LASTEXITCODE) { throw '下载签名发布包失败' }
    & python $publisher --prefix $prefix --directory $inbox --version $version --public-key $config.updates.publicKey
    if ($LASTEXITCODE) { throw 'R2 发布失败' }
    New-Item -ItemType Directory -Force -Path $target | Out-Null
    Get-ChildItem -LiteralPath $inbox -File | Copy-Item -Destination $target -Force
    return
}

if ($env:MYGO_UPDATER_PRIVATE_KEY -or $config.updates.privateKey) {
    throw '构建阶段不接收私钥。发布时由独立的标签签名任务读取 GitHub Secret。'
}
if ($config.updates.deltas -ne 0 -or $version -notmatch '^\d+\.\d+\.\d+$') { throw '更新配置无效' }
if (-not $env:GITHUB_ACTIONS) { $env:Path = "C:\Program Files\Go\bin;$HOME\go\bin;$env:Path" }
Get-Command mygo.exe -CommandType Application -ErrorAction Stop | Out-Null
$options = @('build')
if ($app -in 'CellMaskViewer','ImageTileCutter') { $options += '-skip-installer' }

# MyGo 根据版本配置生成 PE 资源，构建时临时移开旧的资源文件。
$saved = @{}
try {
    foreach ($name in 'rsrc.syso','version.syso') {
        if (Test-Path -LiteralPath $name -PathType Leaf) {
            $file = Join-Path $work ([guid]::NewGuid().ToString() + '.syso')
            Move-Item -LiteralPath $name -Destination $file
            $saved[$name] = $file
        }
    }
    & mygo.exe @options
    if ($LASTEXITCODE) { throw 'MyGo 构建失败' }
} finally {
    foreach ($name in $saved.Keys) { Move-Item -LiteralPath $saved[$name] -Destination $name }
}
$built = Join-Path $target $exe
$info = [System.Diagnostics.FileVersionInfo]::GetVersionInfo($built)
if ($info.FileVersion -cne $version -or $info.ProductVersion -cne $version) { throw 'EXE 版本资源不匹配' }
if (-not $ForRelease) { Copy-Item -LiteralPath $built -Destination (Join-Path $PSScriptRoot $exe) -Force }
if ($app -eq 'NvidiaDriverTool') {
    Compress-Archive -LiteralPath $built -DestinationPath "$target\$stem-$version-windows-amd64-portable.zip" -Force
    Compress-Archive -LiteralPath $built,'README.md','README.zh-CN.md','LICENSE' -DestinationPath "$target\$app-win64.zip" -Force
}
if (-not $ForRelease) { return }

# 这四个应用的 MyGo 安装清单只包含主程序。新增资源时必须同步调整打包规则。
if ((Get-Content -LiteralPath "$target\.mygo-files" -Raw).Trim() -cne $exe) { throw '安装文件清单与预期不符' }
$archive = "$stem-$version-windows-amd64.tar.gz"
& tar.exe -czf "$target\$archive" -C $target $exe '.mygo-files'
if ($LASTEXITCODE) { throw '创建完整更新包失败' }
$files = @($archive, $exe)
if ($options -notcontains '-skip-installer') { $files += @("$stem-setup-$version-amd64.exe",'install.ps1') }
if ($app -eq 'NvidiaDriverTool') { $files += @("$stem-$version-windows-amd64-portable.zip","$app-win64.zip") }
$out = Join-Path $PSScriptRoot '.verification\unsigned'
if (Test-Path -LiteralPath $out) { throw '请在干净的工作目录生成发布产物' }
New-Item -ItemType Directory -Path $out | Out-Null
foreach ($name in $files) { Copy-Item -LiteralPath (Join-Path $target $name) -Destination $out }
$notes = [System.Collections.Generic.List[string]]::new()
$reading = $false
foreach ($line in Get-Content -LiteralPath 'CHANGELOG.md' -Encoding UTF8) {
    if ($line.StartsWith('## ')) {
        if ($reading) { break }
        $reading = $line.Trim() -ceq "## $version"
    } elseif ($reading) { $notes.Add($line) }
}
if (-not ($notes -join '').Trim()) { throw '更新日志缺少当前版本' }
$meta = @{version=$version; notes=($notes -join [char]10).Trim(); url="$($config.updates.url)/$archive"; publicKey=$config.updates.publicKey}
[IO.File]::WriteAllText("$out\package.json.meta", ($meta | ConvertTo-Json), [Text.UTF8Encoding]::new($false))
