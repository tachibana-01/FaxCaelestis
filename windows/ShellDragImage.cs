using System;
using System.Drawing;
using System.Drawing.Drawing2D;
using System.Drawing.Imaging;
using System.IO;
using System.Runtime.InteropServices;
using System.Runtime.InteropServices.ComTypes;

// Supplies the pixels once. The Shell owns the moving image and the target's drop description.
internal sealed class ShellDragImage {
    readonly string name, thumbnail;
    readonly bool directory;
    readonly IntPtr window;

    internal ShellDragImage(IntPtr window, string name, bool directory, string thumbnail) {
        this.window = window;
        this.name = name;
        this.directory = directory;
        this.thumbnail = thumbnail;
    }

    [StructLayout(LayoutKind.Sequential)]
    struct DragImage { public Size Size; public Point Offset; public IntPtr Bitmap; public uint ColorKey; }

    [ComImport, Guid("83E07D0D-0C5F-4163-BF1A-60B274051E40"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
    interface IDragSourceHelper2 {
        [PreserveSig] int InitializeFromBitmap(ref DragImage image, IDataObject data);
        [PreserveSig] int InitializeFromWindow(IntPtr window, IntPtr point, IDataObject data);
        [PreserveSig] int SetFlags(uint flags);
    }
    [ComImport, Guid("4657278A-411B-11D2-839A-00C04FD918D0")] class DragDropHelper { }

    [StructLayout(LayoutKind.Sequential, CharSet=CharSet.Unicode)]
    struct FileInfo {
        public IntPtr Icon;
        public int Index;
        public uint Attributes;
        [MarshalAs(UnmanagedType.ByValTStr, SizeConst=260)] public string Name;
        [MarshalAs(UnmanagedType.ByValTStr, SizeConst=80)] public string Type;
    }
    [StructLayout(LayoutKind.Sequential, CharSet=CharSet.Unicode)]
    struct StockInfo {
        public uint Size;
        public IntPtr Icon;
        public int ImageIndex, IconIndex;
        [MarshalAs(UnmanagedType.ByValTStr, SizeConst=260)] public string Path;
    }
    [StructLayout(LayoutKind.Sequential)]
    struct BitmapHeader {
        public int Size, Width, Height;
        public short Planes, Bits;
        public uint Compression, ImageSize;
        public int XPixels, YPixels;
        public uint Used, Important;
    }

    [DllImport("shell32.dll", CharSet=CharSet.Unicode)]
    static extern UIntPtr SHGetFileInfo(string path, uint attributes, out FileInfo info, uint size, uint flags);
    [DllImport("shell32.dll")] static extern int SHGetStockIconInfo(int id, uint flags, ref StockInfo info);
    [DllImport("user32.dll")] static extern bool DestroyIcon(IntPtr icon);
    [DllImport("user32.dll")] static extern uint GetDpiForWindow(IntPtr window);
    [DllImport("kernel32.dll")] static extern IntPtr GlobalLock(IntPtr memory);
    [DllImport("kernel32.dll")] static extern bool GlobalUnlock(IntPtr memory);
    [DllImport("gdi32.dll")] static extern IntPtr CreateDIBSection(IntPtr dc, ref BitmapHeader header,
        uint usage, out IntPtr pixels, IntPtr section, uint offset);
    [DllImport("gdi32.dll")] static extern bool DeleteObject(IntPtr bitmap);

    Bitmap TypeIcon(int count) {
        IntPtr icon;
        if (count > 1) {
            var stock = new StockInfo {Size = (uint)Marshal.SizeOf(typeof(StockInfo))};
            if (SHGetStockIconInfo(55, 0x100, ref stock) < 0) return null; // SIID_STACK, SHGSI_ICON
            icon = stock.Icon;
        } else {
            FileInfo info;
            // Ask for the file association only. A peer's name is never opened as a local path.
            string example = directory ? "folder" : "item" + Path.GetExtension(name);
            SHGetFileInfo(example, directory ? 0x10u : 0x80u, out info,
                (uint)Marshal.SizeOf(typeof(FileInfo)), 0x110); // SHGFI_ICON | SHGFI_USEFILEATTRIBUTES
            icon = info.Icon;
        }
        if (icon == IntPtr.Zero) return null;
        try { using (var borrowed = Icon.FromHandle(icon)) return borrowed.ToBitmap(); }
        finally { DestroyIcon(icon); }
    }

    static DragImage Scale(Image source, int edge) {
        double scale = Math.Min(1d, (double)edge / Math.Max(source.Width, source.Height));
        int w = Math.Max(1, (int)Math.Round(source.Width * scale));
        int h = Math.Max(1, (int)Math.Round(source.Height * scale));
        var header = new BitmapHeader { Size = Marshal.SizeOf(typeof(BitmapHeader)), Width = w,
            Height = -h, Planes = 1, Bits = 32 };
        IntPtr pixels;
        var image = new DragImage {Size = new Size(w, h), Offset = new Point(w / 2, h / 2), ColorKey = 0xffffffff};
        image.Bitmap = CreateDIBSection(IntPtr.Zero, ref header, 0, out pixels, IntPtr.Zero, 0);
        if (image.Bitmap == IntPtr.Zero) return image;
        try {
            // InitializeFromBitmap expects straight BGRA and premultiplies it itself.
            using (var surface = new Bitmap(w, h, w * 4, PixelFormat.Format32bppArgb, pixels))
            using (var graphics = Graphics.FromImage(surface)) {
                graphics.CompositingMode = CompositingMode.SourceCopy;
                graphics.InterpolationMode = InterpolationMode.HighQualityBilinear;
                graphics.PixelOffsetMode = PixelOffsetMode.Half;
                graphics.DrawImage(source, new Rectangle(0, 0, w, h), 0, 0, source.Width, source.Height, GraphicsUnit.Pixel);
            }
            return image;
        } catch { DeleteObject(image.Bitmap); throw; }
    }

    DragImage Pixels(int count, IntPtr localDib, int edge) {
        if (count == 1 && !String.IsNullOrEmpty(thumbnail) && thumbnail.Length <= 400 * 1024 &&
            (thumbnail.StartsWith("data:image/png;base64,", StringComparison.OrdinalIgnoreCase) ||
             thumbnail.StartsWith("data:image/jpeg;base64,", StringComparison.OrdinalIgnoreCase))) {
            using (var stream = new MemoryStream(Convert.FromBase64String(thumbnail.Substring(thumbnail.IndexOf(',')+1))))
            using (var image = Image.FromStream(stream)) {
                if (image.Width <= 512 && image.Height <= 512) return Scale(image, edge);
            }
        }
        // Our local OLE payload may already contain the full, oriented top-down DIBV5.
        // Borrow its pixels until scaling finishes, including in a view without thumbnails.
        if (count == 1 && localDib != IntPtr.Zero) {
            var ptr = GlobalLock(localDib);
            if (ptr != IntPtr.Zero) {
                try {
                    int width = Marshal.ReadInt32(ptr, 4), height = -Marshal.ReadInt32(ptr, 8);
                    using (var bitmap = new Bitmap(width, height, width * 4, PixelFormat.Format32bppArgb,
                            IntPtr.Add(ptr, Marshal.ReadInt32(ptr)))) return Scale(bitmap, edge);
                } finally { GlobalUnlock(localDib); }
            }
        }
        using (var icon = TypeIcon(count)) return icon == null ? new DragImage() : Scale(icon, edge);
    }

    internal void Attach(IDataObject data, int count, IntPtr localDib) {
        DragImage image = new DragImage();
        IDragSourceHelper2 helper = null;
        try {
            uint dpi = GetDpiForWindow(window);
            image = Pixels(count, localDib, dpi == 0 ? 96 : (int)dpi); // 96 logical pixels
            if (image.Bitmap == IntPtr.Zero) return;
            helper = (IDragSourceHelper2)new DragDropHelper();
            helper.SetFlags(1); // DSH_ALLOWDROPDESCRIPTIONTEXT
            if (helper.InitializeFromBitmap(ref image, data) >= 0) {
                image.Bitmap = IntPtr.Zero; // The helper owns the HBITMAP from here.
                NativeClipboard.EnableDragDescription(data);
            }
        } catch (ExternalException) { }
          catch (ArgumentException) { }
          catch (FormatException) { }
          catch (OutOfMemoryException) { } // GDI+ can report an unsupported image this way.
        finally {
            if (image.Bitmap != IntPtr.Zero) DeleteObject(image.Bitmap);
            if (helper != null) Marshal.ReleaseComObject(helper);
        }
    }
}
