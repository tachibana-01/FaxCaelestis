param([Parameter(Mandatory=$true)][string]$Target)
$ErrorActionPreference='Stop'
$vswhere = Join-Path ${env:ProgramFiles(x86)} 'Microsoft Visual Studio/Installer/vswhere.exe'
$vs = & $vswhere -latest -products '*' -requires Microsoft.VisualStudio.Component.VC.Tools.x86.x64 -property installationPath
if (!$vs) { throw 'Install Visual Studio Build Tools with Desktop development with C++.' }
$tools = Join-Path $vs 'VC/Tools/MSVC'
$vc = (Get-ChildItem -LiteralPath $tools -Directory | Sort-Object {[version]$_.Name} -Descending | Select-Object -First 1).FullName
$kits = (Get-ItemProperty 'HKLM:\SOFTWARE\Microsoft\Windows Kits\Installed Roots').KitsRoot10
$sdk = Get-ChildItem -LiteralPath (Join-Path $kits 'Include') -Directory |
    Where-Object { Test-Path (Join-Path $kits "bin/$($_.Name)/x64/makeappx.exe") } |
    Sort-Object {[version]$_.Name} -Descending | Select-Object -First 1 -ExpandProperty Name
if (!$sdk) { throw 'Install the Windows SDK including MakeAppx.' }
$work = Join-Path (Split-Path -Parent $PSScriptRoot) '.work/explorer-command'
$identity = (New-Item -ItemType Directory -Path (Join-Path $work ([guid]::NewGuid().ToString('N'))) -Force).FullName
$dll = Join-Path $Target 'FaxCaelestis.Explorer.dll'
$include = @('shared','um','winrt','ucrt') | ForEach-Object { "/I$kits/Include/$sdk/$_" }
foreach ($binary in @($dll, "$identity/ExplorerLauncher.exe")) {
    $mode = if ($binary -eq $dll) { '/LD' } else { '/DEXPLORER_LAUNCHER' }
    & "$vc/bin/Hostx64/x64/cl.exe" /nologo $mode /MT /O2 /EHsc /utf-8 /std:c++17 /DUNICODE /D_UNICODE /permissive- /W4 /wd4324 "/I$vc/include" @include `
        "/Fo$work/" "$PSScriptRoot/ExplorerCommand.cpp" /link "/OUT:$binary" "/IMPLIB:$work/Explorer.lib" `
        "/LIBPATH:$vc/lib/x64" "/LIBPATH:$kits/Lib/$sdk/um/x64" "/LIBPATH:$kits/Lib/$sdk/ucrt/x64" ole32.lib shlwapi.lib advapi32.lib runtimeobject.lib
    if ($LASTEXITCODE) { throw 'Explorer shell extension compilation failed.' }
}
Copy-Item -LiteralPath $dll -Destination $identity -Force
Copy-Item -LiteralPath "$PSScriptRoot/Explorer.appxmanifest" -Destination "$identity/AppxManifest.xml" -Force
Add-Type -AssemblyName System.Drawing
$icon = [Drawing.Icon]::new("$PSScriptRoot/ui/icon-windows.ico", 256, 256)
$bitmap = $icon.ToBitmap()
try { $bitmap.Save("$identity/Mark.png", [Drawing.Imaging.ImageFormat]::Png) }
finally { $bitmap.Dispose(); $icon.Dispose() }
& "$kits/bin/$sdk/x64/makeappx.exe" pack /o /d $identity /p "$Target/FaxCaelestis.Explorer.msix" | Select-Object -Last 3
if ($LASTEXITCODE) { throw 'Explorer identity package creation failed.' }
$digest = (Get-FileHash -LiteralPath "$Target/FaxCaelestis.Explorer.msix" -Algorithm SHA256).Hash
Set-Content -LiteralPath "$work/Explorer.sha256" -Value $digest -Encoding ascii -NoNewline
