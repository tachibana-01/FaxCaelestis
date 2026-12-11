using System;
using System.Collections.Generic;
using System.ComponentModel;
using System.IO;
using System.Runtime.InteropServices;
using System.Runtime.InteropServices.ComTypes;
using System.Text;
using System.Threading;
using System.Windows;
using System.Windows.Media;
using System.Windows.Media.Imaging;
using OleDataObject = System.Runtime.InteropServices.ComTypes.IDataObject;

[ComVisible(true), Guid("00000121-0000-0000-C000-000000000046"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
public interface IDropSource {
    [PreserveSig] int QueryContinueDrag([MarshalAs(UnmanagedType.Bool)] bool escape, uint keys);
    [PreserveSig] int GiveFeedback(uint effect);
}

internal static class NativeClipboard {
    const uint UnicodeText = 13, FileDrop = 15, DibV5 = 17;
    const int DropHeader = 20, V5Header = 124;
    const int MaxImageBytes = 64 * 1024 * 1024;
    const long MaxImagePixels = 24000000;
    static readonly uint Png = Register("PNG");
    static readonly uint DropEffect = Register("Preferred DropEffect");
    static readonly uint Reference = Register("FaxCaelestis.ResourceReference");

    [DllImport("user32")] static extern uint GetClipboardSequenceNumber();
    [DllImport("user32", SetLastError=true)] static extern bool OpenClipboard(IntPtr owner);
    [DllImport("user32")] static extern bool CloseClipboard();
    [DllImport("user32", SetLastError=true)] static extern bool EmptyClipboard();
    [DllImport("user32", SetLastError=true)] static extern IntPtr SetClipboardData(uint format, IntPtr data);
    [DllImport("user32")] static extern IntPtr GetClipboardData(uint format);
    [DllImport("user32")] static extern bool IsClipboardFormatAvailable(uint format);
    [DllImport("user32", CharSet=CharSet.Unicode, SetLastError=true)] static extern uint RegisterClipboardFormat(string name);
    [DllImport("kernel32", SetLastError=true)] static extern IntPtr GlobalAlloc(uint flags, UIntPtr size);
    [DllImport("kernel32", SetLastError=true)] static extern IntPtr GlobalLock(IntPtr handle);
    [DllImport("kernel32")] static extern bool GlobalUnlock(IntPtr handle);
    [DllImport("kernel32")] static extern IntPtr GlobalFree(IntPtr handle);
    [DllImport("kernel32")] static extern UIntPtr GlobalSize(IntPtr handle);
    [DllImport("shell32", CharSet=CharSet.Unicode)]
    static extern uint DragQueryFile(IntPtr drop, uint index, StringBuilder path, uint capacity);
    [DllImport("shell32.dll")]
    static extern int SHCreateDataObject(IntPtr folder, uint count, IntPtr items, IntPtr inner, ref Guid iid,
        [MarshalAs(UnmanagedType.Interface)] out OleDataObject result);
    [DllImport("shell32.dll")]
    static extern int SHDoDragDrop(IntPtr window, OleDataObject data, IDropSource source, uint allowed, out uint effect);
    [DllImport("user32.dll")] static extern IntPtr WindowFromPoint(System.Drawing.Point point);
    [DllImport("user32.dll")] static extern IntPtr GetAncestor(IntPtr child, uint flags);
    [DllImport("user32.dll")] static extern uint GetWindowThreadProcessId(IntPtr window, out uint processId);
    [DllImport("user32.dll")] static extern short GetAsyncKeyState(int key);
    [DllImport("user32.dll", EntryPoint="LoadCursorW")] static extern IntPtr LoadCursor(IntPtr instance, IntPtr id);
    [DllImport("user32.dll")] static extern IntPtr SetCursor(IntPtr cursor);
    [DllImport("kernel32.dll")] static extern uint GetCurrentProcessId();

    internal static bool EscapeDown { get { return GetAsyncKeyState(0x1b) < 0; } }

    internal static OleDataObject CreateShellDataObject() {
        var iid = typeof(OleDataObject).GUID;
        OleDataObject data;
        Marshal.ThrowExceptionForHR(SHCreateDataObject(IntPtr.Zero, 0, IntPtr.Zero, IntPtr.Zero, ref iid, out data));
        return data;
    }

    internal static void EnableDragDescription(OleDataObject data) {
        // These are the Shell feedback flags used by Windows Forms for a layered drag image.
        using (var flags = new Payload()) {
            flags.Add(Register("IsShowingText"), sizeof(int), p => Marshal.WriteInt32(p, 1));
            flags.Add(Register("UsingDefaultDragImage"), sizeof(int), p => Marshal.WriteInt32(p, 1));
            flags.TransferTo(data);
        }
    }

    internal static bool CursorInApp() {
        IntPtr window = GetAncestor(WindowFromPoint(System.Windows.Forms.Control.MousePosition), 2); // GA_ROOT
        uint process;
        return window != IntPtr.Zero && GetWindowThreadProcessId(window, out process) != 0 && process == GetCurrentProcessId();
    }

    [ComVisible(true)]
    sealed class CopyDropSource : IDropSource {
        readonly Action released;
        // Shared cursors from the current system scheme, including animated pointers.
        readonly IntPtr arrow = LoadCursor(IntPtr.Zero, (IntPtr)32512); // IDC_ARROW
        readonly IntPtr unavailable = LoadCursor(IntPtr.Zero, (IntPtr)32648); // IDC_NO
        public CopyDropSource(Action released) { this.released = released; }
        public int QueryContinueDrag(bool escape, uint keys) {
            if (escape) return 0x00040101; // DRAGDROP_S_CANCEL
            if ((keys & 1) != 0) return 0;
            released();
            return 0x00040100; // DRAGDROP_S_DROP
        }
        public int GiveFeedback(uint effect) {
            IntPtr cursor = (effect & 1) != 0 ? arrow : unavailable;
            if (cursor == IntPtr.Zero) return 0x00040102; // OLE fallback
            SetCursor(cursor);
            return 0; // S_OK prevents OLE from replacing the themed pointer.
        }
    }

    internal static bool Drag(OleDataObject data, Action released = null) {
        System.Windows.Forms.Application.OleRequired();
        uint effect;
        // Local files can use the Shell's own source. Virtual files still need our
        // release callback to make their contents available only after the drop.
        IDropSource source = released == null ? null : new CopyDropSource(released);
        Marshal.ThrowExceptionForHR(SHDoDragDrop(IntPtr.Zero, data, source, 1, out effect)); // DROPEFFECT_COPY
        return (effect & 1) != 0;
    }

    static uint Register(string name) {
        uint format = RegisterClipboardFormat(name);
        if (format == 0) throw new Win32Exception();
        return format;
    }

    public static uint SequenceNumber { get { return GetClipboardSequenceNumber(); } }

    static void Open(IntPtr owner) {
        if (owner == IntPtr.Zero) throw new ArgumentException("缺少剪贴板所属窗口");
        for (int attempt = 0; !OpenClipboard(owner); attempt++) {
            if (attempt == 5) throw new IOException("剪贴板正被占用，请稍后重试", new Win32Exception());
            Thread.Sleep(15);
        }
    }

    sealed class Entry {
        public uint Format;
        public IntPtr Memory;
    }

    internal sealed class Payload : IDisposable {
        readonly List<Entry> entries = new List<Entry>();
        internal bool HasRaster { get { return entries.Exists(e => e.Format == DibV5 || e.Format == Png); } }

        internal void Add(uint format, int size, Action<IntPtr> fill) {
            // Clipboard ownership is transferred as a movable, unlocked HGLOBAL.
            IntPtr handle = GlobalAlloc(0x42, (UIntPtr)(uint)size); // GMEM_MOVEABLE | GMEM_ZEROINIT
            if (handle == IntPtr.Zero) throw new OutOfMemoryException();
            try {
                IntPtr address = GlobalLock(handle);
                if (address == IntPtr.Zero) throw new Win32Exception();
                try { fill(address); }
                finally { GlobalUnlock(handle); }
                entries.Add(new Entry { Format = format, Memory = handle });
            } catch {
                GlobalFree(handle);
                throw;
            }
        }

        public bool Publish(IntPtr owner, uint expectedSequence, Func<bool> stillCurrent) {
            if (entries.Count == 0 || entries[0].Memory == IntPtr.Zero)
                throw new InvalidOperationException("剪贴板数据为空或已发布");
            if (!stillCurrent()) return false;
            Open(owner);
            try {
                // Another application cannot replace the clipboard between this check and the write.
                if (!stillCurrent() || SequenceNumber != expectedSequence) return false;
                if (!EmptyClipboard()) throw new Win32Exception();
                foreach (Entry entry in entries) {
                    if (SetClipboardData(entry.Format, entry.Memory) == IntPtr.Zero) {
                        var error = new Win32Exception();
                        EmptyClipboard();
                        throw error;
                    }
                    entry.Memory = IntPtr.Zero; // Windows now owns this format.
                }
                return true;
            } finally { CloseClipboard(); }
        }

        internal bool Drag(ShellDragImage visual, int count) {
            // Move our data handles into the Shell object. OLE may hand it off
            // across processes, so it owns those handles after this call.
            System.Windows.Forms.Application.OleRequired();
            OleDataObject data = CreateShellDataObject();
            try {
                var raster = entries.Find(entry => entry.Format == DibV5);
                visual.Attach(data, count, raster == null ? IntPtr.Zero : raster.Memory);
                TransferTo(data);
                return NativeClipboard.Drag(data);
            } finally { Marshal.ReleaseComObject(data); }
        }

        internal void TransferTo(OleDataObject data) {
            foreach (Entry entry in entries) {
                var format = new FORMATETC {
                    cfFormat = unchecked((short)entry.Format), dwAspect = DVASPECT.DVASPECT_CONTENT,
                    lindex = -1, tymed = TYMED.TYMED_HGLOBAL
                };
                var medium = new STGMEDIUM { tymed = TYMED.TYMED_HGLOBAL, unionmember = entry.Memory };
                data.SetData(ref format, ref medium, true);
                entry.Memory = IntPtr.Zero;
            }
        }

        public void Dispose() {
            foreach (Entry entry in entries) if (entry.Memory != IntPtr.Zero) GlobalFree(entry.Memory);
            entries.Clear();
        }
    }

    static void AddText(Payload payload, uint format, string value) {
        char[] chars = value.ToCharArray();
        payload.Add(format, checked((chars.Length + 1) * 2), p => Marshal.Copy(chars, 0, p, chars.Length));
    }

    static void AddFiles(Payload payload, string[] paths) {
        foreach (string path in paths) {
            if (String.IsNullOrEmpty(path) || !Path.IsPathRooted(path) || path.IndexOf('\0') >= 0)
                throw new IOException("缺少可供粘贴的本机路径");
        }
        char[] names = String.Join("\0", paths).ToCharArray();
        payload.Add(FileDrop, checked(DropHeader + (names.Length + 2) * 2), p => {
            Marshal.WriteInt32(p, 0, DropHeader); // DROPFILES.pFiles
            Marshal.WriteInt32(p, 16, 1);         // DROPFILES.fWide
            Marshal.Copy(names, 0, IntPtr.Add(p, DropHeader), names.Length);
        });
        payload.Add(DropEffect, 4, p => Marshal.WriteInt32(p, 1)); // DROPEFFECT_COPY
    }

    // BMP consumers can request CF_DIB or CF_BITMAP: Windows synthesizes both
    // from CF_DIBV5. PNG retains alpha for web editors and other registered-format readers.
    static void AddRaster(Payload payload, string path) {
        using (var file = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.Read | FileShare.Delete)) {
            if (file.Length == 0 || file.Length > MaxImageBytes) return;
            var decoder = BitmapDecoder.Create(file, BitmapCreateOptions.DelayCreation, BitmapCacheOption.OnDemand);
            BitmapFrame frame = decoder.Frames[0];
            int width = frame.PixelWidth, height = frame.PixelHeight;
            if (width < 1 || height < 1 || (long)width * height > MaxImagePixels) return;
            BitmapSource source = Oriented(frame, decoder);
            width = source.PixelWidth;
            height = source.PixelHeight;
            var bgra = new FormatConvertedBitmap(source, PixelFormats.Bgra32, null, 0);
            int stride = checked(width * 4), pixels = checked(stride * height);
            payload.Add(DibV5, checked(V5Header + pixels), p => {
                Marshal.WriteInt32(p, 0, V5Header);
                Marshal.WriteInt32(p, 4, width);
                Marshal.WriteInt32(p, 8, -height); // top-down rows, straight BGRA
                Marshal.WriteInt16(p, 12, 1);
                Marshal.WriteInt16(p, 14, 32);
                Marshal.WriteInt32(p, 16, 3); // BI_BITFIELDS
                Marshal.WriteInt32(p, 20, pixels);
                Marshal.WriteInt32(p, 40, 0x00ff0000);
                Marshal.WriteInt32(p, 44, 0x0000ff00);
                Marshal.WriteInt32(p, 48, 0x000000ff);
                Marshal.WriteInt32(p, 52, unchecked((int)0xff000000));
                Marshal.WriteInt32(p, 56, 0x73524742); // LCS_sRGB
                Marshal.WriteInt32(p, 108, 4);         // LCS_GM_IMAGES
                bgra.CopyPixels(Int32Rect.Empty, IntPtr.Add(p, V5Header), pixels, stride);
            });
            if (decoder is PngBitmapDecoder) {
                file.Position = 0;
                using (var reader = new BinaryReader(file)) {
                    byte[] original = reader.ReadBytes((int)file.Length);
                    payload.Add(Png, original.Length, p => Marshal.Copy(original, 0, p, original.Length));
                }
            } else {
                var encoder = new PngBitmapEncoder();
                encoder.Frames.Add(BitmapFrame.Create(bgra));
                using (var stream = new MemoryStream()) {
                    encoder.Save(stream);
                    int length = checked((int)stream.Length);
                    payload.Add(Png, length, p => Marshal.Copy(stream.GetBuffer(), 0, p, length));
                }
            }
        }
    }

    static BitmapSource Oriented(BitmapFrame frame, BitmapDecoder decoder) {
        bool jpeg = decoder is JpegBitmapDecoder;
        if (!jpeg && !(decoder is TiffBitmapDecoder)) return frame;
        object value;
        try {
            var metadata = frame.Metadata as BitmapMetadata;
            value = metadata == null ? null : metadata.GetQuery(jpeg ? "/app1/ifd/{ushort=274}" : "/ifd/{ushort=274}");
        } catch (NotSupportedException) { return frame; }
          catch (COMException) { return frame; }
        if (!(value is ushort)) return frame;
        Matrix matrix;
        switch ((ushort)value) {
            case 2: matrix = new Matrix(-1, 0, 0, 1, 0, 0); break;
            case 3: matrix = new Matrix(-1, 0, 0, -1, 0, 0); break;
            case 4: matrix = new Matrix(1, 0, 0, -1, 0, 0); break;
            case 5: matrix = new Matrix(0, 1, 1, 0, 0, 0); break;
            case 6: matrix = new Matrix(0, 1, -1, 0, 0, 0); break;
            case 7: matrix = new Matrix(0, -1, -1, 0, 0, 0); break;
            case 8: matrix = new Matrix(0, -1, 1, 0, 0, 0); break;
            default: return frame;
        }
        return new TransformedBitmap(frame, new MatrixTransform(matrix));
    }

    public static Payload Prepare(string[] paths, string text, bool image, string token) {
        var payload = new Payload();
        if (paths == null) paths = new string[0];
        try {
            if (image && paths.Length == 1) {
                try { AddRaster(payload, paths[0]); }
                // A file stays available in Explorer even without a working WIC decoder.
                catch (IOException) { }
                catch (UnauthorizedAccessException) { }
                catch (FormatException) { }
                catch (NotSupportedException) { }
                catch (ArgumentException) { }
                catch (InvalidOperationException) { }
                catch (COMException) { }
            }
            if (text != null) AddText(payload, UnicodeText, text.Replace("\r\n", "\n").Replace("\n", "\r\n"));
            if (paths.Length != 0) AddFiles(payload, paths);
            if (!String.IsNullOrEmpty(token)) AddText(payload, Reference, token);
            return payload;
        } catch { payload.Dispose(); throw; }
    }

    public static string ReadReference(IntPtr owner) {
        Open(owner);
        try {
            IntPtr handle = GetClipboardData(Reference);
            if (handle == IntPtr.Zero) return "";
            ulong bytes = GlobalSize(handle).ToUInt64();
            if (bytes < 2 || bytes > 8192) return "";
            IntPtr ptr = GlobalLock(handle);
            if (ptr == IntPtr.Zero) return "";
            try {
                string data = Marshal.PtrToStringUni(ptr, (int)(bytes / 2));
                int end = data.IndexOf('\0');
                return end < 0 ? "" : data.Substring(0, end);
            } finally { GlobalUnlock(handle); }
        } finally { CloseClipboard(); }
    }

    public static string[] GetFileDropPaths(IntPtr owner) {
        Open(owner);
        try {
            IntPtr drop = GetClipboardData(FileDrop);
            if (drop == IntPtr.Zero) {
                if (IsClipboardFormatAvailable(FileDrop)) throw new IOException("无法检查剪贴板文件引用");
                return new string[0];
            }
            uint count = DragQueryFile(drop, UInt32.MaxValue, null, 0);
            var paths = new List<string>();
            for (uint i = 0; i < count; i++) {
                uint length = DragQueryFile(drop, i, null, 0);
                var path = new StringBuilder(checked((int)length + 1));
                if (DragQueryFile(drop, i, path, (uint)path.Capacity) == 0) throw new IOException("无法检查剪贴板文件引用");
                paths.Add(path.ToString());
            }
            return paths.ToArray();
        } finally { CloseClipboard(); }
    }
}
