using Microsoft.Win32;
using System;
using System.ComponentModel;
using System.Diagnostics;
using System.IO;
using System.Runtime.InteropServices;
using System.Security.Cryptography;

// Opt-in only. The menu package is self-contained; the user's portable EXE
// path is a per-account preference, not a system-wide executable location.
internal static class ExplorerMenu {
    const string Settings = @"Software\FaxCaelestis\Explorer";
    const string Family = "FaxCaelestis.Explorer_at6dhjtskd7aj";
    const string Clsid = "{AE81DA69-2420-45BA-B7F3-FC83065D4068}";
    const string Class = @"Software\Classes\CLSID\" + Clsid;
    const string Verb = @"Software\Classes\AllFilesystemObjects\shell\FaxCaelestis.Add";
    static readonly string Exe = typeof(ExplorerMenu).Assembly.Location;
    static readonly string Folder = Path.GetDirectoryName(Exe);
    static readonly object Gate = new object();

    [DllImport("kernel32.dll", CharSet=CharSet.Unicode, ExactSpelling=true)]
    static extern int GetPackagesByPackageFamily(string family, ref uint count, IntPtr names, ref uint length, IntPtr buffer);
    [DllImport("shell32.dll")]
    static extern void SHChangeNotify(uint eventId, uint flags, IntPtr item1, IntPtr item2);

    static bool HasPackage() {
        uint count=0, length=0;
        return GetPackagesByPackageFamily(Family, ref count, IntPtr.Zero, ref length, IntPtr.Zero)==122 && count>0;
    }
    static string Read(string key, string name) {
        using (var value = Registry.CurrentUser.OpenSubKey(key))
            return value == null ? null : value.GetValue(name) as string;
    }
    internal static object Status() {
        bool installed=HasPackage();
        string path=Read(Settings, "Application");
        bool classic=Read(Verb, "ExplorerCommandHandler")==Clsid;
        string mode=String.IsNullOrEmpty(path) ? "off" :
            !String.Equals(path,Exe,StringComparison.OrdinalIgnoreCase) ? "other" :
            installed ? "modern" : classic ? "classic" : "off";
        int build;
        using (var key=Registry.LocalMachine.OpenSubKey(@"SOFTWARE\Microsoft\Windows NT\CurrentVersion"))
            Int32.TryParse(key==null ? "" : key.GetValue("CurrentBuildNumber") as string, out build);
        return new { mode, installed, modern=build>=22000 };
    }
    static void InstallPackage() {
        string package = Path.Combine(Folder, "FaxCaelestis.Explorer.msix");
        if (!File.Exists(package)) throw new FileNotFoundException("请从同版 GitHub Release 下载可选的 FaxCaelestis.Explorer.msix，放到主程序旁再试。也可直接使用经典菜单。");
        // The optional preview is distributed separately. Check it before UAC
        // and keep the verified file open read-only until deployment completes.
        using (var input = new FileStream(package, FileMode.Open, FileAccess.Read, FileShare.Read))
        using (var hash = SHA256.Create())
        using (var pin = new StreamReader(typeof(ExplorerMenu).Assembly.GetManifestResourceStream("FaxCaelestis.Explorer.sha256"))) {
            if (BitConverter.ToString(hash.ComputeHash(input)).Replace("-", "") != pin.ReadToEnd().Trim())
                throw new InvalidOperationException("菜单扩展与当前程序不匹配。请从同一次发布重新下载。");
            InstallVerifiedPackage(package);
        }
    }
    static void InstallVerifiedPackage(string package) {
        // Only the standalone menu package needs Windows' installation prompt.
        // Keep the application itself, the engine and all user data unelevated.
        string literal = Convert.ToBase64String(System.Text.Encoding.Unicode.GetBytes(package));
        var start = new ProcessStartInfo {
            FileName=Path.Combine(Environment.SystemDirectory, @"WindowsPowerShell\v1.0\powershell.exe"),
            Arguments="-NoProfile -NonInteractive -WindowStyle Hidden -Command \""
                + "$p=[Text.Encoding]::Unicode.GetString([Convert]::FromBase64String('" + literal + "')); "
                + "Add-AppxPackage -Path $p -AllowUnsigned -ErrorAction Stop\"",
            UseShellExecute=true, Verb="runas", WindowStyle=ProcessWindowStyle.Hidden
        };
        try {
            using (var process=Process.Start(start)) process.WaitForExit();
        } catch (Win32Exception e) {
            if (e.NativeErrorCode==1223) throw new InvalidOperationException("已取消。也可以选择无需管理员授权的经典菜单。");
            throw;
        }
        if (!HasPackage()) throw new InvalidOperationException("Windows 未能注册一级菜单。可改用经典菜单。");
    }
    static void Classic(bool enable) {
        if (enable) {
            string path = Path.Combine(Folder,"FaxCaelestis.Explorer.dll");
            if (!File.Exists(path)) throw new FileNotFoundException("请解压完整的便携包后再开启。");
            using (var server=Registry.CurrentUser.CreateSubKey(Class+@"\InprocServer32")) {
                server.SetValue("",path);
                server.SetValue("ThreadingModel","Apartment");
            }
            using (var verb=Registry.CurrentUser.CreateSubKey(Verb)) {
                verb.SetValue("MUIVerb","加入 FaxCaelestis 开放区");
                verb.SetValue("MultiSelectModel","Player");
                verb.SetValue("Icon","\""+Exe+"\",0");
                verb.SetValue("ExplorerCommandHandler",Clsid);
            }
        } else if (Read(Verb,"ExplorerCommandHandler")==Clsid) {
            Registry.CurrentUser.DeleteSubKeyTree(Verb,false);
            Registry.CurrentUser.DeleteSubKeyTree(Class,false);
        }
    }
    internal static object Configure(string mode) {
        if (mode!="modern" && mode!="classic" && mode!="off") throw new ArgumentException("无效的菜单选项");
        lock (Gate) {
            if (mode!="off" && (!String.Equals(Path.GetFileName(Exe),"FaxCaelestis.exe",StringComparison.OrdinalIgnoreCase) || Exe.StartsWith(@"\\")))
                throw new InvalidOperationException("请在本地磁盘保留 FaxCaelestis.exe 原名后再启用菜单。");
            if (mode=="modern" && !HasPackage()) InstallPackage();
            if (mode=="off") {
                Registry.CurrentUser.DeleteSubKeyTree(Settings,false);
                Classic(false);
            } else {
                Classic(!HasPackage());
                using (var key=Registry.CurrentUser.CreateSubKey(Settings)) key.SetValue("Application",Exe);
            }
            SHChangeNotify(0x08000000,0,IntPtr.Zero,IntPtr.Zero); // SHCNE_ASSOCCHANGED
            return Status();
        }
    }
}
