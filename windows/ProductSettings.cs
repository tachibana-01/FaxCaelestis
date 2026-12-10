using System;
using System.Collections.Generic;
using System.IO;
using System.Runtime.InteropServices;
using System.Text;

internal sealed class ProductSettings {
    public string destination { get; set; }
    public bool background { get; set; }

    [DllImport("shell32.dll")]
    static extern int SHGetKnownFolderPath(ref Guid id, uint flags, IntPtr token, out IntPtr path);

    internal static ProductSettings Read(string profile) {
        var file = Path.Combine(profile, "settings.json");
        if (File.Exists(file)) {
            var saved = ProductEngine.Serializer().Deserialize<ProductSettings>(File.ReadAllText(file));
            if (saved == null || !ValidPath(saved.destination)) throw new IOException("接收位置设置无法读取：" + file);
            return saved;
        }
        var id = new Guid("374DE290-123F-4565-9164-39C4925E467B");
        IntPtr result;
        string downloads;
        if (SHGetKnownFolderPath(ref id, 0, IntPtr.Zero, out result) == 0) {
            try { downloads = Marshal.PtrToStringUni(result); }
            finally { Marshal.FreeCoTaskMem(result); }
        } else downloads = Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.UserProfile), "Downloads");
        return new ProductSettings { destination = Path.Combine(downloads, "FaxCaelestis"), background = true };
    }

    static bool ValidPath(string path) {
        return !String.IsNullOrWhiteSpace(path) && Path.IsPathRooted(path) &&
            (path.StartsWith(@"\\") || (path.Length > 2 && path[1] == ':' && (path[2]=='\\' || path[2]=='/')));
    }

    internal ProductSettings Save(string profile, Dictionary<string,object> args) {
        var next = new ProductSettings { destination = destination, background = background };
        object value;
        if (args.TryGetValue("destination", out value)) {
            var path = value as string;
            if (!ValidPath(path)) throw new IOException("请选择完整的接收目录。");
            next.destination = Path.GetFullPath(path);
        }
        if (args.TryGetValue("background", out value)) {
            if (!(value is bool)) throw new ArgumentException("关闭窗口选项无效。");
            next.background = (bool)value;
        }
        Directory.CreateDirectory(profile);
        string file = Path.Combine(profile, "settings.json");
        string temp = file + "." + Guid.NewGuid().ToString("N") + ".tmp";
        try {
            File.WriteAllText(temp, ProductEngine.Serializer().Serialize(next), new UTF8Encoding(false));
            if (File.Exists(file)) File.Replace(temp, file, null);
            else File.Move(temp, file);
        } finally { if (File.Exists(temp)) File.Delete(temp); }
        return next;
    }
}
