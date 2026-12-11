using System;
using System.Collections;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Threading;
using System.Threading.Tasks;

// One coordinator for every RA window in this process. Only the native host
// sees physical paths or publishes data on the Windows clipboard.
internal sealed class ClipboardCoordinator {
    readonly ProductEngine engine;
    readonly string cache;
    readonly Func<IntPtr> owner;
    readonly Func<bool> closing;
    readonly SemaphoreSlim imageEncoder = new SemaphoreSlim(1);
    DateTime nextCleanup;
    string pending, published;
    object reference;

    public ClipboardCoordinator(ProductEngine service, string profile, Func<IntPtr> owner, Func<bool> closing) {
        engine = service;
        cache = Path.Combine(profile, "clipboard-cache");
        this.owner = owner;
        this.closing = closing;
    }

    static string[] Strings(object value) {
        var array = value as IEnumerable;
        if (array == null || value is string) throw new ArgumentException("资源列表无效。");
        return array.Cast<string>().ToArray();
    }

    public object ReadReference() {
        return reference != null && NativeClipboard.ReadReference(owner()) == published ? reference : null;
    }

    async void Cancel(string id) {
        try { await engine.Call("clipboardCancel", new {requestId = id}); }
        catch (IOException) { } // Closing the service also cancels its active requests.
    }

    public async Task<object> Copy(string peer, object selection, bool asContent) {
        var ids = Strings(selection);
        if (String.IsNullOrEmpty(peer) || ids.Length == 0 || ids.Length > 4096 || ids.Any(String.IsNullOrEmpty))
            throw new ArgumentException("请先选择可复制的资源。");
        var sequence = NativeClipboard.SequenceNumber;
        var id = Guid.NewGuid().ToString("N");
        string old = pending;
        pending = id;
        if (old != null) Cancel(old);
        bool written = false, publishing = false;
        var watch = new System.Windows.Forms.Timer { Interval = 750 };
        watch.Tick += delegate {
            if (pending == id && NativeClipboard.SequenceNumber != sequence) {
                pending = null;
                watch.Stop();
                Cancel(id);
            }
        };
        watch.Start();
        try {
            var items = ids.Select(path => new {id = path}).ToArray();
            var data = (Dictionary<string,object>)await engine.Call("clipboardPrepare", new {peer, items, requestId = id});
            if (closing() || pending != id || sequence != NativeClipboard.SequenceNumber) return false;
            var paths = Strings(data["paths"]);
            object text, image;
            data.TryGetValue("text", out text);
            data.TryGetValue("imagePath", out image);
            bool raster = paths.Length == 1 && String.Equals(paths[0], image as string, StringComparison.OrdinalIgnoreCase);
            if (raster) await imageEncoder.WaitAsync();
            try {
                if (closing() || pending != id || NativeClipboard.SequenceNumber != sequence) return false;
                using (var payload = await Task.Run(() => NativeClipboard.Prepare(paths, text as string, raster, id))) {
                    if (closing() || pending != id) return false;
                    publishing = true;
                    written = payload.Publish(owner(), sequence, () => pending == id && !closing());
                    if (written) {
                        published = id;
                        reference = peer != "local" && !asContent ? (object)new {peer, ids} : null;
                        if (raster && !payload.HasRaster) return "fileOnly";
                    }
                }
            } finally { if (raster) imageEncoder.Release(); }
            return written;
        } catch {
            if (closing() || pending != id || (!publishing && NativeClipboard.SequenceNumber != sequence)) return false;
            throw;
        } finally {
            watch.Dispose();
            if (pending == id) pending = null;
            if (!written) ThreadPool.QueueUserWorkItem(unused => DeleteBatch(Path.Combine(cache, id)));
            if (!closing()) SweepOldBatches();
        }
    }

    void DeleteBatch(string path) {
        try {
            if (Directory.Exists(path) && (File.GetAttributes(cache) & FileAttributes.ReparsePoint) == 0)
                Directory.Delete(path, true);
        } catch (IOException) { } catch (UnauthorizedAccessException) { }
    }

    // A file drop can outlive every app window, even a restart. Also preserve
    // batches re-copied in Explorer, which need not carry our private token.
    public async void SweepOldBatches() {
        if (DateTime.UtcNow < nextCleanup) return;
        nextCleanup = DateTime.UtcNow.AddDays(1);
        try {
            var cutoff = DateTime.UtcNow.AddDays(-7);
            var old = await Task.Run(() => Directory.Exists(cache)
                ? new DirectoryInfo(cache).GetDirectories().Where(d => {
                    Guid batch;
                    return Guid.TryParseExact(d.Name, "N", out batch) && d.LastWriteTimeUtc < cutoff;
                }).Select(d => d.FullName).ToArray() : new string[0]);
            if (old.Length == 0 || closing()) return;
            var inUse = NativeClipboard.GetFileDropPaths(owner()).Select(Path.GetFullPath).ToArray();
            var stale = old.Where(dir => Path.GetFileName(dir) != pending && !inUse.Any(path =>
                Within(path, dir) || Within(dir, path))).ToArray();
            await Task.Run(() => { foreach (string dir in stale) DeleteBatch(dir); });
        } catch (Exception) { /* Cleanup can wait when the clipboard or a file is in use. */ }
    }

    static bool Within(string path, string directory) {
        return path.Equals(directory, StringComparison.OrdinalIgnoreCase) ||
            path.StartsWith(directory.TrimEnd(Path.DirectorySeparatorChar) + Path.DirectorySeparatorChar, StringComparison.OrdinalIgnoreCase);
    }
}
