using System;
using System.Collections.Generic;
using System.IO;
using System.Runtime.InteropServices;
using System.Windows;
using System.Windows.Interop;
using System.Windows.Media.Imaging;

// Worker-thread fallback for a local RA media path verified by the engine.
internal static class ResourceThumbnail {
    const int Edge = 256;
    static readonly HashSet<string> Images = new HashSet<string>(StringComparer.OrdinalIgnoreCase) {
        ".jpg",".jpeg",".jpe",".png",".bmp",".gif",".tiff",".tif",".webp",".avif",".heic",".heif",".jxl",".ico"
    };
    static readonly HashSet<string> Videos = new HashSet<string>(StringComparer.OrdinalIgnoreCase) {
        ".mp4",".m4v",".mov",".mkv",".webm",".avi",".wmv",".asf",".mpg",".mpeg",".m2v",".mts",".m2ts",".ts",".3gp",".3g2",".flv",".ogv"
    };
    public static bool Supports(string path) {
        string ext = Path.GetExtension(path);
        return Images.Contains(ext) || Videos.Contains(ext);
    }

    [ComImport, Guid("BCC18B79-BA16-442F-80C4-8A59C30C463B"), InterfaceType(ComInterfaceType.InterfaceIsIUnknown)]
    interface IShellItemImageFactory {
        [PreserveSig] int GetImage(System.Drawing.Size size, uint flags, out IntPtr bitmap);
    }
    [DllImport("shell32.dll", CharSet=CharSet.Unicode, ExactSpelling=true)]
    static extern int SHCreateItemFromParsingName(string path, IntPtr bind, ref Guid iid,
        [MarshalAs(UnmanagedType.Interface)] out IShellItemImageFactory item);
    [DllImport("gdi32.dll")]
    static extern bool DeleteObject(IntPtr bitmap);

    static string ShellThumbnail(string path) {
        var iid = typeof(IShellItemImageFactory).GUID;
        IShellItemImageFactory shell = null;
        IntPtr bitmap = IntPtr.Zero;
        try {
            if (SHCreateItemFromParsingName(path, IntPtr.Zero, ref iid, out shell) < 0 || shell == null) return null;
            const uint thumbnailOnly = 8;
            if (shell.GetImage(new System.Drawing.Size(Edge, Edge), thumbnailOnly, out bitmap) < 0 ||
                bitmap == IntPtr.Zero) return null;
            return Encode(Imaging.CreateBitmapSourceFromHBitmap(bitmap, IntPtr.Zero, Int32Rect.Empty,
                BitmapSizeOptions.FromEmptyOptions()));
        } finally {
            if (bitmap != IntPtr.Zero) DeleteObject(bitmap);
            if (shell != null) Marshal.ReleaseComObject(shell);
        }
    }

    static string Encode(BitmapSource image) {
        var encoder = new PngBitmapEncoder();
        encoder.Frames.Add(BitmapFrame.Create(image));
        using (var output = new MemoryStream()) {
            encoder.Save(output);
            return "data:image/png;base64," + Convert.ToBase64String(output.GetBuffer(), 0, (int)output.Length);
        }
    }

    public static string ForFile(string path) {
        if (!Supports(path)) return null;
        try {
            var thumbnail = ShellThumbnail(path);
            if (thumbnail != null || !Images.Contains(Path.GetExtension(path))) return thumbnail;
            using (var input = new FileStream(path, FileMode.Open, FileAccess.Read, FileShare.Read | FileShare.Delete)) {
                if (input.Length == 0 || input.Length > 128L * 1024 * 1024) return null;
                var frame = BitmapFrame.Create(input, BitmapCreateOptions.DelayCreation | BitmapCreateOptions.IgnoreColorProfile, BitmapCacheOption.None);
                int w = frame.PixelWidth, h = frame.PixelHeight;
                if (w <= 0 || h <= 0 || (long)w * h > 64000000) return null;
                input.Position = 0;
                var image = new BitmapImage();
                image.BeginInit();
                image.CacheOption = BitmapCacheOption.OnLoad;
                image.CreateOptions = BitmapCreateOptions.IgnoreColorProfile;
                image.StreamSource = input;
                if (w >= h) image.DecodePixelWidth = Math.Min(w, Edge);
                else image.DecodePixelHeight = Math.Min(h, Edge);
                image.EndInit();
                return Encode(image);
            }
        } catch (IOException) { }
        catch (UnauthorizedAccessException) { }
        catch (FormatException) { }
        catch (NotSupportedException) { }
        catch (ArgumentException) { }
        catch (InvalidOperationException) { }
        catch (COMException) { }
        return null;
    }
}
