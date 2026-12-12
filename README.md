<p align="center"><img src="windows/ui/logo-windows.png" alt="FaxCaelestis logo" width="96"></p>

# FaxCaelestis

FaxCaelestis lets each device share a read-only **Resource Area** (RA). The person who needs a file can browse the source device and pull a copy when ready. The source keeps the original and controls who can read the shared area.

[Download from GitHub Releases](https://github.com/tachibana-01/FaxCaelestis/releases/latest)

**New in [v1.6.0](https://github.com/tachibana-01/FaxCaelestis/releases/tag/v1.6.0)** — Add files directly from File Explorer or the Android share sheet. Resolve interrupted transfers in place, including Android saves that failed after the download finished.

| Platform | Install |
| --- | --- |
| **Windows x64** | Extract `FaxCaelestis-Windows-x64.zip` and run `FaxCaelestis.exe` from the extracted folder. Verified on Windows 11. Requires .NET Framework 4.8 and [Microsoft Edge WebView2 Runtime](https://developer.microsoft.com/microsoft-edge/webview2/#download-section). |
| **Android 8.0+** | Open `FaxCaelestis-Android.apk` and allow installation from your browser or file manager if prompted. The APK includes ARM64 and x86-64. Keep the system WebView up to date. |

## Getting started

1. Open FaxCaelestis on both devices and connect them to a network where they can reach each other. Use the same Wi-Fi, a wired LAN, or an Android-hosted Wi-Fi hotspot.
2. On the source device, open your local Resource Area and add a file or folder. Android uses the system file picker. To restrict access before sharing, open Access Permissions and set an access password or allowlist.
3. On the receiving device, open the source device, select the resources, and choose **Get**. If discovery fails, use the source device's address from Settings to connect manually.

You can share files, folders, and temporary text or images. Search across your own and accessible online Resource Areas by filename. The app supports batch downloads, transfer history, and resuming interrupted file downloads. Each device has a persistent identity and manages its own access policy, including password access, allowlists, and blocklists. A fresh install shares an empty area and uses FreePass until you change the policy.

## Add resources from other apps

**Windows.** Open **Settings → File Explorer** (设置 → 文件资源管理器). Both menu options are off on a fresh install. Right-click a file, folder, or mixed selection and choose **加入 FaxCaelestis 开放区**. This registers the original paths and starts the app in the tray if needed. Removing an entry keeps the original.

| Menu | What you need |
| --- | --- |
| Classic (经典菜单) | Included in the portable ZIP. No administrator rights required. On Windows 11 look under **Show more options** or press Shift+F10. |
| Windows 11 primary menu (一级菜单 · preview) | Optional x64 integration. Download [FaxCaelestis.Explorer.msix](https://github.com/tachibana-01/FaxCaelestis/releases/download/v1.6.0/FaxCaelestis.Explorer.msix) from the **same release** as the ZIP. Place it beside `FaxCaelestis.exe`, then choose the primary menu in Settings. The app checks that the file matches this build before asking for elevation. |

The preview uses an **unsigned** shell extension. [Microsoft describes unsigned installation as a testing feature](https://learn.microsoft.com/windows/msix/package/unsigned-package). Installation through Windows PowerShell requires administrator approval and installs the component system-wide. Each account chooses its own portable app path. Windows policy can block installation, and Explorer controls command placement. If the command appears under App extensions, check **Customize menu → App extensions** where available. If installation is blocked or you prefer to avoid elevation, use the classic menu. No certificate import or Developer Mode is required.

Use a local drive and keep the original EXE name. Turn the menu off before moving or deleting the portable folder. Turning it off removes the account binding. To remove the installed preview component, use **Windows Settings → Apps → Installed apps**. The classic option is available when the preview component is absent.

**Android.** Select text, a URL, photos, videos, or files in another app. Choose **Share → FaxCaelestis**, review the selection and tap **加入**. Shared items are temporary. Files use private storage until removed or until the device service stops. For persistent access to an original, add it inside the app. Both entry points respect the current access policy. Authorized peers choose what to download.

## Recovering a transfer

- Open the interrupted task to retry, verify a password, recreate a missing destination folder or keep both files after a name conflict. File retries check access and reuse valid data when possible. Folder retries fetch the current tree again.
- If Android finished receiving a file but could not save it to the selected folder, choose **Retry save**, **Save to another folder**, or **Keep in app**. These actions use the verified local copy even when the source is offline. Choosing another folder for this item leaves the default receive location unchanged.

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
- Android 1.6.0 (code 13) uses the existing signing certificate. Install over the previous official APK to keep the app's identity and data. Builds signed with a different key cannot replace it in place.

## Build from source

Build on Windows x64 with PowerShell 7 and Go 1.26.11 on `PATH`. The two clients use the same Go device service. Dependencies are pinned in `go.mod`, `go.sum`, and the platform build scripts.

### Windows

From the repository root, run:

```powershell
pwsh -NoProfile -File .\windows\Build.ps1 -Package
```

Install the Visual Studio **Desktop development with C++** tools and a Windows 11 SDK including MakeAppx. The script uses the Windows .NET Framework x64 compiler and downloads the pinned WebView2 SDK from NuGet. It writes the portable ZIP to `build/FaxCaelestis-Windows-x64.zip` and the optional companion to `build/windows-x64/FaxCaelestis.Explorer.msix`. Use the companion generated in the same build.

### Android

Install a JDK (17 or newer) with `java`, `javac`, `jar`, and `keytool` on `PATH`. In the [Android SDK Manager](https://developer.android.com/studio/intro/update#sdk-manager), install Android SDK Platform 35, Build Tools 35.0.0, and NDK 30.0.16248370. Set `ANDROID_HOME` to the SDK directory.

```powershell
pwsh -NoProfile -File .\android-ui\Build.ps1
```

This compiles the native engine and Java app, then signs `build/FaxCaelestis-Android-Local.apk` with a local key stored under the ignored `.work/` directory. To produce a distribution APK, pass `-SigningKey` and `-SigningPasswordFile` with paths to a PKCS#12 keystore (alias `faxcaelestis`) and its password file. Keep both files outside the checkout. For future Android updates, reuse the same key and increase `versionCode` in the manifest.

## 中文简介

FaxCaelestis 让每台设备管理自己的只读开放区。来源设备决定共享哪些文件和谁能读取，接收方自行浏览、搜索和获取副本。支持 Windows x64 与 Android 8.0 及以上版本。下载安装后，将设备接入可互访的局域网，在来源设备添加资源，再从另一台设备打开来源设备并获取。

### 从系统添加资源

- **Windows** 在「设置 → 文件资源管理器」开启右键菜单。经典菜单随便携包提供，无需管理员权限。Windows 11 下可从「显示更多选项」进入。右键单个或多个文件、文件夹，选择「加入 FaxCaelestis 开放区」，即使程序未运行也能登记原路径。
- **Windows 11 一级菜单（可选试用）** 将同版 Release 的 `FaxCaelestis.Explorer.msix` 放到主程序旁，再从应用设置启用。此扩展未签名，需管理员确认安装到整台电脑，按账户关联当前程序。系统策略可能阻止安装，菜单位置也由资源管理器决定。若归入「应用扩展」，可在支持的系统上通过「自定义菜单」调整。移动程序前先关闭菜单，卸载扩展请到 Windows「已安装的应用」。
- **Android** 从其他应用分享给 FaxCaelestis，确认后加入临时资源。服务停止时清除暂存副本。希望长期开放原件时，请在应用内登记。

### 传输中断

打开原任务，根据提示验证密码、重建目录或处理同名冲突。单文件重试会重新核对访问权限并尽量复用已有数据，文件夹会按来源当前内容重新获取。Android 若已收完但保存失败，可重试保存、另存到其他位置或仅保留在应用内，来源离线也能处理。

## License

FaxCaelestis is licensed under the [MIT License](LICENSE). See [third-party notices](THIRD-PARTY-NOTICES.md) for redistributed dependencies.
