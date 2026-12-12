using System;
using System.Collections.Generic;
using System.Collections;
using System.Diagnostics;
using System.Reflection;
using System.Security.Cryptography;
using System.Text;
using System.Drawing;
using System.IO;
using System.Linq;
using System.Threading.Tasks;
using System.Web.Script.Serialization;
using System.Windows.Forms;
using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.WinForms;

[assembly: System.Reflection.AssemblyTitle("FaxCaelestis")]
[assembly: System.Reflection.AssemblyProduct("FaxCaelestis")]
[assembly: System.Reflection.AssemblyVersion("1.6.0.0")]
[assembly: System.Reflection.AssemblyFileVersion("1.6.0.0")]
[assembly: System.Reflection.AssemblyInformationalVersion("1.6.0")]
[assembly: System.Reflection.AssemblyDescription("Windows 资源交换")]

internal static class Program {
    [STAThread]
    public static int Main(string[] args) {
        Application.EnableVisualStyles();
        Application.SetCompatibleTextRenderingDefault(false);
        bool add = args.Length > 0 && args[0] == "--add-to-ra";
        bool smoke = !add && args.Contains("--smoke");
        string profile = Environment.GetEnvironmentVariable("FAXCAELESTIS_DATA");
        if (String.IsNullOrWhiteSpace(profile))
            profile = smoke ? Path.Combine(Path.GetTempPath(), "FaxCaelestis-check-" + Guid.NewGuid().ToString("N")) :
                Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData), "FaxCaelestis", "Desktop");
        try {
            string[] paths = add ? args.Skip(1).ToArray() : null;
            if (add && !ExplorerRegistration.Valid(paths))
                throw new ArgumentException("请选择本机文件或文件夹的完整路径。");
            profile = Path.GetFullPath(profile);
            if (smoke) Environment.SetEnvironmentVariable("FAXCAELESTIS_LISTEN", "127.0.0.1:0");
            string key;
            using (var hash = SHA256.Create())
                key = "FaxCaelestis." + BitConverter.ToString(hash.ComputeHash(Encoding.UTF8.GetBytes(profile.ToUpperInvariant()))).Replace("-", "");
            bool first;
            using (var mutex = new System.Threading.Mutex(false, key, out first))
            using (var show = new System.Threading.EventWaitHandle(false, System.Threading.EventResetMode.AutoReset, key + ".Show")) {
                if (!first) {
                    if (add) ExplorerRegistration.Forward(key, paths);
                    else show.Set();
                    return 0;
                }
                Directory.CreateDirectory(profile);
                using (var engine = new ProductEngine(profile))
                using (var window = new DeviceWindow(args, profile, engine))
                using (var receiver = new ExplorerRegistration(key, window.QueueRegistration)) {
                    var handle = window.Handle;
                    var callback = System.Threading.ThreadPool.RegisterWaitForSingleObject(show, delegate {
                        try { window.BeginInvoke((Action)window.RestoreWindow); } catch (InvalidOperationException) { }
                    }, null, -1, false);
                    try {
                        if (add) {
                            // Start just the service and tray. Show() lazily initializes
                            // the main WebView when the user actually opens the rail.
                            window.FormClosed += delegate { Application.ExitThread(); };
                            window.QueueRegistration(paths);
                            Application.Run();
                        } else Application.Run(window);
                        return window.Result;
                    }
                    finally { callback.Unregister(null); }
                }
            }
        } catch (Exception e) {
            if (smoke) { Directory.CreateDirectory(profile); File.WriteAllText(Path.Combine(profile, "smoke-error.txt"), e.ToString()); }
            else MessageBox.Show((add ? "无法加入本机开放区。\n" : "无法启动 FaxCaelestis。请从完整解压的程序目录运行。\n") + e.Message, "FaxCaelestis", MessageBoxButtons.OK, MessageBoxIcon.Error);
            return 1;
        }
    }
}

internal sealed class DeviceWindow : Form {
    const string Host = "faxcaelestis.invalid";
    readonly WebView2 view = new WebView2();
    readonly NotifyIcon tray;
    readonly JavaScriptSerializer json = ProductEngine.Serializer();
    readonly ProductEngine engine;
    readonly ClipboardCoordinator clipboard;
    static readonly System.Threading.SemaphoreSlim shellPreviews = new System.Threading.SemaphoreSlim(2);
    ProductSettings preferences;
    readonly Timer deadline = new Timer();
    readonly List<string> pendingPaths = new List<string>();
    bool registering;
    readonly string profileDirectory;
    readonly bool smoke;
    readonly DeviceWindow main;
    readonly string peer;
    readonly string session;
    readonly Dictionary<string, DeviceWindow> children = new Dictionary<string,DeviceWindow>(StringComparer.Ordinal);
    readonly HashSet<string> runningSearches = new HashSet<string>();
    bool locationReady;
    string pendingLocation;
    CoreWebView2Environment environment;
    string mode;
    bool lastMaximized;
    bool checkingDesktop;
    bool quitting;
    public int Result { get; private set; }

    static readonly Dictionary<string,string> Names = new Dictionary<string,string>(StringComparer.Ordinal) {
        {"local","本机开放区"}, {"settings","设置"}, {"transfers","传输记录"}, {"access","访问权限"}, {"search","文件搜索"}
    };

    public DeviceWindow(string[] args, string profile, ProductEngine service) : this(args,null,null,profile,service) { }

    DeviceWindow(string[] args, DeviceWindow parent, string requestedPeer, string profile, ProductEngine service) {
        profileDirectory = profile;
        engine = service;
        if (parent == null) preferences = ProductSettings.Read(profile);
        main = parent ?? this;
        clipboard = parent == null ? new ClipboardCoordinator(service, profile, () => Handle, () => quitting || IsDisposed) : parent.clipboard;
        peer = requestedPeer;
        session = parent == null ? Guid.NewGuid().ToString("N") : parent.session;
        mode = parent != null || args.Contains("--work") ? "work" : args.Contains("--strip") ? "strip" : "rail";
        Text = peer == null ? "FaxCaelestis" : (Names.ContainsKey(peer) ? Names[peer] : peer.Substring(0, 12)) + " · FaxCaelestis";
        smoke = parent == null ? args.Contains("--smoke") : parent.smoke;
        StartPosition = FormStartPosition.Manual;
        ShowInTaskbar = !smoke;
        SetGeometry(mode, true);
        try { Icon = Icon.ExtractAssociatedIcon(Application.ExecutablePath); } catch (ArgumentException) { }
        if (parent == null && !smoke) {
            tray = new NotifyIcon { Icon = Icon ?? SystemIcons.Application, Text = "FaxCaelestis", ContextMenuStrip = new ContextMenuStrip() };
            tray.MouseClick += delegate(object sender, MouseEventArgs e) {
                if (e.Button == MouseButtons.Left) RestoreWindow();
            };
            tray.BalloonTipClicked += delegate { OpenPeer("local"); };
            tray.ContextMenuStrip.Items.Add("打开 FaxCaelestis", null, delegate { RestoreWindow(); });
            tray.ContextMenuStrip.Items.Add("退出", null, delegate { quitting = true; Close(); });
            tray.Visible = true;
        }
        view.Dock = DockStyle.Fill;
        view.DefaultBackgroundColor = Color.FromArgb(248, 249, 250);
        Controls.Add(view);
        Shown += Initialize;
        if (parent == null && !smoke) Shown += delegate { clipboard.SweepOldBatches(); };
        FormClosing += delegate(object sender, FormClosingEventArgs e) {
            RememberPlacement();
            if (peer == null && !smoke && !quitting && main.preferences.background && e.CloseReason == CloseReason.UserClosing) {
                e.Cancel = true;
                HideToTray();
            } else if (peer == null) {
                quitting = true;
                foreach (var child in children.Values.ToArray()) child.Close();
            }
        };
        ResizeEnd += delegate { RememberPlacement(); };
        if (peer == "search") FormClosed += delegate { CancelWindowSearches(); };
        Resize += delegate {
            if (WindowState != FormWindowState.Minimized) lastMaximized = WindowState == FormWindowState.Maximized;
        };
        deadline.Interval = 45000;
        deadline.Tick += delegate { Fail("设备窗口未能在时限内载入。"); };
    }

    static bool LocalOrigin(string url) {
        Uri uri;
        return Uri.TryCreate(url, UriKind.Absolute, out uri) && uri.Scheme == "https" &&
               uri.IsDefaultPort && uri.Host == Host && string.IsNullOrEmpty(uri.UserInfo);
    }

    static bool Tool(string key) {
        return key == "settings" || key == "transfers" || key == "access" || key == "search";
    }

    string PlacementFile(string layout) {
        return smoke ? null : Path.Combine(profileDirectory, "windows", (peer == null ? "main-" + layout : peer) + ".json");
    }

    Rectangle NormalBounds() {
        return WindowState == FormWindowState.Normal || RestoreBounds.Width <= 0 ? Bounds : RestoreBounds;
    }

    void RememberPlacement() {
        if (smoke || !IsHandleCreated) return;
        var rect = NormalBounds();
        if (rect.Width <= 0 || rect.Height <= 0) return;
        var screen = Screen.FromRectangle(rect);
        if (!rect.IntersectsWith(screen.WorkingArea)) return;
        double scale = WindowPlacement.Scale(screen);
        var area = screen.WorkingArea;
        WindowPlacement.Write(PlacementFile(mode), new WindowPlacement {
            Monitor = screen.DeviceName, Left = (int)Math.Round((rect.Left - area.Left)/scale),
            Top = (int)Math.Round((rect.Top - area.Top)/scale), Width = (int)Math.Round(rect.Width/scale),
            Height = (int)Math.Round(rect.Height/scale),
            Maximized = WindowState == FormWindowState.Maximized || (WindowState == FormWindowState.Minimized && lastMaximized)
        });
    }

    Size ApplyLimits(string next, Rectangle area, double scale) {
        bool child = peer != null;
        bool strip=next=="strip", rail=next=="rail";
        Func<int,int> px = n => (int)Math.Round(n*scale);
        int w = child ? 940 : strip ? 920 : rail ? 310 : 1320;
        int h = child ? 710 : strip ? 195 : rail ? 540 : 850;
        var min = new Size(px(child?560:strip?420:rail?240:850), px(child?390:strip?155:rail?310:550));
        MinimumSize=Size.Empty;
        MaximumSize=Size.Empty;
        MinimumSize=new Size(Math.Min(area.Width,min.Width),Math.Min(area.Height,min.Height));
        if (strip || rail) MaximumSize=new Size(Math.Min(area.Width,px(strip?950:450)), strip?Math.Min(area.Height,px(205)):area.Height);
        MaximizeBox = !strip && !rail;
        return new Size(Math.Min(area.Width,px(w)),Math.Min(area.Height,px(h)));
    }

    void SetGeometry(string next, bool initial) {
        if (!initial) RememberPlacement();
        var saved = WindowPlacement.Read(PlacementFile(next));
        var screen = saved == null ? null : Screen.AllScreens.FirstOrDefault(s => s.DeviceName == saved.Monitor);
        if (screen == null) screen = peer != null ? Screen.FromRectangle(main.NormalBounds()) :
            initial ? Screen.FromPoint(Cursor.Position) : Screen.FromRectangle(NormalBounds());
        var area = screen.WorkingArea;
        double scale = WindowPlacement.Scale(screen);
        if (WindowState != FormWindowState.Normal) WindowState = FormWindowState.Normal;
        var size = ApplyLimits(next, area, scale);
        Rectangle rect;
        if (saved != null) rect = saved.OnScreen(area, scale);
        else if (peer != null) {
            var open = main.children.Values.Where(c => !c.IsDisposed).Select(c => c.NormalBounds()).ToArray();
            rect = WindowPlacement.NewChild(area, main.NormalBounds(), main.mode == "rail", size, MinimumSize, open, (int)Math.Round(28 * scale));
        } else {
            int x = next == "rail" ? area.Left + (int)Math.Round(16 * scale) : area.Left + (area.Width - size.Width)/2;
            int y = next == "rail" ? area.Top + (int)Math.Round(28 * scale) : area.Top + (area.Height - size.Height)/2;
            rect = new Rectangle(new Point(x, y), size);
        }
        rect = WindowPlacement.Fit(rect, area, MinimumSize, MaximumSize);
        if (smoke) rect.Location = new Point(-12000, -12000);
        Bounds = rect;
        mode=next;
        lastMaximized = saved != null && saved.Maximized && MaximizeBox;
        if (lastMaximized) WindowState = FormWindowState.Maximized;
    }

    protected override void WndProc(ref Message m) {
        base.WndProc(ref m);
        if (!smoke && !checkingDesktop && IsHandleCreated && !Disposing && !IsDisposed &&
            (m.Msg == 0x007E || m.Msg == 0x02E0 || (m.Msg == 0x001A && m.WParam.ToInt32() == 47))) {
            checkingDesktop = true;
            BeginInvoke((Action)delegate {
                checkingDesktop = false;
                if (!IsDisposed && !Disposing) FitDesktop();
            });
        }
    }

    void FitDesktop() {
        if (smoke || WindowState == FormWindowState.Minimized) return;
        var rect = NormalBounds();
        var screen = Screen.FromRectangle(rect);
        ApplyLimits(mode, screen.WorkingArea, WindowPlacement.Scale(screen));
        if (WindowState == FormWindowState.Normal)
            Bounds = WindowPlacement.Fit(rect, screen.WorkingArea, MinimumSize, MaximumSize);
    }

    void AnnounceLayout() {
        if (view.CoreWebView2!=null && peer==null)
            view.CoreWebView2.PostWebMessageAsJson(json.Serialize(new {type="layout",mode=mode}));
    }

    void AnnounceOpenPeers() {
        if (!quitting && view.CoreWebView2 != null)
            view.CoreWebView2.PostWebMessageAsJson(json.Serialize(new { type="openPeers", peers=children.Keys.Where(k => !Tool(k)).ToArray() }));
    }

    void OpenPeer(string key, string location = null) {
        if (key == null || quitting || IsDisposed) return;
        if (!Names.ContainsKey(key) && (key.Length != 64 || !key.All(c => (c >= '0' && c <= '9') || (c >= 'a' && c <= 'f'))))
            throw new ArgumentException("设备身份无效。");
        DeviceWindow child;
        if(children.TryGetValue(key,out child) && !child.IsDisposed) {
            child.RestoreWindow();
        } else {
            child=new DeviceWindow(new string[0],this,key,profileDirectory,engine);
            children[key]=child;
            child.FormClosed+=delegate {children.Remove(key); AnnounceOpenPeers();};
            // Independent top-level windows retain their own visibility and size.
            child.Show();
            AnnounceOpenPeers();
        }
        if (location != null) {
            child.pendingLocation = location;
            child.DeliverLocation();
        }
    }

    void DeliverLocation() {
        if (!locationReady || pendingLocation == null || view.CoreWebView2 == null) return;
        var message = peer == "search" ? (object)new { type="searchQuery",query=pendingLocation } : new { type="locate",path=pendingLocation };
        view.CoreWebView2.PostWebMessageAsJson(json.Serialize(message));
        pendingLocation = null;
    }

    async void CancelWindowSearches() {
        if (main.quitting || runningSearches.Count == 0) return;
        try {
            await Task.WhenAll(runningSearches.ToArray().Select(id => engine.Call("cancelSearch",new {searchId=id})));
        } catch (Exception) { /* The service also cancels its work when its parent exits. */ }
    }

    async void Initialize(object sender, EventArgs e) {
        try {
            if (smoke && peer==null) deadline.Start();
            string assets = Path.Combine(AppDomain.CurrentDomain.BaseDirectory, "ui");
            if (!File.Exists(Path.Combine(assets, "index.html"))) throw new FileNotFoundException("缺少程序资源 ui/index.html。");
            string profile = Path.Combine(profileDirectory, "webview");
            var env = main.environment ?? await CoreWebView2Environment.CreateAsync(null, profile);
            if (IsDisposed || Disposing) return;
            environment = env;
            await view.EnsureCoreWebView2Async(env);
            if (IsDisposed || Disposing) return;
            var core = view.CoreWebView2;
            core.Settings.AreDevToolsEnabled = false;
            // F5 and F7 belong to the file manager. Keep normal text editing
            // and clipboard keys while disabling browser reload/caret shortcuts.
            core.Settings.AreBrowserAcceleratorKeysEnabled = false;
            core.Settings.AreDefaultContextMenusEnabled = false;
            core.Settings.IsStatusBarEnabled = false;
            core.Settings.IsZoomControlEnabled = false;
            core.Settings.IsGeneralAutofillEnabled = false;
            core.Settings.IsPasswordAutosaveEnabled = false;
            core.Settings.AreHostObjectsAllowed = false;
            core.Settings.IsWebMessageEnabled = true;
            core.SetVirtualHostNameToFolderMapping(Host, assets, CoreWebView2HostResourceAccessKind.DenyCors);
            core.NavigationStarting += delegate(object s, CoreWebView2NavigationStartingEventArgs a) {
                if (!LocalOrigin(a.Uri)) a.Cancel = true;
                else locationReady = false;
            };
            core.NewWindowRequested += delegate(object s, CoreWebView2NewWindowRequestedEventArgs a) { a.Handled = true; };
            core.WindowCloseRequested += delegate { Close(); };
            core.DownloadStarting += delegate(object s, CoreWebView2DownloadStartingEventArgs a) { a.Cancel = true; };
            core.PermissionRequested += delegate(object s, CoreWebView2PermissionRequestedEventArgs a) {
                // Normal Ctrl+V delivers a paste event. The renderer does not
                // need programmatic clipboard access.
                a.SavesInProfile = false;
                a.State = CoreWebView2PermissionState.Deny;
            };
            core.AddWebResourceRequestedFilter("*", CoreWebView2WebResourceContext.All);
            core.WebResourceRequested += delegate(object s, CoreWebView2WebResourceRequestedEventArgs a) {
                var uri = a.Request.Uri;
                if (!LocalOrigin(uri) && !uri.StartsWith("data:image/",StringComparison.OrdinalIgnoreCase) &&
                    !uri.StartsWith("blob:https://"+Host+"/",StringComparison.OrdinalIgnoreCase)) {
                    a.Response = env.CreateWebResourceResponse(new MemoryStream(), 403, "Forbidden", "Content-Type: text/plain");
                }
            };
            using (var stream = Assembly.GetExecutingAssembly().GetManifestResourceStream("FaxCaelestis.NativeBridge.js"))
            using (var reader = new StreamReader(stream))
                await core.AddScriptToExecuteOnDocumentCreatedAsync(reader.ReadToEnd());
            core.WebMessageReceived += MessageReceived;
            core.NavigationCompleted += Loaded;
            string query = "?session="+session+"&layout="+mode;
            if(peer!=null)query+="&window="+(Tool(peer)?"tool":"peer")+"&peer="+Uri.EscapeDataString(peer);
            core.Navigate("https://" + Host + "/index.html"+query);
        } catch (Exception ex) { if (!IsDisposed && !Disposing) Fail("无法打开设备窗口。请检查 Microsoft Edge WebView2 Runtime 和程序文件。\n" + ex.Message); }
    }

    async void Loaded(object sender, CoreWebView2NavigationCompletedEventArgs e) {
        if (!e.IsSuccess) { Fail("页面载入失败：" + e.WebErrorStatus.ToString()); return; }
        if (peer == null) { AnnounceLayout(); AnnounceOpenPeers(); }
        if (!smoke || peer != null) return;
        try {
            await view.CoreWebView2.ExecuteScriptAsync(
                "FaxNative.call('snapshot').then(s => window.__verifiedIdentity = s.local.id)");
            await WaitForUi(this, "typeof window.__verifiedIdentity==='string' && window.__verifiedIdentity.length===64 && !!document.querySelector('.db-roster,#pane-local')");
            OpenPeer("local");
            var local = children["local"];
            await WaitForUi(local, "!!document.querySelector('#pane-local')");
            HideToTray();
            if (Visible || !local.Visible) throw new InvalidOperationException("托盘状态下资源窗口未保持打开。");
            RestoreWindow();
            local.Close();
            await engine.Call("snapshot", new {});
            quitting = true;
            Close();
        } catch (Exception ex) { Fail(ex.Message); }
    }

    static async Task WaitForUi(DeviceWindow window, string expression) {
        for (int i=0;i<120;i++) {
            if (!window.IsDisposed && window.view.CoreWebView2 != null &&
                await window.view.CoreWebView2.ExecuteScriptAsync(expression) == "true") return;
            await Task.Delay(100);
        }
        throw new InvalidOperationException("设备窗口未显示已认证身份或本机开放区。");
    }

    static string Field(Dictionary<string,object> fields, string key) {
        object value;
        return fields.TryGetValue(key,out value) ? value as string : null;
    }

    void DragStatus(string message) {
        try {
            BeginInvoke((Action)delegate {
                if (!IsDisposed && !Disposing && !main.quitting && view.CoreWebView2 != null)
                    view.CoreWebView2.PostWebMessageAsJson(json.Serialize(new {type="dragStatus", message}));
            });
        } catch (InvalidOperationException) { /* The source window has closed. */ }
    }

    async Task<object> Dispatch(string op, Dictionary<string,object> args) {
        switch (op) {
            case "clipboardCopy":
                object ids, content;
                args.TryGetValue("ids", out ids);
                return await clipboard.Copy(Field(args,"peer"), ids, args.TryGetValue("asContent",out content) && Object.Equals(content,true));
            case "clipboardReference": return clipboard.ReadReference();
            case "dragResources":
                if (smoke) return null;
                object dragIds, dragDirectory;
                args.TryGetValue("ids", out dragIds);
                // Start the OLE modal loop after leaving the WebView callback.
                await Task.Yield();
                var visual = new ShellDragImage(Handle, Field(args,"visualName"),
                    args.TryGetValue("visualDirectory", out dragDirectory) && Object.Equals(dragDirectory, true),
                    Field(args,"visualThumbnail"));
                return await clipboard.Drag(Field(args,"peer"), dragIds, Field(args,"token"), visual,
                    () => IsDisposed || Disposing || main.quitting, DragStatus);
            case "clipboardPrepare": case "clipboardCancel":
                throw new ArgumentException("请选择要复制的资源。");
            case "settings": return main.preferences;
            case "saveSettings":
                main.preferences = main.preferences.Save(profileDirectory,args);
                return main.preferences;
            case "openWindow": main.OpenPeer(Field(args,"peer")); return null;
            case "openSearch":
                main.OpenPeer("search",Field(args,"query") ?? "");
                return null;
            case "locateResource":
                string targetPeer = Field(args,"peer"), logicalPath = Field(args,"path");
                if (peer != "search" || String.IsNullOrEmpty(targetPeer) || Tool(targetPeer) || String.IsNullOrEmpty(logicalPath))
                    throw new ArgumentException("请选择有效的搜索结果。");
                main.OpenPeer(targetPeer,logicalPath);
                return null;
            case "locationReady":
                locationReady = true;
                DeliverLocation();
                return null;
            case "search":
                string searchId = Field(args,"searchId");
                if (peer != "search" || String.IsNullOrEmpty(searchId) || !runningSearches.Add(searchId))
                    throw new ArgumentException("搜索请求无效。");
                try { return await engine.Call(op,args); }
                finally { runningSearches.Remove(searchId); }
            case "windowTitle":
                string title = Field(args,"title");
                if (peer != null && !String.IsNullOrWhiteSpace(title) && title.Length <= 160) Text = title + " · FaxCaelestis";
                return null;
            case "layout":
                string next = Field(args,"mode");
                if (peer == null && (next=="work" || next=="strip" || next=="rail") && mode!=next) {
                    SetGeometry(next,false); AnnounceLayout();
                }
                return null;
            case "hide": main.HideToTray(); return null;
            case "exit": main.quitting = true; main.BeginInvoke((Action)main.Close); return null;
            case "explorerStatus": return ExplorerMenu.Status();
            case "explorerToggle":
                if (smoke || !(peer == "settings" || (peer == null && mode == "work"))) throw new InvalidOperationException("请从设置中操作。");
                return await Task.Run(() => ExplorerMenu.Configure(Field(args, "mode")));
            case "pickFiles":
                using (var dialog = new OpenFileDialog { Multiselect=true, Title="登记到本机开放区", Filter="所有文件 (*.*)|*.*", RestoreDirectory=true })
                    return !smoke && dialog.ShowDialog(this)==DialogResult.OK ? dialog.FileNames : new string[0];
            case "pickFolder":
                if (smoke) return "";
                // Leave the WebView2 message callback before entering the Shell's modal loop.
                await Task.Yield();
                return IsDisposed || Disposing ? "" : ShellFolderPicker.Show(Handle);
            case "fetch":
                if (String.IsNullOrWhiteSpace(Field(args,"destination"))) args["destination"] = main.preferences.destination;
                break;
            case "preview":
                var preview = await engine.Call(op,args) as Dictionary<string,object>;
                if (preview == null || Field(preview,"kind") != "shell") return preview;
                string source = Field(preview,"sourcePath");
                if (Field(args,"peer") != "local" || String.IsNullOrEmpty(source) || !ResourceThumbnail.Supports(source))
                    return new {kind="unsupported"};
                await shellPreviews.WaitAsync();
                try {
                    var image = await Task.Run(() => ResourceThumbnail.ForFile(source));
                    if (!String.IsNullOrEmpty(image)) return new {kind="image",data=image};
                    return new {kind="unsupported"};
                } finally { shellPreviews.Release(); }
            case "reveal":
                var jobs = await engine.Call("tasks",new {}) as IEnumerable;
                if (jobs!=null) foreach (var job in jobs) {
                    var row=job as Dictionary<string,object>;
                    if (row==null || Field(row,"id")!=Field(args,"id") || Field(row,"status")!="completed") continue;
                    string target=Field(row,"destination");
                    if (!File.Exists(target) && !Directory.Exists(target)) break;
                    Process.Start(new ProcessStartInfo(Path.Combine(Environment.GetFolderPath(Environment.SpecialFolder.Windows),"explorer.exe"),
                        "/select,\"" + target + "\"") {UseShellExecute=false});
                    return null;
                }
                throw new FileNotFoundException("已接收的文件已移动，或任务尚未完成。");
        }
        return await engine.Call(op,args);
    }

    void Broadcast(string op) {
        var message = json.Serialize(new {type="changed",op});
        foreach (var window in main.children.Values.Concat(new[]{main}).ToArray())
            if (!window.IsDisposed && window.view.CoreWebView2 != null) window.view.CoreWebView2.PostWebMessageAsJson(message);
    }

    internal bool QueueRegistration(string[] paths) {
        if (quitting || IsDisposed || Disposing) return false;
        pendingPaths.AddRange(paths);
        if (!registering) {
            registering = true;
            BeginInvoke((Action)RegisterFromExplorer);
        }
        return true;
    }

    async void RegisterFromExplorer() {
        int total = 0, failed = 0;
        string reason = null;
        while (!quitting && pendingPaths.Count > 0) {
            var paths = pendingPaths.Distinct(StringComparer.OrdinalIgnoreCase).ToArray();
            pendingPaths.Clear();
            total += paths.Length;
            try { await engine.Call("register", new { paths }); continue; }
            catch (Exception error) {
                if (paths.Length == 1) { failed++; reason = error.Message; continue; }
            }
            // Registration is idempotent. A batch can stop at a missing file;
            // only then retry individually so later items are not lost.
            foreach (string path in paths) {
                if (quitting) break;
                try { await engine.Call("register", new { paths = new[] { path } }); }
                catch (Exception itemError) { failed++; reason = itemError.Message; }
            }
        }
        registering = false;
        if (quitting || IsDisposed) return;
        if (total > failed) Broadcast("register");
        string text = failed == 0 ? total + " 项已在本机开放区，点击查看。" :
            total + " 项中有 " + failed + " 项未能登记。\n" + reason;
        if (tray != null) tray.ShowBalloonTip(3500, "FaxCaelestis", text,
            failed == 0 ? ToolTipIcon.Info : ToolTipIcon.Warning);
    }

    static readonly HashSet<string> Changes = new HashSet<string> {
        "register","remove","temp","setPolicy","setList","setPinned","forget","alias","connect","medium","password",
        "fetch","pause","resume","discard","historyClear","saveSettings"
    };

    async void MessageReceived(object sender, CoreWebView2WebMessageReceivedEventArgs e) {
        if (!LocalOrigin(e.Source) || main.quitting) return;
        object id = null, value = null;
        string error = null, changedOp = null;
        try {
            var msg = json.Deserialize<Dictionary<string,object>>(e.WebMessageAsJson);
            if (msg == null) return;
            string type=Field(msg,"type");
            if (type != "rpc") {
                if (type=="layout" || type=="windowTitle") await Dispatch(type,msg);
                else if (type=="openPeer") main.OpenPeer(Field(msg,"peer"));
                else if (type=="hideToTray") main.HideToTray();
                return;
            }
            if (!msg.TryGetValue("id",out id)) return;
            string op = Field(msg,"op");
            object args;
            if (!msg.TryGetValue("args",out args) || !(args is Dictionary<string,object>)) throw new ArgumentException("请求参数无效。");
            if (op == "registerDropped") {
                if ((peer != null && peer != "local") || e.AdditionalObjects == null) throw new IOException("请在本机开放区登记文件。");
                string[] paths = e.AdditionalObjects.Select(obj => {
                    var file = obj as CoreWebView2File;
                    var info = obj as FileInfo;
                    return file != null ? file.Path : info != null ? info.FullName : null;
                }).ToArray();
                if (paths.Length==0 || paths.Any(String.IsNullOrEmpty)) throw new IOException("请用添加按钮选择本机文件。");
                var selection = clipboard.DraggedSelection(paths);
                if (selection != null) {
                    value = new { nativeDrag = selection };
                    op = null;
                } else {
                    args = new Dictionary<string,object> { {"paths",paths} };
                    op = "register";
                }
            }
            if (op != null) {
                if (Changes.Contains(op)) changedOp = op;
                value = await Dispatch(op,(Dictionary<string,object>)args);
            }
        } catch (Exception ex) { error = ex.Message; }
        // A batch may have saved earlier entries before a later one failed.
        if (changedOp != null && !main.quitting) Broadcast(changedOp);
        if (id != null && !IsDisposed && !Disposing && view.CoreWebView2 != null)
            view.CoreWebView2.PostWebMessageAsJson(json.Serialize(new {type="reply",id,value,error}));
    }

    public void RestoreWindow() {
        bool restoring = !Visible || WindowState == FormWindowState.Minimized;
        if (!Visible) {
            Show();
            SetViewMemory(false);
        }
        if (WindowState == FormWindowState.Minimized)
            WindowState = lastMaximized && MaximizeBox ? FormWindowState.Maximized : FormWindowState.Normal;
        if (restoring) FitDesktop();
        if (!smoke) Activate();
    }

    void HideToTray() {
        Hide();
        SetViewMemory(true);
    }

    void SetViewMemory(bool low) {
        var core = view.CoreWebView2;
        if (core == null) return;
        try {
            core.MemoryUsageTargetLevel = low ? CoreWebView2MemoryUsageTargetLevel.Low : CoreWebView2MemoryUsageTargetLevel.Normal;
        } catch (NotImplementedException) { } // Older Evergreen runtimes still receive the visibility change.
    }

    void Fail(string message) {
        deadline.Stop();
        Result = 1;
        if (smoke) {
            try {
                Directory.CreateDirectory(profileDirectory);
                File.WriteAllText(Path.Combine(profileDirectory, "smoke-error.txt"),message);
            } catch (IOException) { }
        } else {
            MessageBox.Show(this, message, Text, MessageBoxButtons.OK, MessageBoxIcon.Error);
        }
        quitting = true;
        Close();
    }

    protected override void Dispose(bool disposing) {
        if (disposing && !IsDisposed) {
            deadline.Dispose();
            if (tray != null) {
                tray.Visible = false;
                tray.ContextMenuStrip.Dispose();
                tray.Dispose();
            }
        }
        base.Dispose(disposing);
    }
}
