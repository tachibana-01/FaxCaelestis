using System;
using System.Diagnostics;
using System.IO;
using System.Linq;
using System.Runtime.InteropServices;
using System.Windows.Forms;

// The existing profile mutex decides which process owns the engine. Use a
// message-only window on this desktop to pass Explorer's selection to it.
internal sealed class ExplorerRegistration : NativeWindow, IDisposable {
    const int WM_COPYDATA = 0x004A;
    static readonly IntPtr MessageOnly = new IntPtr(-3);
    static readonly IntPtr AddToRA = new IntPtr(1);
    readonly Func<string[],bool> accept;

    [StructLayout(LayoutKind.Sequential)]
    struct CopyData {
        internal IntPtr kind;
        internal int bytes;
        internal IntPtr data;
    }

    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    static extern IntPtr FindWindowEx(IntPtr parent, IntPtr after, string className, string caption);
    [DllImport("user32.dll", CharSet = CharSet.Unicode)]
    static extern IntPtr SendMessageTimeout(IntPtr target, int message, IntPtr sender, ref CopyData data,
        uint flags, uint timeout, out IntPtr result);

    internal ExplorerRegistration(string key, Func<string[],bool> accept) {
        this.accept = accept;
        CreateHandle(new CreateParams { Parent = MessageOnly, Caption = key });
    }

    internal static bool Valid(string[] paths) {
        return paths.Length > 0 && paths.All(p => p.StartsWith(@"\\", StringComparison.Ordinal)
            || (p.Length >= 3 && p[1] == ':' && (p[2] == '\\' || p[2] == '/') && Char.IsLetter(p[0])));
    }

    internal static void Forward(string key, string[] paths) {
        var started = Stopwatch.StartNew();
        IntPtr target;
        while ((target = FindWindowEx(MessageOnly, IntPtr.Zero, null, key)) == IntPtr.Zero) {
            // Concurrent launches can see the mutex before the owner is ready.
            if (started.ElapsedMilliseconds > 5000)
                throw new IOException("未找到可接收文件的实例，请重新启动 FaxCaelestis 后再试。");
            System.Threading.Thread.Sleep(50);
        }
        string selection = String.Join("\0", paths);
        var data = new CopyData {
            kind = AddToRA, bytes = selection.Length * 2, data = Marshal.StringToHGlobalUni(selection)
        };
        try {
            IntPtr accepted;
            const uint AbortIfHungOrClosed = 0x0002 | 0x0020;
            if (SendMessageTimeout(target, WM_COPYDATA, IntPtr.Zero, ref data, AbortIfHungOrClosed, 5000, out accepted)
                    == IntPtr.Zero || accepted == IntPtr.Zero)
                throw new IOException("正在运行的 FaxCaelestis 未能接收所选项目，请稍后重试。");
        } finally { Marshal.FreeHGlobal(data.data); }
    }

    protected override void WndProc(ref Message m) {
        if (m.Msg != WM_COPYDATA) { base.WndProc(ref m); return; }
        if (m.LParam == IntPtr.Zero) return;
        var data = (CopyData)Marshal.PtrToStructure(m.LParam, typeof(CopyData));
        // A single Windows command line fits in 32K UTF-16 code units.
        if (data.kind != AddToRA || data.data == IntPtr.Zero || data.bytes <= 0 ||
            data.bytes > 65536 || data.bytes % 2 != 0) return;
        string[] paths = Marshal.PtrToStringUni(data.data, data.bytes / 2).Split('\0');
        if (Valid(paths) && accept(paths)) m.Result = new IntPtr(1);
    }

    public void Dispose() { DestroyHandle(); }
}
