param([ValidatePattern('^[a-zA-Z0-9_-]+$')][string]$OutputName='windows-x64',[switch]$Package)
$ErrorActionPreference = 'Stop'
$project = Split-Path -Parent $PSScriptRoot
$target = Join-Path (Join-Path $project 'build') $OutputName
$sdk = Join-Path $project '.work/webview2-sdk'
$archive = Join-Path $sdk 'webview2.zip'
$version = '1.0.4370.26'
$expected = '1C0DACAC84B70109B3FD42F90C53A0BA942ABC3A87590D7A4E0CCD86E4A06CF4'
$compiler = Join-Path $env:WINDIR 'Microsoft.NET/Framework64/v4.0.30319/csc.exe'
if (!(Test-Path -LiteralPath $compiler)) { throw 'Requires the Windows .NET Framework 4.x x64 compiler.' }
New-Item -ItemType Directory -Path $sdk,$target -Force | Out-Null
if (!(Test-Path -LiteralPath $archive)) {
    $url = "https://api.nuget.org/v3-flatcontainer/microsoft.web.webview2/$version/microsoft.web.webview2.$version.nupkg"
    $download = Join-Path $sdk 'webview2.download'
    Invoke-WebRequest -UseBasicParsing -Uri $url -OutFile $download
    if ((Get-FileHash -LiteralPath $download -Algorithm SHA256).Hash -ne $expected) { throw 'WebView2 SDK download hash mismatch.' }
    Move-Item -LiteralPath $download -Destination $archive -Force
}
if ((Get-FileHash -LiteralPath $archive -Algorithm SHA256).Hash -ne $expected) { throw 'WebView2 SDK hash mismatch.' }
Add-Type -AssemblyName System.IO.Compression.FileSystem
$sdkPackage = [IO.Compression.ZipFile]::OpenRead($archive)
try {
    $files = @{
        'lib/net462/Microsoft.Web.WebView2.Core.dll' = 'Microsoft.Web.WebView2.Core.dll'
        'lib/net462/Microsoft.Web.WebView2.WinForms.dll' = 'Microsoft.Web.WebView2.WinForms.dll'
        'runtimes/win-x64/native/WebView2Loader.dll' = 'WebView2Loader.dll'
        'LICENSE.txt' = 'WebView2-LICENSE.txt'
        'NOTICE.txt' = 'WebView2-NOTICE.txt'
    }
    foreach ($entry in $files.GetEnumerator()) {
        $item = $sdkPackage.GetEntry($entry.Key)
        if (!$item) { throw "Missing pinned SDK entry $($entry.Key)." }
        [IO.Compression.ZipFileExtensions]::ExtractToFile($item,(Join-Path $target $entry.Value),$true)
    }
} finally { $sdkPackage.Dispose() }
& (Join-Path $PSScriptRoot 'Build-Explorer.ps1') -Target $target
$arguments = @(
    '/nologo','/target:winexe','/platform:x64','/optimize+','/codepage:65001',
    '/reference:System.Windows.Forms.dll','/reference:System.Drawing.dll','/reference:System.Web.Extensions.dll','/reference:System.Xaml.dll',
    "/reference:$(Join-Path (Split-Path $compiler) 'WPF/PresentationCore.dll')",
    "/reference:$(Join-Path (Split-Path $compiler) 'WPF/WindowsBase.dll')",
    "/reference:$(Join-Path $target 'Microsoft.Web.WebView2.Core.dll')",
    "/reference:$(Join-Path $target 'Microsoft.Web.WebView2.WinForms.dll')",
    "/win32manifest:$(Join-Path $PSScriptRoot 'app.manifest')",
    "/win32icon:$(Join-Path $PSScriptRoot 'ui/icon-windows.ico')",
    "/resource:$(Join-Path $PSScriptRoot 'NativeBridge.js'),FaxCaelestis.NativeBridge.js",
    "/resource:$(Join-Path $project '.work/explorer-command/Explorer.sha256'),FaxCaelestis.Explorer.sha256",
    "/out:$(Join-Path $target 'FaxCaelestis.exe')",
    (Join-Path $PSScriptRoot 'ExplorerRegistration.cs'), (Join-Path $PSScriptRoot 'ExplorerMenu.cs')
)
& $compiler @arguments (Join-Path $PSScriptRoot 'Host.cs') (Join-Path $PSScriptRoot 'ProductEngine.cs') (Join-Path $PSScriptRoot 'ProductSettings.cs') (Join-Path $PSScriptRoot 'WindowPlacement.cs') (Join-Path $PSScriptRoot 'ResourceThumbnail.cs') (Join-Path $PSScriptRoot 'ShellFolderPicker.cs') (Join-Path $PSScriptRoot 'NativeClipboard.cs') (Join-Path $PSScriptRoot 'ClipboardCoordinator.cs') (Join-Path $PSScriptRoot 'VirtualFileDrop.cs') (Join-Path $PSScriptRoot 'ShellDragImage.cs')
if ($LASTEXITCODE -ne 0) { throw 'Desktop host compilation failed.' }
$ui = Join-Path $PSScriptRoot 'ui'
$go = Join-Path $project '.work/toolchain/go/bin/go.exe'
if (!(Test-Path -LiteralPath $go)) { $go = (Get-Command go -CommandType Application).Source }
$service = Join-Path $target 'FaxCaelestis.Service.exe'
Push-Location $project
try {
    & $go build -trimpath -ldflags '-s -w' -o $service ./cmd/fax-desktop
    if ($LASTEXITCODE) {throw 'Desktop service compilation failed.'}
    $goRoot = & $go env GOROOT
    $sysDir = & $go list -m -f '{{.Dir}}' golang.org/x/sys
} finally { Pop-Location }
Copy-Item -LiteralPath (Join-Path $goRoot 'LICENSE') -Destination (Join-Path $target 'Go-LICENSE.txt') -Force
Copy-Item -LiteralPath (Join-Path $sysDir 'LICENSE') -Destination (Join-Path $target 'Go-sys-LICENSE.txt') -Force
Copy-Item -LiteralPath (Join-Path $project 'LICENSE') -Destination (Join-Path $target 'LICENSE') -Force
$html = Get-Content -Raw -LiteralPath (Join-Path $ui 'index.html')
$assets = @('index.html','icon-windows.ico') + @([regex]::Matches($html,'(?:src|href)="([a-zA-Z0-9_.-]+)"') | ForEach-Object {$_.Groups[1].Value}) | Sort-Object -Unique
if ($assets -contains 'fixtures.js' -or $assets -contains 'shared.js') {throw 'The release entry still loads simulation data.'}
$deployed = (New-Item -ItemType Directory -Force (Join-Path $target 'ui')).FullName
foreach ($asset in $assets) {
    Copy-Item -LiteralPath (Join-Path $ui $asset) -Destination (Join-Path $deployed $asset) -Force
}
if ($Package) {
    $archivePath = Join-Path (Split-Path -Parent $target) 'FaxCaelestis-Windows-x64.zip'
    $tmpPath = "$archivePath.$([guid]::NewGuid().ToString('N')).tmp"
    $release = [IO.Compression.ZipFile]::Open($tmpPath,[IO.Compression.ZipArchiveMode]::Create)
    try {
        $entries = @($files.Values) + @('FaxCaelestis.exe','FaxCaelestis.Service.exe','FaxCaelestis.Explorer.dll','FaxCaelestis.Explorer.msix','LICENSE','Go-LICENSE.txt','Go-sys-LICENSE.txt') + @($assets | ForEach-Object {"ui/$_"})
        foreach ($entry in $entries) {
            [void][IO.Compression.ZipFileExtensions]::CreateEntryFromFile($release,(Join-Path $target $entry),$entry)
        }
    } finally { $release.Dispose() }
    Move-Item -LiteralPath $tmpPath -Destination $archivePath -Force
    Write-Output $archivePath
}
Write-Output (Join-Path $target 'FaxCaelestis.exe')
