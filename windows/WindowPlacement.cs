using System;
using System.Drawing;
using System.IO;
using System.Linq;
using System.Runtime.InteropServices;
using System.Web.Script.Serialization;
using System.Windows.Forms;

// Coordinates are stored in logical pixels relative to a monitor's work area.
// No clipboard content, resource names or paths belong to this preference.
internal sealed class WindowPlacement {
    public string Monitor { get; set; }
    public int Left { get; set; }
    public int Top { get; set; }
    public int Width { get; set; }
    public int Height { get; set; }
    public bool Maximized { get; set; }

    [DllImport("user32.dll")]
    static extern IntPtr MonitorFromPoint(Point p, uint flags);
    [DllImport("shcore.dll")]
    static extern int GetDpiForMonitor(IntPtr monitor, int kind, out uint x, out uint y);

    public static double Scale(Screen screen) {
        try {
            var area = screen.WorkingArea;
            var monitor = MonitorFromPoint(new Point(area.Left + area.Width/2, area.Top + area.Height/2), 2);
            uint x, y;
            if (GetDpiForMonitor(monitor, 0, out x, out y) == 0 && x != 0) return x / 96.0;
        } catch (DllNotFoundException) { }
          catch (EntryPointNotFoundException) { }
        using (var g = Graphics.FromHwnd(IntPtr.Zero)) return g.DpiX / 96.0;
    }

    public Rectangle OnScreen(Rectangle area, double scale) {
        return new Rectangle(area.Left + (int)Math.Round(Left * scale), area.Top + (int)Math.Round(Top * scale),
            (int)Math.Round(Width * scale), (int)Math.Round(Height * scale));
    }

    public static Rectangle Fit(Rectangle rect, Rectangle area, Size minimum, Size maximum) {
        int width = Math.Min(area.Width, Math.Max(minimum.Width, rect.Width));
        int height = Math.Min(area.Height, Math.Max(minimum.Height, rect.Height));
        if (maximum.Width > 0) width = Math.Min(maximum.Width, width);
        if (maximum.Height > 0) height = Math.Min(maximum.Height, height);
        return new Rectangle(Math.Max(area.Left, Math.Min(rect.Left, area.Right - width)),
            Math.Max(area.Top, Math.Min(rect.Top, area.Bottom - height)), width, height);
    }

    public static Rectangle NewChild(Rectangle area, Rectangle launcher, bool avoidRail, Size requested,
            Size minimum, Rectangle[] open, int step) {
        var zone = area;
        bool right = true;
        if (avoidRail && launcher.IntersectsWith(area)) {
            int gap = Math.Max(1, step/2);
            int rightSpace = area.Right - launcher.Right - gap, leftSpace = launcher.Left - area.Left - gap;
            right = rightSpace >= leftSpace;
            if (Math.Max(rightSpace, leftSpace) >= minimum.Width) {
                zone = right ? Rectangle.FromLTRB(launcher.Right + gap, area.Top, area.Right, area.Bottom)
                    : Rectangle.FromLTRB(area.Left, area.Top, launcher.Left - gap, area.Bottom);
            }
        }
        var size = new Size(Math.Min(requested.Width, zone.Width), Math.Min(requested.Height, zone.Height));
        // Leave some vertical travel when a fresh window would fill a small desktop.
        size.Height = Math.Min(size.Height, Math.Max(minimum.Height, zone.Height - 2 * step));
        Rectangle candidate = Rectangle.Empty;
        for (int i = 0; i <= open.Length + 1; i++) {
            int dx = Math.Min(i * step, zone.Width - size.Width);
            int dy = Math.Min((i + 1) * step, zone.Height - size.Height);
            candidate = new Rectangle(right ? zone.Left + dx : zone.Right - size.Width - dx,
                zone.Top + dy, size.Width, size.Height);
            if (!open.Any(r => Math.Abs(r.Left - candidate.Left) < step/2 && Math.Abs(r.Top - candidate.Top) < step/2))
                return candidate;
        }
        // A narrow screen can use up the diagonal cascade after only two windows.
        // Use the largest remaining gap, keeping every candidate in the same zone.
        Rectangle best = candidate;
        long bestDistance = -1;
        int divisions = open.Length + 1;
        for (int i = 0; i <= divisions; i++) {
            int dx = i * (zone.Width - size.Width)/divisions, dy = i * (zone.Height - size.Height)/divisions;
            candidate.Location = new Point(right ? zone.Left + dx : zone.Right - size.Width - dx, zone.Top + dy);
            long distance = open.Min(r => {
                long x = r.Left - candidate.Left, y = r.Top - candidate.Top;
                return x*x + y*y;
            });
            if (distance > bestDistance) { bestDistance = distance; best = candidate; }
        }
        return best;
    }

    public static WindowPlacement Read(string file) {
        if (file == null || !File.Exists(file)) return null;
        try {
            var p = new JavaScriptSerializer().Deserialize<WindowPlacement>(File.ReadAllText(file));
            if (p != null && p.Width > 0 && p.Width <= 32768 && p.Height > 0 && p.Height <= 32768 &&
                Math.Abs((long)p.Left) <= 131072 && Math.Abs((long)p.Top) <= 131072) return p;
        } catch (IOException) { }
          catch (UnauthorizedAccessException) { }
          catch (ArgumentException) { }
          catch (InvalidOperationException) { }
        return null;
    }

    public static void Write(string file, WindowPlacement placement) {
        if (file == null) return;
        string temp = file + "." + Guid.NewGuid().ToString("N") + ".tmp";
        try {
            Directory.CreateDirectory(Path.GetDirectoryName(file));
            File.WriteAllText(temp, new JavaScriptSerializer().Serialize(placement));
            if (File.Exists(file)) File.Replace(temp, file, null);
            else File.Move(temp, file);
        } catch (IOException) { }
          catch (UnauthorizedAccessException) { }
        finally {
            try { File.Delete(temp); } catch (IOException) { } catch (UnauthorizedAccessException) { }
        }
    }
}
