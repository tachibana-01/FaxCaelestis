using System;
using System.Collections.Concurrent;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Text;
using System.Threading;
using System.Threading.Tasks;
using System.Web.Script.Serialization;

// One private pipe pair for all windows. A browser window never owns a
// transfer and no local management API listens on a network socket.
internal sealed class ProductEngine : IDisposable {
    readonly Process process;
    readonly StreamWriter writer;
    readonly SemaphoreSlim writeLock = new SemaphoreSlim(1);
    readonly ConcurrentDictionary<long,TaskCompletionSource<object>> calls =
        new ConcurrentDictionary<long,TaskCompletionSource<object>>();
    readonly Task reader;
    string diagnostic;
    long sequence;
    volatile bool stopped;

    internal static JavaScriptSerializer Serializer() {
        return new JavaScriptSerializer { MaxJsonLength = 40 * 1024 * 1024 };
    }

    public ProductEngine(string profile) {
        string engine = Path.Combine(AppDomain.CurrentDomain.BaseDirectory, "FaxCaelestis.Service.exe");
        var start = new ProcessStartInfo(engine, "-profile \"" + profile.TrimEnd('\\') + "\"") {
            UseShellExecute = false, CreateNoWindow = true,
            RedirectStandardInput = true, RedirectStandardOutput = true, RedirectStandardError = true,
            StandardOutputEncoding = Encoding.UTF8, StandardErrorEncoding = Encoding.UTF8
        };
        process = Process.Start(start);
        process.ErrorDataReceived += delegate(object sender, DataReceivedEventArgs e) {
            if (!String.IsNullOrWhiteSpace(e.Data)) diagnostic = e.Data;
        };
        process.BeginErrorReadLine();
        writer = new StreamWriter(process.StandardInput.BaseStream, new UTF8Encoding(false));
        reader = ReadReplies();
    }

    async Task ReadReplies() {
        try {
            var json = Serializer();
            string line;
            while ((line = await process.StandardOutput.ReadLineAsync().ConfigureAwait(false)) != null) {
                var reply = json.Deserialize<Dictionary<string,object>>(line);
                TaskCompletionSource<object> pending;
                if (!calls.TryRemove(Convert.ToInt64(reply["id"]), out pending)) continue;
                object error;
                if (reply.TryGetValue("error", out error))
                    pending.TrySetException(new IOException(Convert.ToString(error)));
                else pending.TrySetResult(reply["value"]);
            }
        } catch (Exception e) { diagnostic = e.Message; }
        finally {
            stopped = true;
            foreach (var entry in calls) {
                TaskCompletionSource<object> pending;
                if (calls.TryRemove(entry.Key, out pending)) pending.TrySetException(Offline());
            }
        }
    }

    IOException Offline() { return new IOException("设备服务已停止。" + diagnostic); }

    public async Task<object> Call(string op, object args) {
        var pending = new TaskCompletionSource<object>(TaskCreationOptions.RunContinuationsAsynchronously);
        long id = Interlocked.Increment(ref sequence);
        calls[id] = pending;
        try {
            if (stopped) throw Offline();
            var line = Serializer().Serialize(new {id, op, args});
            await writeLock.WaitAsync().ConfigureAwait(false);
            try {
                if (stopped) throw Offline();
                await writer.WriteLineAsync(line).ConfigureAwait(false);
                await writer.FlushAsync().ConfigureAwait(false);
            } finally { writeLock.Release(); }
            return await pending.Task.ConfigureAwait(false);
        } finally {
            TaskCompletionSource<object> unused;
            calls.TryRemove(id, out unused);
        }
    }

    public void Dispose() {
        stopped = true;
        // EOF requests orderly cancellation, persistence and temporary RA cleanup.
        // A terminated parent also closes its pipe handles automatically.
        try { process.StandardInput.BaseStream.Close(); } catch (IOException) { }
        if (!process.WaitForExit(10000)) {
            try { process.Kill(); } catch (InvalidOperationException) { }
            process.WaitForExit();
        }
        reader.GetAwaiter().GetResult();
        process.Dispose();
    }
}
