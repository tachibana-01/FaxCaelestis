#requires -Version 7.0
param([string]$AndroidJar, [string]$BuildTools, [string]$Go, [string]$Ndk,
    [string]$SigningKey, [string]$SigningPasswordFile)
$ErrorActionPreference = 'Stop'
$repo = Split-Path -Parent $PSScriptRoot
$sdk = @($env:ANDROID_HOME, $env:ANDROID_SDK_ROOT, (Join-Path $env:LOCALAPPDATA 'Android/Sdk')) |
    Where-Object { $_ -and (Test-Path -LiteralPath (Join-Path $_ 'platforms/android-35/android.jar')) } |
    Select-Object -First 1
if ((!$AndroidJar -or !$BuildTools -or !$Ndk) -and !$sdk) {
    throw 'Set ANDROID_HOME to an SDK with Android Platform 35, Build Tools 35.0.0 and NDK 30.0.16248370.'
}
if (!$AndroidJar) { $AndroidJar = Join-Path $sdk 'platforms/android-35/android.jar' }
if (!$BuildTools) { $BuildTools = Join-Path $sdk 'build-tools/35.0.0' }
if (!$Ndk) { $Ndk = Join-Path $sdk 'ndk/30.0.16248370' }
$AndroidJar = (Resolve-Path -LiteralPath $AndroidJar).Path
$BuildTools = (Resolve-Path -LiteralPath $BuildTools).Path
$clang = (Resolve-Path -LiteralPath (Join-Path $Ndk 'toolchains/llvm/prebuilt/windows-x86_64/bin/clang.exe')).Path
if (!$Go) { $Go = (Get-Command go -CommandType Application).Source }
$releaseSigning = $SigningKey -or $SigningPasswordFile
if ($releaseSigning) {
    if (!$SigningKey -or !$SigningPasswordFile) { throw 'Supply both -SigningKey and -SigningPasswordFile.' }
    $SigningKey = (Resolve-Path -LiteralPath $SigningKey).Path
    $SigningPasswordFile = (Resolve-Path -LiteralPath $SigningPasswordFile).Path
}
$work = (New-Item -ItemType Directory -Force (Join-Path $repo '.work/android-product')).FullName
$out = (New-Item -ItemType Directory -Force (Join-Path $repo 'build')).FullName
$stage = (New-Item -ItemType Directory (Join-Path $work ([guid]::NewGuid().ToString('N')))).FullName
$classes = (New-Item -ItemType Directory (Join-Path $stage 'classes')).FullName
$dex = (New-Item -ItemType Directory (Join-Path $stage 'dex')).FullName
$drawables = (New-Item -ItemType Directory (Join-Path $stage 'res/drawable')).FullName

function Run([string]$program, [string[]]$arguments) {
    & $program @arguments
    if ($LASTEXITCODE -ne 0) { throw "$program exited with $LASTEXITCODE" }
}

$restore = @{}
foreach ($variable in @('GOOS','GOARCH','CC','CGO_ENABLED')) {
    $restore[$variable] = [Environment]::GetEnvironmentVariable($variable)
}
Push-Location -LiteralPath $repo
try {
    $env:GOOS = 'android'
    $env:CGO_ENABLED = '1'
    foreach ($abi in @('arm64-v8a','x86_64')) {
        $target = if ($abi -eq 'arm64-v8a') { 'aarch64-linux-android26' } else { 'x86_64-linux-android26' }
        $env:GOARCH = if ($abi -eq 'arm64-v8a') { 'arm64' } else { 'amd64' }
        $env:CC = '"' + $clang + '" --target=' + $target
        $lib = (New-Item -ItemType Directory -Force (Join-Path $stage "lib/$abi")).FullName
        Run $Go @('build','-trimpath','-buildmode=pie','-ldflags','-s -w','-o',(Join-Path $lib 'libfaxservice.so'),'./cmd/fax-desktop')
    }
} finally {
    Pop-Location
    foreach ($variable in $restore.Keys) {
        [Environment]::SetEnvironmentVariable($variable,$restore[$variable])
    }
}
$manifest = Join-Path $PSScriptRoot 'AndroidManifest.xml'

# The adaptive icon uses the approved Windows mark on white. The mask's cut is
# white on this surface, so its exact curve can be reused by VectorDrawable.
[xml]$logo = Get-Content -Raw -Encoding utf8 -LiteralPath (Join-Path $repo 'windows/ui/logo.svg')
$mark = $logo.svg.g
$silhouette = ($mark.path | ForEach-Object { $_.GetAttribute('d') }) -join ' '
$cut = $logo.svg.defs.mask.path
$vector = @"
<vector xmlns:android="http://schemas.android.com/apk/res/android" android:width="108dp" android:height="108dp" android:viewportWidth="200" android:viewportHeight="200">
    <group android:translateX="40" android:translateY="40">
        <path android:fillColor="$($mark.GetAttribute('fill'))" android:pathData="$silhouette" />
        <path android:strokeColor="#FFFFFF" android:strokeWidth="$($cut.GetAttribute('stroke-width'))" android:pathData="$($cut.GetAttribute('d'))" />
    </group>
</vector>
"@
$icon = Join-Path $drawables 'brand_foreground.xml'
Set-Content -LiteralPath $icon -Value $vector -Encoding utf8
Add-Type -AssemblyName System.Drawing
$winIcon=[Drawing.Icon]::new((Join-Path $repo 'windows/ui/icon.ico'),48,48)
$bitmap=$winIcon.ToBitmap()
$bitmap.Save((Join-Path $drawables 'notification_mark.png'),[Drawing.Imaging.ImageFormat]::Png)
$bitmap.Dispose()
$winIcon.Dispose()
Run "$BuildTools/aapt2.exe" @('compile', '--dir', "$PSScriptRoot/res", '-o', "$stage/styles.zip")
Run "$BuildTools/aapt2.exe" @('compile', '--dir', "$stage/res", '-o', "$stage/icon.zip")
Run "$BuildTools/aapt2.exe" @('link', '-I', $AndroidJar, '--manifest', $manifest,
    '-o', "$stage/base.apk", "$stage/styles.zip", "$stage/icon.zip")
$sources = (Get-ChildItem -LiteralPath "$PSScriptRoot/java" -Recurse -Filter '*.java').FullName
Run javac (@('-encoding','UTF-8','--release','8','-classpath',$AndroidJar,'-d',$classes) + $sources)
Run jar @('cf',"$stage/classes.jar",'-C',$classes,'.')
Run java @('-cp',"$BuildTools/lib/d8.jar",'com.android.tools.r8.D8','--min-api','26','--lib',$AndroidJar,'--output',$dex,"$stage/classes.jar")
Run jar @('uf',"$stage/base.apk",'-C',$dex,'.','-C',$PSScriptRoot,'assets')
$licenseDir = (New-Item -ItemType Directory -Force (Join-Path $stage 'assets/licenses')).FullName
Copy-Item -LiteralPath (Join-Path $repo 'LICENSE') -Destination (Join-Path $licenseDir 'FaxCaelestis-LICENSE.txt')
Run jar @('uf',"$stage/base.apk",'-C',$stage,'assets/licenses/FaxCaelestis-LICENSE.txt',
    '-C',$stage,'lib/arm64-v8a/libfaxservice.so','-C',$stage,'lib/x86_64/libfaxservice.so')
Run "$BuildTools/zipalign.exe" @('-f','4',"$stage/base.apk","$stage/aligned.apk")
if (!$releaseSigning) {
    $SigningKey = Join-Path $work 'local-signing.p12'
    $SigningPasswordFile = Join-Path $work 'local-signing.pass'
    $hasKey = Test-Path -LiteralPath $SigningKey
    $hasPassword = Test-Path -LiteralPath $SigningPasswordFile
    if ($hasKey -ne $hasPassword) { throw 'Restore the missing local signing file before building again.' }
    if (!$hasKey) {
        [IO.File]::WriteAllText($SigningPasswordFile, [Convert]::ToBase64String([Security.Cryptography.RandomNumberGenerator]::GetBytes(32)))
        Run keytool @('-genkeypair','-keystore',$SigningKey,'-storetype','PKCS12','-alias','faxcaelestis',
            '-storepass:file',$SigningPasswordFile,'-dname','CN=FaxCaelestis Local Build','-keyalg','RSA','-keysize','3072','-validity','10950')
    }
}
Run java @('-jar',"$BuildTools/lib/apksigner.jar",'sign','--ks',$SigningKey,'--ks-key-alias','faxcaelestis',
    '--ks-pass',"file:$SigningPasswordFile",'--v4-signing-enabled','false','--out',"$stage/signed.apk","$stage/aligned.apk")
Run java @('-jar',"$BuildTools/lib/apksigner.jar",'verify',"$stage/signed.apk")
$apk = if ($releaseSigning) { Join-Path $out 'FaxCaelestis-Android.apk' } else { Join-Path $out 'FaxCaelestis-Android-Local.apk' }
Move-Item -LiteralPath "$stage/signed.apk" -Destination $apk -Force
if ((Split-Path -Parent $stage) -eq $work -and (Split-Path -Leaf $stage) -match '^[0-9a-f]{32}$') {
    Remove-Item -LiteralPath $stage -Recurse -Force
}
Write-Output $apk
