<p align="center"><img src="windows/ui/logo-windows.png" alt="FaxCaelestis logo" width="96"></p>

# FaxCaelestis

FaxCaelestis lets each device share a read-only **Resource Area** (RA). The person who needs a file can browse the source device and pull a copy when ready. The source keeps the original and controls who can read the shared area.

[Download from GitHub Releases](https://github.com/tachibana-01/FaxCaelestis/releases/latest)

Windows uses the native File Explorer folder picker when you add a folder or choose where to receive files. On Android, open **Settings → About FaxCaelestis** to view the installed version, visit the GitHub repository, or read open-source licenses offline.

| Platform | Install |
| --- | --- |
| **Windows x64** | Extract `FaxCaelestis-Windows-x64.zip` and run `FaxCaelestis.exe` from the extracted folder. Verified on Windows 11. Requires .NET Framework 4.8 and [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/#download-section). |
| **Android 8.0+** | Open `FaxCaelestis-Android.apk` and allow installation from your browser or file manager if prompted. The APK includes ARM64 and x86-64. Keep the system WebView up to date. |

## Getting started

1. Open FaxCaelestis on both devices and connect them to a network where they can reach each other. Use the same Wi-Fi, a wired LAN, or an Android-hosted Wi-Fi hotspot.
2. On the source device, open your local Resource Area and add a file or folder. Android uses the system file picker. To restrict access before sharing, open Access Permissions and set an access password or allowlist.
3. On the receiving device, open the source device, select the resources, and choose **Get**. If discovery fails, use the source device's address from Settings to connect manually.

You can share files, folders, and temporary text or images. Search across your own and accessible online Resource Areas by filename. The app supports batch downloads, transfer history, and resuming interrupted file downloads. Each device has a persistent identity and manages its own access policy, including password access, allowlists, and blocklists. A fresh install shares an empty area and uses FreePass until you change the policy.

## Windows clipboard and drag and drop

Select resources and press Ctrl+C or choose **Copy**. A single supported image can be pasted into another app. Paste files, folders, or a multi-item selection into File Explorer. For resources on another device, wait for FaxCaelestis to finish preparing the copy. Images that cannot be decoded can still be pasted as files.

Drag a file, folder, or multi-item selection from a Resource Area to File Explorer, the desktop, or a compatible app. For an uncached remote resource, release the mouse once. The receiving app requests the original file through Windows OLE, and FaxCaelestis fetches and verifies it as needed. The native drag image uses available thumbnails or file icons and provides multi-selection feedback. Drag and drop uses copy semantics.

Some third-party apps accept only local file paths and may reject remote virtual files. Use copy and paste or **Get** to download those resources directly.

## Android photos

In your local Resource Area, choose **Add → Choose photos** to register originals from your albums. **Add temporary photos** and the photo button in the composer use the same selection flow, with single and multiple selection. In the composer, review or remove photos before publishing. Depending on the device, Android can fall back to a gallery app or the system file picker.

## Android background sharing

Open **Settings → Ignore battery optimization (忽略电池优化)** to see whether Android has granted FaxCaelestis an exemption and open the relevant system setting. System and manufacturer power policies can still restrict background sharing, even when Android reports an exemption. [Android power management](https://developer.android.com/training/monitoring-device-state/doze-standby)

## Android-hosted hotspots

When Android hosts a Wi-Fi hotspot, a peer that joins the hotspot can discover the Android device automatically and transfer files directly over the local link. Open FaxCaelestis on both devices. Mobile data is optional while the hotspot stays active and permits local traffic.

Android-to-Android connectivity is improved on regular local networks and Android-hosted hotspots. Earlier hotspot validation covered Android ↔ Windows on physical devices and Android ↔ Android with two emulators.

## Current limits

- The release supports direct transfers over reachable IP links. Guest Wi-Fi isolation, VPN routing, or firewalls can prevent discovery or connection. Bluetooth and USB data-cable transfers are outside the supported release paths.
- On Windows, closing the device bar leaves the app in the tray. Temporary items are cleared when the device service exits.
- Android document providers can limit random reads and resume. For cloud documents with that limitation, save a local copy before sharing. Files in the app's private receive directory are removed on uninstall. Export files you want to keep.
- An Android update requires the same signing certificate and a compatible version code. The official APK reports version 1.4.3 (code 10) and uses the existing signing certificate, so it can update the previous official release in place and keep app data. Builds signed with a different key cannot replace it in place.

## Build from source

Build on Windows x64 with PowerShell 7 and Go 1.26.11 on `PATH`. The two clients use the same Go device service. Dependencies are pinned in `go.mod`, `go.sum`, and the platform build scripts.

### Windows

From the repository root, run:

```powershell
pwsh -NoProfile -File .\windows\Build.ps1 -Package
```

The script uses the Windows .NET Framework x64 compiler and downloads the pinned WebView2 SDK from NuGet. The portable ZIP is written to `build/FaxCaelestis-Windows-x64.zip`.

### Android

Install a JDK (17 or newer) with `java`, `javac`, `jar`, and `keytool` on `PATH`. In the [Android SDK Manager](https://developer.android.com/studio/intro/update#sdk-manager), install Android SDK Platform 35, Build Tools 35.0.0, and NDK 30.0.16248370. Set `ANDROID_HOME` to the SDK directory.

```powershell
pwsh -NoProfile -File .\android-ui\Build.ps1
```

This compiles the native engine and Java app, then signs `build/FaxCaelestis-Android-Local.apk` with a local key stored under the ignored `.work/` directory. To produce a distribution APK, pass `-SigningKey` and `-SigningPasswordFile` with paths to a PKCS#12 keystore (alias `faxcaelestis`) and its password file. Keep both files outside the checkout. For future Android updates, reuse the same key and increase `versionCode` in the manifest.

## 中文简介

FaxCaelestis 让每台设备管理自己的只读开放区。来源设备决定共享哪些文件和谁能读取，接收方自行浏览、搜索和获取副本。支持 Windows x64 与 Android 8.0 及以上版本。下载安装后，将设备接入可互访的局域网，在来源设备添加资源，再从另一台设备打开来源设备并获取。

## License

FaxCaelestis is licensed under the [MIT License](LICENSE). See [third-party notices](THIRD-PARTY-NOTICES.md) for redistributed dependencies.
