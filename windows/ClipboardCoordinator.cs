using System;
using System.Collections;
using System.Collections.Generic;
using System.IO;
using System.Linq;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using System.Windows.Forms;

// The native host owns all physical paths and prepares them for clipboard and OLE.
internal sealed class ClipboardCoordinator {
    readonly ProductEngine engine;
    readonly string cache;
    readonly Func<IntPtr> owner;
    readonly Func<bool> closing;
    readonly SemaphoreSlim imageEncoder = new SemaphoreSlim(1);
    DateTime nextCleanup;
    string pending, published;
    object reference;
    string preparingDrag;
    Batch preparedDrag, activeDrag, lastDrag;
    DateTime dragReadyUntil, lastDragUntil;
    bool remoteDragActive;

    sealed class Batch {
        public string Id, Peer, Text;
        public string[] Ids, Paths;
        public bool Raster;
    }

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

    static string[] Selection(string peer, object value) {
        var ids = Strings(value);
        if (String.IsNullOrEmpty(peer) || ids.Length == 0 || ids.Length > 4096 || ids.Any(String.IsNullOrEmpty))
            throw new ArgumentException("请先选择可复制的资源。");
        return ids;
    }

    async Task<Batch> Prepare(string peer, string[] ids, string id) {
        var items = ids.Select(path => new {id = path}).ToArray();
        var data = (Dictionary<string,object>)await engine.Call("clipboardPrepare", new {peer, items, requestId = id}).ConfigureAwait(false);
        var paths = Strings(data["paths"]);
        object text, image;
        data.TryGetValue("text", out text);
        data.TryGetValue("imagePath", out image);
        return new Batch { Id = id, Peer = peer, Ids = ids, Paths = paths, Text = text as string,
            Raster = paths.Length == 1 && String.Equals(paths[0], image as string, StringComparison.OrdinalIgnoreCase) };
    }

    async Task<NativeClipboard.Payload> Encode(Batch batch, string token, Func<bool> current) {
        if (batch.Raster) await imageEncoder.WaitAsync();
        try {
            if (!current()) return null;
            return await Task.Run(() => NativeClipboard.Prepare(batch.Paths, batch.Text, batch.Raster, token));
        } finally { if (batch.Raster) imageEncoder.Release(); }
    }

    public object ReadReference() {
        return reference != null && NativeClipboard.ReadReference(owner()) == published ? reference : null;
    }

    async void Cancel(string id) {
        try { await engine.Call("clipboardCancel", new {requestId = id}); }
        catch (IOException) { } // Closing the service also cancels its active requests.
    }

    public async Task<object> Copy(string peer, object selection, bool asContent) {
        var ids = Selection(peer, selection);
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
            var batch = await Prepare(peer, ids, id);
            using (var payload = await Encode(batch, id, () => !closing() && pending == id && NativeClipboard.SequenceNumber == sequence)) {
                if (payload == null || closing() || pending != id) return false;
                publishing = true;
                written = payload.Publish(owner(), sequence, () => pending == id && !closing());
                if (written) {
                    published = id;
                    reference = peer != "local" && !asContent ? (object)new {peer, ids} : null;
                    if (batch.Raster && !payload.HasRaster) return "fileOnly";
                }
            }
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

    Batch ReadyDrag(string peer, string[] ids, string token) {
        return preparedDrag != null && preparedDrag.Id == token && preparedDrag.Peer == peer &&
            DateTime.UtcNow < dragReadyUntil && preparedDrag.Ids.SequenceEqual(ids) ? preparedDrag : null;
    }

    async Task<Batch> PrepareDrag(string peer, string[] ids, Func<bool> cancelled) {
        if (preparingDrag != null) throw new IOException("正在准备另一组拖放资源。");
        var id = Guid.NewGuid().ToString("N");
        preparingDrag = id;
        var watch = new System.Windows.Forms.Timer { Interval = 100 };
        watch.Tick += delegate {
            if (!cancelled() && !closing()) return;
            watch.Stop();
            Cancel(id);
        };
        watch.Start();
        try {
            var batch = await Prepare(peer, ids, id);
            if (closing() || cancelled()) {
                ThreadPool.QueueUserWorkItem(unused => DeleteBatch(Path.Combine(cache, id)));
                return null;
            }
            preparedDrag = batch;
            dragReadyUntil = DateTime.UtcNow.AddMinutes(2);
            return batch;
        } catch (IOException) {
            if (!closing() && !cancelled()) throw;
            return null;
        } finally {
            watch.Dispose();
            preparingDrag = null;
        }
    }

    static byte[] WebDragFormat(string token) {
        Guid gesture;
        if (!Guid.TryParseExact(token, "D", out gesture)) throw new ArgumentException("拖放会话无效。");
        using (var buffer = new MemoryStream())
        using (var writer = new BinaryWriter(buffer)) {
            // Chromium's Windows custom MIME map is a Pickle with a byte count,
            // count of pairs and 4-byte-aligned UTF-16 strings. Carry only the gesture token.
            writer.Write(0);
            writer.Write(1);
            foreach (string value in new[] {"application/x-fax-resources", token}) {
                writer.Write(value.Length);
                writer.Write(Encoding.Unicode.GetBytes(value));
                if (value.Length % 2 != 0) writer.Write((ushort)0);
            }
            buffer.Position = 0;
            writer.Write(checked((int)buffer.Length - 4));
            return buffer.ToArray();
        }
    }

    async Task<Dictionary<string,Dictionary<string,object>>> DragDirectory(string peer, string path, CancellationToken stop) {
        stop.ThrowIfCancellationRequested();
        var rows = (IEnumerable)await engine.Call("list", new {peer, path}).ConfigureAwait(false);
        return rows.Cast<Dictionary<string,object>>().ToDictionary(row => (string)row["id"]);
    }

    async Task DescribeItem(string peer, Dictionary<string,object> row, string root, string relative, int slot,
        List<VirtualFileDrop.Item> items, HashSet<string> names, CancellationToken stop) {
        stop.ThrowIfCancellationRequested();
        string name = relative.Length == 0 ? root : Path.Combine(root, relative);
        if (items.Count >= 16384 || name.Length >= 260)
            throw new IOException("拖放选区过大，或有文件路径超过 Windows 虚拟文件格式的限制。");
        if (!names.Add(name)) throw new IOException("拖放选区含有 Windows 无法区分的同名资源。");
        bool directory = (string)row["kind"] == "folder";
        items.Add(new VirtualFileDrop.Item { Name = name, Directory = directory,
            Size = directory ? -1 : Convert.ToInt64(row["size"]), Slot = slot, RelativePath = relative });
        if (!directory) return;
        var children = await DragDirectory(peer, (string)row["id"], stop).ConfigureAwait(false);
        foreach (var child in children.Values) {
            if (!Object.Equals(child["available"], true)) continue;
            await DescribeItem(peer, child, root, Path.Combine(relative, (string)child["name"]), slot, items, names, stop)
                .ConfigureAwait(false);
        }
    }

    async Task<VirtualFileDrop.Item[]> DescribeDrag(string peer, string[] ids, CancellationToken stop) {
        var items = new List<VirtualFileDrop.Item>();
        var names = new HashSet<string>(StringComparer.OrdinalIgnoreCase);
        var parents = new Dictionary<string,Dictionary<string,Dictionary<string,object>>>();
        for (int slot = 0; slot < ids.Length; ++slot) {
            string id = ids[slot];
            string path = id.Substring(0, Math.Max(0, id.LastIndexOf('/')));
            Dictionary<string,Dictionary<string,object>> rows;
            if (!parents.TryGetValue(path, out rows)) {
                rows = await DragDirectory(peer, path, stop).ConfigureAwait(false);
                parents.Add(path, rows);
            }
            Dictionary<string,object> row;
            if (!rows.TryGetValue(id, out row) || !Object.Equals(row["available"], true))
                throw new IOException("拖动的资源已不可用。");
            await DescribeItem(peer, row, (string)row["name"], "", slot, items, names, stop).ConfigureAwait(false);
        }
        return items.ToArray();
    }

    async Task<Batch> StageRemoteDrag(string peer, string[] ids, Action<string> status) {
        status("正在获取拖放资源…");
        return await Prepare(peer, ids, Guid.NewGuid().ToString("N")).ConfigureAwait(false);
    }

    void DragRemote(string peer, string[] ids, string token, ShellDragImage visual, Action<string> status) {
        if ((Control.MouseButtons & MouseButtons.Left) == 0 || NativeClipboard.EscapeDown) return;
        byte[] marker = WebDragFormat(token);
        using (var stop = new CancellationTokenSource()) {
            var manifest = DescribeDrag(peer, ids, stop.Token);
            var staged = new Lazy<Task<Batch>>(() => StageRemoteDrag(peer, ids, status));
            int failure = 0, destination = 0;
            Action<Exception> report = error => {
                if (Interlocked.Exchange(ref failure, 1) == 0)
                    status("未能交付拖放资源：" + error.GetBaseException().Message);
            };
            manifest.ContinueWith(task => {
                var error = task.Exception;
                if (Volatile.Read(ref destination) == 1) report(error);
            }, CancellationToken.None, TaskContinuationOptions.OnlyOnFaulted, TaskScheduler.Default);
            var data = new VirtualFileDrop(manifest, item => {
                try {
                    // No payload is fetched until the receiving OLE application
                    // requests contents after release. All streams use verified staging files.
                    Batch batch = staged.Value.GetAwaiter().GetResult();
                    string path = Path.Combine(batch.Paths[item.Slot], item.RelativePath);
                    if (item.Size >= 0 && new FileInfo(path).Length != item.Size)
                        throw new IOException("资源大小已改变，请刷新后重试。");
                    return path;
                } catch (Exception error) { report(error); throw; }
            }, marker);
            // Deliver the internal token without virtual files when dropping into
            // our WebView. Other apps keep the standard Shell formats.
            data.OfferFiles = () => {
                int target = Volatile.Read(ref destination);
                return target == 0 ? !NativeClipboard.CursorInApp() : target == 1;
            };
            remoteDragActive = true;
            bool accepted = false;
            try {
                visual.Attach(data, ids.Length, IntPtr.Zero);
                accepted = NativeClipboard.Drag(data, () => {
                    Volatile.Write(ref destination, NativeClipboard.CursorInApp() ? 2 : 1);
                    data.Commit();
                });
            } finally {
                remoteDragActive = false;
                if (!accepted || destination != 1) stop.Cancel();
                if (destination == 1 && manifest.IsFaulted) report(manifest.Exception);
            }
        }
    }

    public async Task<object> Drag(string peer, object selection, string token, ShellDragImage visual, Func<bool> sourceClosed, Action<string> status) {
        if (activeDrag != null || remoteDragActive || sourceClosed()) return null;
        var ids = Selection(peer, selection);
        if (peer != "local") {
            DragRemote(peer, ids, token, visual, status);
            return null;
        }
        var batch = ReadyDrag(peer, ids, token);
        bool held = (Control.MouseButtons & MouseButtons.Left) != 0;
        bool cancelled = false;
        using (var watch = new System.Windows.Forms.Timer { Interval = 35 }) {
            watch.Tick += delegate {
                held &= (Control.MouseButtons & MouseButtons.Left) != 0;
                cancelled |= NativeClipboard.EscapeDown;
            };
            watch.Start();
            if (batch == null) batch = await PrepareDrag(peer, ids, () => cancelled || sourceClosed());
            if (batch == null || sourceClosed() || cancelled) return null;
            using (var payload = await Encode(batch, null, () => held && !cancelled && !sourceClosed())) {
                if (sourceClosed() || cancelled || NativeClipboard.EscapeDown) return null;
                if (payload == null || !held || (Control.MouseButtons & MouseButtons.Left) == 0)
                    return new { token = batch.Id, ready = true };
                if (activeDrag != null) return null;
                watch.Stop();
                activeDrag = batch;
                bool copied;
                try { copied = payload.Drag(visual, ids.Length); }
                finally {
                    // WebView2 may post the drop after the OLE loop returns.
                    lastDrag = batch;
                    lastDragUntil = DateTime.UtcNow.AddSeconds(3);
                    activeDrag = null;
                }
                if (copied && preparedDrag == batch) preparedDrag = null;
                if (!closing()) SweepOldBatches();
                return copied ? null : (object)new { token = batch.Id };
            }
        }
    }

    public object DraggedSelection(string[] paths) {
        var batch = activeDrag ?? (DateTime.UtcNow < lastDragUntil ? lastDrag : null);
        if (batch == null || !batch.Paths.OrderBy(p => p, StringComparer.OrdinalIgnoreCase)
            .SequenceEqual(paths.OrderBy(p => p, StringComparer.OrdinalIgnoreCase), StringComparer.OrdinalIgnoreCase)) return null;
        return new { peer = batch.Peer, ids = batch.Ids };
    }

    void DeleteBatch(string path) {
        try {
            if (Directory.Exists(path) && (File.GetAttributes(cache) & FileAttributes.ReparsePoint) == 0)
                Directory.Delete(path, true);
        } catch (IOException) { } catch (UnauthorizedAccessException) { }
    }

    // File-drop consumers can keep using paths after the OLE loop and across
    // app restarts. Use the same age-based retention as clipboard file drops.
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
            var keep = new[] {pending, preparingDrag, preparedDrag == null ? null : preparedDrag.Id,
                activeDrag == null ? null : activeDrag.Id,
                lastDrag == null || DateTime.UtcNow >= lastDragUntil ? null : lastDrag.Id};
            var stale = old.Where(dir => !keep.Contains(Path.GetFileName(dir)) && !inUse.Any(path =>
                Within(path, dir) || Within(dir, path))).ToArray();
            await Task.Run(() => { foreach (string dir in stale) DeleteBatch(dir); });
        } catch (Exception) { /* Cleanup can wait when the clipboard or a file is in use. */ }
    }

    static bool Within(string path, string directory) {
        return path.Equals(directory, StringComparison.OrdinalIgnoreCase) ||
            path.StartsWith(directory.TrimEnd(Path.DirectorySeparatorChar) + Path.DirectorySeparatorChar, StringComparison.OrdinalIgnoreCase);
    }
}
