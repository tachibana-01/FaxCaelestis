package dev.faxcaelestis.android;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.*;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.content.pm.ApplicationInfo;
import android.content.res.Configuration;
import android.graphics.Color;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.IBinder;
import android.os.PowerManager;
import android.provider.Settings;
import android.webkit.JavascriptInterface;
import android.util.Base64;
import java.io.*;
import java.util.*;
import java.util.concurrent.*;
import org.json.*;
import android.view.DisplayCutout;
import android.view.View;
import android.view.Window;
import android.view.WindowInsets;
import android.view.WindowManager;
import android.view.ActionMode;
import android.view.Menu;
import android.view.MenuItem;
import android.view.inputmethod.EditorInfo;
import android.view.inputmethod.InputConnection;
import android.view.inputmethod.InputConnectionWrapper;
import android.view.inputmethod.InputContentInfo;
import android.view.inputmethod.InputMethodManager;
import android.graphics.Rect;
import android.widget.Toast;
import android.webkit.WebResourceRequest;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.FrameLayout;
import android.window.OnBackInvokedDispatcher;

public final class MainActivity extends Activity {
    private static final String REPOSITORY_URL = "https://github.com/tachibana-01/FaxCaelestis";
    private WebView view;
    private Photos photos;
    private final ExecutorService workers=Executors.newFixedThreadPool(8);
    private CompletableFuture<EngineService> engine=new CompletableFuture<>();
    private CompletableFuture<Intent> choosing;
    private boolean bound;
    private volatile boolean composerFocused;
    private volatile long editorRevision;
    private final java.util.concurrent.atomic.AtomicBoolean receivingKeyboardImage = new java.util.concurrent.atomic.AtomicBoolean();
    private final ServiceConnection connection=new ServiceConnection() {
        @Override public void onServiceConnected(ComponentName name,IBinder value){engine.complete(((EngineService.LocalBinder)value).service());}
        @Override public void onServiceDisconnected(ComponentName name){engine=new CompletableFuture<>();}
    };
    private static final int SURFACE = Color.rgb(243, 246, 252);

    @Override public void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        photos=new Photos(this);
        Window window = getWindow();
        window.setStatusBarColor(Color.TRANSPARENT);
        window.setNavigationBarColor(Color.TRANSPARENT);
        if (Build.VERSION.SDK_INT >= 29) window.setNavigationBarContrastEnforced(false);
        if (Build.VERSION.SDK_INT >= 30) window.setDecorFitsSystemWindows(false);
        if (Build.VERSION.SDK_INT >= 28) {
            WindowManager.LayoutParams params = window.getAttributes();
            params.layoutInDisplayCutoutMode = WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES;
            window.setAttributes(params);
        }
        window.getDecorView().setSystemUiVisibility(View.SYSTEM_UI_FLAG_LAYOUT_STABLE
                | View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN | View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION
                | View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR | View.SYSTEM_UI_FLAG_LIGHT_NAVIGATION_BAR);
        FrameLayout frame = new FrameLayout(this);
        frame.setBackgroundColor(SURFACE);
        frame.setOnApplyWindowInsetsListener(MainActivity::applyInsets);
        view = new ComposerWebView();
        view.setBackgroundColor(SURFACE);
        view.setHorizontalScrollBarEnabled(false);
        WebSettings settings = view.getSettings();
        settings.setJavaScriptEnabled(true);
        settings.setDomStorageEnabled(true);
        settings.setAllowFileAccess(false); // Packaged android_asset files remain available.
        settings.setAllowContentAccess(false);
        settings.setBlockNetworkLoads(true);
        settings.setAllowFileAccessFromFileURLs(false);
        settings.setAllowUniversalAccessFromFileURLs(false);
        settings.setMixedContentMode(WebSettings.MIXED_CONTENT_NEVER_ALLOW);
        settings.setTextZoom(Math.round(getResources().getConfiguration().fontScale * 100));
        WebView.setWebContentsDebuggingEnabled((getApplicationInfo().flags & ApplicationInfo.FLAG_DEBUGGABLE) != 0);
        view.setWebViewClient(new WebViewClient() {
            @Override public boolean shouldOverrideUrlLoading(WebView sender, WebResourceRequest request) { return true; }
        });
        view.addJavascriptInterface(new Pipe(),"AndroidPipe");
        frame.addView(view, FrameLayout.LayoutParams.MATCH_PARENT, FrameLayout.LayoutParams.MATCH_PARENT);
        setContentView(frame);
        frame.requestApplyInsets();
        if (Build.VERSION.SDK_INT >= 33) {
            getOnBackInvokedDispatcher().registerOnBackInvokedCallback(OnBackInvokedDispatcher.PRIORITY_DEFAULT, this::handleBack);
        }
        Intent service=new Intent(this,EngineService.class);
        startForegroundService(service);bound=bindService(service,connection,BIND_AUTO_CREATE);
        view.loadUrl(Uri.parse("file:///android_asset/index.html").buildUpon().appendQueryParameter("model",EngineService.model(this)).build().toString());
        if(Build.VERSION.SDK_INT>=33 && checkSelfPermission(android.Manifest.permission.POST_NOTIFICATIONS)!=PackageManager.PERMISSION_GRANTED
                && !getPreferences(0).getBoolean("notificationRequested",false)){
            getPreferences(0).edit().putBoolean("notificationRequested",true).apply();
            requestPermissions(new String[]{android.Manifest.permission.POST_NOTIFICATIONS},113);
        }
    }

    private static WindowInsets applyInsets(View root, WindowInsets insets) {
        if (Build.VERSION.SDK_INT >= 30) {
            android.graphics.Insets safe = insets.getInsets(WindowInsets.Type.systemBars()
                    | WindowInsets.Type.displayCutout() | WindowInsets.Type.ime());
            root.setPadding(safe.left, safe.top, safe.right, safe.bottom);
            return WindowInsets.CONSUMED;
        }
        int left = insets.getSystemWindowInsetLeft(), right = insets.getSystemWindowInsetRight();
        int top = insets.getSystemWindowInsetTop(), bottom = insets.getSystemWindowInsetBottom();
        if (Build.VERSION.SDK_INT >= 28) {
            DisplayCutout cutout = insets.getDisplayCutout();
            if (cutout != null) {
                left = Math.max(left, cutout.getSafeInsetLeft());
                right = Math.max(right, cutout.getSafeInsetRight());
                top = Math.max(top, cutout.getSafeInsetTop());
                bottom = Math.max(bottom, cutout.getSafeInsetBottom());
            }
        }
        root.setPadding(left, top, right, bottom);
        return insets.consumeSystemWindowInsets();
    }

    @Override public void onConfigurationChanged(Configuration config) {
        super.onConfigurationChanged(config);
        view.getSettings().setTextZoom(Math.round(config.fontScale * 100));
        view.getRootView().requestApplyInsets();
    }

    @Override public void onBackPressed() { handleBack(); }

    private void handleBack() {
        view.evaluateJavascript("Boolean(window.FaxApp && window.FaxApp.back())", result -> {
            if ("true".equals(result) || isFinishing() || isDestroyed()) return;
            if (Build.VERSION.SDK_INT >= 31 && isTaskRoot()) moveTaskToBack(false);
            else finishAfterTransition();
        });
    }
    private final class ComposerWebView extends WebView {
        ComposerWebView() { super(MainActivity.this); }

        @Override public InputConnection onCreateInputConnection(EditorInfo editor) {
            InputConnection original = super.onCreateInputConnection(editor);
            if (original == null || !composerFocused) return original;
            editor.contentMimeTypes = new String[]{"image/png", "image/jpeg", "image/webp", "image/gif"};
            return new InputConnectionWrapper(original, false) {
                @Override public boolean commitContent(InputContentInfo item, int flags, Bundle opts) {
                    if (!composerFocused || item == null || item.getContentUri() == null
                            || !"content".equals(item.getContentUri().getScheme())
                            || !item.getDescription().hasMimeType("image/*")) {
                        return super.commitContent(item, flags, opts);
                    }
                    if (!receivingKeyboardImage.compareAndSet(false, true)) return false;
                    boolean grant = (flags & INPUT_CONTENT_GRANT_READ_URI_PERMISSION) != 0;
                    boolean acquired = false;
                    long revision = editorRevision;
                    try {
                        if (grant) { item.requestPermission(); acquired = true; }
                        workers.execute(() -> {
                            try {
                                JSONObject image = picture(item.getContentUri());
                                String script = "if(window.MobileComposer?.acceptsPaste())window.MobileComposer.acceptImage("
                                        + image.toString() + ")";
                                runOnUiThread(() -> {
                                    if (editorRevision == revision && composerFocused && !isDestroyed() && !isFinishing())
                                        view.evaluateJavascript(script, null);
                                });
                            } catch (Exception error) {
                                runOnUiThread(() -> {
                                    if (!isDestroyed() && !isFinishing() && editorRevision == revision)
                                        Toast.makeText(MainActivity.this, PlatformSocket.message(error), Toast.LENGTH_SHORT).show();
                                });
                            } finally {
                                if (grant) releaseKeyboardGrant(item);
                                receivingKeyboardImage.set(false);
                            }
                        });
                        return true;
                    } catch (RuntimeException error) {
                        if (acquired) releaseKeyboardGrant(item);
                        receivingKeyboardImage.set(false);
                        return false;
                    }
                }
            };
        }

        private void releaseKeyboardGrant(InputContentInfo item) {
            try { item.releasePermission(); }
            catch (RuntimeException ignored) { /* The input method or its provider may have gone away. */ }
        }

        @Override public ActionMode startActionMode(ActionMode.Callback callback, int type) {
            if (!composerFocused || type != ActionMode.TYPE_FLOATING) return super.startActionMode(callback, type);
            return super.startActionMode(new ActionMode.Callback2() {
                @Override public boolean onCreateActionMode(ActionMode mode, Menu menu) {return callback.onCreateActionMode(mode, menu);}
                @Override public boolean onPrepareActionMode(ActionMode mode, Menu menu) {return callback.onPrepareActionMode(mode, menu);}
                @Override public void onDestroyActionMode(ActionMode mode) {callback.onDestroyActionMode(mode);}
                @Override public void onGetContentRect(ActionMode mode, View host, Rect out) {
                    if (callback instanceof ActionMode.Callback2)
                        ((ActionMode.Callback2) callback).onGetContentRect(mode, host, out);
                    else super.onGetContentRect(mode, host, out);
                }
                @Override public boolean onActionItemClicked(ActionMode mode, MenuItem item) {
                    // Chromium and OEMs may supply a private menu ID for the platform paste label.
                    boolean paste = item.getItemId() == android.R.id.paste
                            || getResources().getString(android.R.string.paste).contentEquals(item.getTitle() == null ? "" : item.getTitle());
                    if (paste && composerFocused) {
                        ClipboardManager clipboard = getSystemService(ClipboardManager.class);
                        ClipDescription desc = clipboard == null ? null : clipboard.getPrimaryClipDescription();
                        if (desc != null && desc.hasMimeType("image/*")) {
                            view.evaluateJavascript("if(window.MobileComposer?.acceptsPaste())window.MobileComposer.paste()", null);
                            mode.finish();
                            return true;
                        }
                    }
                    return callback.onActionItemClicked(mode, item);
                }
            }, type);
        }
    }
    public final class Pipe {
        @JavascriptInterface public void composerFocus(boolean focused) {
            if (composerFocused == focused) return;
            composerFocused = focused;
            editorRevision++;
            runOnUiThread(() -> {
                if (!isDestroyed() && !isFinishing() && view.hasFocus() && composerFocused == focused) {
                    InputMethodManager keyboard = getSystemService(InputMethodManager.class);
                    if (keyboard != null && keyboard.isActive(view)) keyboard.restartInput(view);
                }
            });
        }
        @JavascriptInterface public void post(String json){
            if (workers.isShutdown())return;
            workers.execute(()->{
                long id=0;JSONObject result=new JSONObject();
                try{
                    JSONObject message=new JSONObject(json);id=message.getLong("id");
                    JSONObject args=message.optJSONObject("args");if(args==null)args=new JSONObject();
                    result.put("value",dispatch(message.getString("op"),args));
                }catch(Exception e){
                    Throwable cause=e;
                    while(cause instanceof ExecutionException && cause.getCause()!=null)cause=cause.getCause();
                    try{result.put("error",PlatformSocket.message(cause));}catch(JSONException ignored){}
                }
                try{result.put("id",id);}catch(JSONException ignored){}
                runOnUiThread(()->{
                    if(!isFinishing() && !isDestroyed())view.evaluateJavascript("window.FaxNative.reply("+JSONObject.quote(result.toString())+")",null);
                });
            });
        }
    }
    private JSONObject appInfo() throws Exception {
        PackageInfo info = getPackageManager().getPackageInfo(getPackageName(), 0);
        long code = Build.VERSION.SDK_INT >= 28 ? info.getLongVersionCode() : info.versionCode;
        return new JSONObject().put("versionName", info.versionName).put("versionCode", code)
            .put("repositoryUrl", REPOSITORY_URL).put("license", "MIT");
    }

    private JSONObject licenseNotice(String name, String asset) throws Exception {
        StringBuilder text = new StringBuilder();
        try (Reader reader = new InputStreamReader(getAssets().open("licenses/" + asset), java.nio.charset.StandardCharsets.UTF_8)) {
            char[] buffer = new char[2048];
            int read;
            while ((read = reader.read(buffer)) != -1) text.append(buffer, 0, read);
        }
        return new JSONObject().put("name", name).put("text", text.toString());
    }

    private Object dispatch(String op,JSONObject args) throws Exception {
        switch (op) {
            case "isBatteryExempt": return isBatteryExempt();
            case "openBatteryExemptionSettings": return onUi(() -> {
                openBatteryExemptionSettings();
                return true;
            });
            case "appInfo": return appInfo();
            case "licenses":
                return new JSONArray().put(licenseNotice("FaxCaelestis · MIT", "FaxCaelestis-LICENSE.txt"))
                    .put(licenseNotice("Go · BSD-3-Clause", "Go-LICENSE.txt"))
                    .put(licenseNotice("golang.org/x/sys · BSD-3-Clause", "Go-sys-LICENSE.txt"));
            case "openRepository":
                return onUi(() -> {
                    try {
                        startActivity(new Intent(Intent.ACTION_VIEW, Uri.parse(REPOSITORY_URL)).addCategory(Intent.CATEGORY_BROWSABLE));
                    } catch (ActivityNotFoundException e) {
                        throw new IOException("未找到可以打开 GitHub 的应用", e);
                    }
                    return true;
                });
        }
        EngineService service=engine.get(15,TimeUnit.SECONDS);
        switch(op){
            case "pickFiles":case "pickFolder":return register(service,op.equals("pickFolder"));
            case "pickPhotos":{
                String usage=args.getString("usage");
                boolean stored="register".equals(usage);
                if(!stored && !"temp".equals(usage) && !"draft".equals(usage))throw new IOException("未知图片操作");
                Intent result=pick(photos.pickers(stored));
                if(result==null)return new JSONArray();
                return stored ? registerSelection(service,result,false,true)
                    : photos.temporary(service,chosenUris(result),"draft".equals(usage));
            }
            case "publishPhoto":return photos.publishDraft(service,args.getString("token"));
            case "discardPhoto":photos.discard(args.getString("token"));return true;
            case "clipboardRead":return readClipboard();
            case "clipboardWrite":return setClipboard(args);
            case "receiveLocation":return service.exports.location();
            case "pickDestination":{
                Uri tree=pickTree();boolean persist=args.optBoolean("persist",true);
                if(tree==null)return persist?service.exports.location():JSONObject.NULL;
                if(persist)return service.exports.set(tree);
                return new JSONObject().put("uri",tree.toString()).put("name",service.exports.docs.info(Documents.rootDocument(tree)).name);
            }
            case "resetDestination":return service.exports.set(null);
            case "openDownloads":{
                File root=ReceivedProvider.downloads(this);
                onUi(()->{browseReceived(root);return true;});return true;
            }
            case "openResult":case "openReceived":{
                JSONObject task=service.task(args.getString("id"));File file=service.exports.completed(task);
                onUi(()->{browseReceived(file);return true;});return true;
            }
            case "recoverExport":{
                Uri folder=null;
                String mode=args.getString("mode");
                if("change".equals(mode)){
                    folder=pickTree();
                    if(folder==null)return JSONObject.NULL;
                }else if(!"retry".equals(mode) && !"local".equals(mode))throw new IOException("未知保存操作");
                service.exports.recoverExport(service.task(args.getString("id")),folder,"local".equals(mode));
                service.scheduleExportCheck(0);
                return true;
            }
            case "exportReceived":{
                JSONObject task=service.task(args.getString("id"));Uri tree=pickTree();if(tree==null)return JSONObject.NULL;
                String saved=service.exports.copyTask(task,tree).toString();
                // A manual "save as" must not mark a separate, automatic export as delivered.
                if(service.exports.destinationTree(task).isEmpty())
                    service.exports.prefs.edit().putString("saved."+task.getString("id"),saved).remove("error."+task.getString("id")).apply();
                return saved;
            }
            case "fetch":{
                String tree=args.optString("destination","");
                if(tree.isEmpty())tree=service.exports.location().optString("uri");
                else if(!tree.equals(ReceivedProvider.downloads(this).getAbsolutePath())){
                    Uri folder=Uri.parse(tree);
                    if(!android.provider.DocumentsContract.isTreeUri(folder))throw new IOException("请从系统选择接收文件夹");
                    service.exports.docs.requireGrant(folder,true);
                }else tree="";
                args.put("destination",ReceivedProvider.downloads(this).getAbsolutePath()).put("exportTree",tree);
                return service.raw(op,args).get();
            }
            case "tasks":{
                JSONArray list=(JSONArray)service.raw(op,args).get();service.exports.decorate(list);return list;
            }
            case "historyClear":
                return service.clearHistory();
            case "discard":{
                Object result=service.raw(op,args).get();
                service.exports.prefs.edit().remove("pending."+args.getString("id")).apply();return result;
            }
            case "remove":{
                Object reply=service.raw(op,args).get();
                SharedPreferences grants=getSharedPreferences("resource-grants",0);
                JSONArray ids=args.getJSONArray("ids");
                for(int i=0;i<ids.length();i++){
                    String alias=ids.getString(i),value=grants.getString(alias,null);
                    if(value==null)continue;
                    grants.edit().remove(alias).apply();
                    if(grants.getAll().containsValue(value))continue;
                    Uri uri=Uri.parse(value);
                    for(UriPermission permission:getContentResolver().getPersistedUriPermissions())
                        if(uri.equals(permission.getUri()) && !permission.isWritePermission())try{
                            getContentResolver().releasePersistableUriPermission(uri,Intent.FLAG_GRANT_READ_URI_PERMISSION);
                        }catch(SecurityException ignored){}
                }
                return reply;
            }
            case "snapshot":case "refreshDevices":case "list":case "search":case "cancelSearch":case "connect":case "medium":
            case "preview":case "temp":case "setPolicy":case "setPinned":case "setList":
            case "alias":case "forget":case "password":case "pause":case "resume":
                return service.raw(op,args).get();
            default:throw new IOException("当前操作不可用");
        }
    }
    private <T> T onUi(Callable<T> action) throws Exception {
        FutureTask<T> job=new FutureTask<>(action);runOnUiThread(job);return job.get();
    }
    private boolean isBatteryExempt(){
        return getSystemService(PowerManager.class).isIgnoringBatteryOptimizations(getPackageName());
    }
    private void openBatteryExemptionSettings() throws IOException {
        if(!isBatteryExempt())try{
            startActivity(new Intent(Settings.ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS,
                Uri.fromParts("package",getPackageName(),null)));
            return;
        }catch(ActivityNotFoundException | SecurityException unavailable){ /* Use the system list instead. */ }
        try{startActivity(new Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS));}
        catch(ActivityNotFoundException | SecurityException unavailable){openAppSettings();}
    }
    private void openAppSettings() throws IOException {
        try{startActivity(new Intent(Settings.ACTION_APPLICATION_DETAILS_SETTINGS,
                Uri.fromParts("package",getPackageName(),null)));}
        catch(ActivityNotFoundException | SecurityException unavailable){
            throw new IOException("请在系统设置中打开 FaxCaelestis 的应用信息",unavailable);
        }
    }
    @Override protected void onResume(){
        super.onResume();
        if(view!=null)view.evaluateJavascript("window.MobileSecondary?.refreshPower()",null);
        if(view!=null && ShareActivity.changed.getAndSet(false))
            view.evaluateJavascript("if(window.UI?.route().peer==='local')window.MobileRA?.pull()",null);
    }
    private Intent pick(String action,String type,boolean many,boolean write) throws Exception {
        Intent intent=new Intent(action).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION|Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION);
        if(type!=null)intent.setType(type).addCategory(Intent.CATEGORY_OPENABLE);
        if(many)intent.putExtra(Intent.EXTRA_ALLOW_MULTIPLE,true);
        if(write)intent.addFlags(Intent.FLAG_GRANT_WRITE_URI_PERMISSION);
        return pick(Collections.singletonList(intent));
    }
    private Intent pick(List<Intent> candidates) throws Exception {
        CompletableFuture<Intent> result=new CompletableFuture<>();
        onUi(()->{
            if(choosing!=null)throw new IOException("请先完成当前系统文件选择");
            choosing=result;
            try{
                for(Intent intent:candidates){
                    try{startActivityForResult(intent,37);return true;}
                    catch(ActivityNotFoundException unavailable){ /* Try the next system picker. */ }
                }
                throw new IOException("系统没有可用的选择器");
            }catch(Exception e){choosing=null;throw e;}
        });
        return result.get();
    }
    @Override protected void onActivityResult(int request,int code,Intent data){
        super.onActivityResult(request,code,data);
        if(request==37 && choosing!=null){CompletableFuture<Intent> f=choosing;choosing=null;f.complete(code==RESULT_OK?data:null);}
    }
    private void persist(Intent result,Uri uri,boolean write) throws IOException {
        int modes=Intent.FLAG_GRANT_READ_URI_PERMISSION|(write?Intent.FLAG_GRANT_WRITE_URI_PERMISSION:0);
        if(uri==null || !"content".equals(uri.getScheme()) || (result.getFlags()&modes)!=modes)throw new IOException("系统未授予所需的文件权限");
        getContentResolver().takePersistableUriPermission(uri,modes);
    }
    private Uri pickTree() throws Exception {
        Intent result=pick(Intent.ACTION_OPEN_DOCUMENT_TREE,null,false,true);
        if(result==null)return null;
        Uri uri=result.getData();persist(result,uri,true);return uri;
    }
    private JSONArray register(EngineService service,boolean folder) throws Exception {
        Intent result=folder?pick(Intent.ACTION_OPEN_DOCUMENT_TREE,null,false,false):pick(Intent.ACTION_OPEN_DOCUMENT,"*/*",true,false);
        return result==null?new JSONArray():registerSelection(service,result,folder,false);
    }
    private static Set<Uri> chosenUris(Intent result) throws IOException {
        Set<Uri> chosen=new LinkedHashSet<>();
        if(result.getData()!=null)chosen.add(result.getData());
        if(result.getClipData()!=null)for(int i=0;i<result.getClipData().getItemCount();i++)chosen.add(result.getClipData().getItemAt(i).getUri());
        for(Uri uri:chosen)if(uri==null || !"content".equals(uri.getScheme()))throw new IOException("系统未返回可读取的资源");
        return chosen;
    }
    private JSONArray registerSelection(EngineService service,Intent result,boolean folder,boolean images) throws Exception {
        JSONArray list=new JSONArray();
        Documents docs=new Documents(this);
        try{
            for(Uri uri:chosenUris(result)){
                // Validate metadata while the picker grant is live, before retaining access.
                Documents.Entry entry=docs.info(Documents.rootDocument(uri));
                if(entry.dir!=folder || !Documents.safeName(entry.name))throw new IOException("此资源名称或类型无法加入开放区");
                if(images && !entry.mime.startsWith("image/"))throw new IOException("所选项目不是图片");
                if(images){
                    try{getContentResolver().takePersistableUriPermission(uri,Intent.FLAG_GRANT_READ_URI_PERMISSION);}
                    catch(SecurityException denied){throw new IOException("相册未提供长期读取授权，请通过「选择文件」登记原图",denied);}
                }else persist(result,uri,false);
                JSONObject item=entry.metadata().put("uri",uri.toString());
                String alias=(String)service.raw("registerDocument",item).get();
                getSharedPreferences("resource-grants",0).edit().putString(alias,uri.toString()).apply();
                list.put(item.put("name",alias));
            }
        }catch(Exception e){
            if(list.length()>0)throw new IOException("已登记 "+list.length()+" 项。"+PlatformSocket.message(e),e);
            throw e;
        }
        return list;
    }
    private JSONObject readClipboard() throws Exception {
        ClipData clip=onUi(()->getSystemService(ClipboardManager.class).getPrimaryClip());
        if(clip==null || clip.getItemCount()==0)throw new IOException("剪贴板没有可添加的内容");
        ClipData.Item item=clip.getItemAt(0);Uri uri=item.getUri();
        if(uri!=null && "content".equals(uri.getScheme())){
            String type=getContentResolver().getType(uri);
            if((type!=null && type.startsWith("image/")) || clip.getDescription().hasMimeType("image/*"))return picture(uri);
        }
        CharSequence text=item.getText();if(text==null || text.length()==0)throw new IOException("剪贴板中没有文字或图片");
        return new JSONObject().put("kind","text").put("text",text.toString());
    }
    private JSONObject picture(Uri uri) throws Exception {
        if(uri==null || !"content".equals(uri.getScheme()))throw new IOException("图片来源不可用");
        ByteArrayOutputStream bytes=ClipboardImages.png(getContentResolver(),uri);
        return new JSONObject().put("kind","image").put("data","data:image/png;base64,"+Base64.encodeToString(bytes.toByteArray(),Base64.NO_WRAP));
    }
    private boolean setClipboard(JSONObject args) throws Exception {
        ClipData value;
        if("text".equals(args.getString("kind")))value=ClipData.newPlainText("FaxCaelestis",args.getString("text"));
        else {
            String data=args.getString("data"),prefix="data:image/png;base64,";
            if(!data.startsWith(prefix) || data.length()>23*1024*1024)throw new IOException("图片内容无效");
            File dir=ReceivedProvider.clipboard(this);if(!dir.isDirectory() && !dir.mkdirs())throw new IOException("无法暂存剪贴板图片");
            File[] older=dir.listFiles();if(older!=null)for(File f:older)if(f.lastModified()<System.currentTimeMillis()-86400000L)f.delete();
            File clip=File.createTempFile("image-",".png",dir);
            try(FileOutputStream out=new FileOutputStream(clip)){out.write(Base64.decode(data.substring(prefix.length()),Base64.DEFAULT));}
            value=ClipData.newUri(getContentResolver(),"FaxCaelestis",ReceivedProvider.uri(this,clip));
        }
        return onUi(()->{getSystemService(ClipboardManager.class).setPrimaryClip(value);return true;});
    }
    private void browseReceived(File f) throws Exception {
        if(f.isDirectory()){
            File[] files=f.listFiles(file->Documents.safeName(file.getName()));
            if(files==null)throw new IOException("无法读取已接收目录");
            Arrays.sort(files,(a,b)->a.isDirectory()!=b.isDirectory()?(a.isDirectory()?-1:1):a.getName().compareToIgnoreCase(b.getName()));
            String[] names=new String[files.length];for(int i=0;i<files.length;i++)names[i]=files[i].getName()+(files[i].isDirectory()?"/":"");
            File root=ReceivedProvider.downloads(this);
            String title=f.equals(root)?"应用接收目录":f.getName();
            AlertDialog.Builder box=new AlertDialog.Builder(this).setTitle(files.length==0 ? title : title+" · 长按管理").setNegativeButton("关闭",null);
            if(!f.equals(root))box.setNeutralButton("上一级",(d,w)->{
                try{browseReceived(f.getParentFile());}catch(Exception e){android.widget.Toast.makeText(this,PlatformSocket.message(e),0).show();}
            });
            if(files.length==0)box.setMessage("此文件夹为空");else box.setItems(names,(d,i)->{
                try{browseReceived(files[i]);}catch(Exception e){android.widget.Toast.makeText(this,PlatformSocket.message(e),0).show();}
            });
            AlertDialog dialog=box.show();
            if(files.length!=0)dialog.getListView().setOnItemLongClickListener((v,row,index,key)->{
                File selected=files[index];
                new AlertDialog.Builder(this).setTitle(selected.getName()).setItems(new String[]{"另存到…","删除本机副本"},(d,n)->{
                    if(n==1) {
                        new AlertDialog.Builder(this).setTitle("删除本机副本？").setMessage("将从应用接收目录永久删除「"+selected.getName()+"」。")
                            .setNegativeButton("取消",null).setPositiveButton("删除",(confirm,which)->workers.execute(()->{
                                try{deleteReceived(selected);runOnUiThread(()->{
                                    dialog.dismiss();
                                    try{browseReceived(f);}catch(Exception e){android.widget.Toast.makeText(this,PlatformSocket.message(e),0).show();}
                                });}catch(Exception e){runOnUiThread(()->android.widget.Toast.makeText(this,PlatformSocket.message(e),0).show());}
                            })).show();
                        return;
                    }
                    workers.execute(()->{
                    try {Uri tree=pickTree();if(tree==null)return;engine.get().exports.copyReceived(selected,tree);
                        runOnUiThread(()->android.widget.Toast.makeText(this,"已保存到所选文件夹",0).show());}
                    catch(Exception e){runOnUiThread(()->android.widget.Toast.makeText(this,PlatformSocket.message(e),0).show());}
                    });
                }).show();return true;
            });
            return;
        }
        Uri uri=ReceivedProvider.uri(this,f);
        Intent open=new Intent(Intent.ACTION_VIEW).setDataAndType(uri,ReceivedProvider.mime(f.getName())).addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
        try{startActivity(open);}catch(ActivityNotFoundException e){
            Intent share=new Intent(Intent.ACTION_SEND).setType(ReceivedProvider.mime(f.getName())).putExtra(Intent.EXTRA_STREAM,uri);
            share.setClipData(ClipData.newRawUri("FaxCaelestis",uri));share.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
            startActivity(Intent.createChooser(share,"使用其他应用打开"));
        }
    }
    private void deleteReceived(File selected) throws IOException {
        File root=ReceivedProvider.downloads(this);
        if(!ReceivedProvider.contains(root,selected) || !selected.getAbsoluteFile().equals(selected.getCanonicalFile()))
            throw new IOException("文件不在接收目录内");
        java.nio.file.Files.walkFileTree(selected.toPath(),new java.nio.file.SimpleFileVisitor<java.nio.file.Path>(){
            @Override public java.nio.file.FileVisitResult visitFile(java.nio.file.Path f,java.nio.file.attribute.BasicFileAttributes a) throws IOException{
                java.nio.file.Files.delete(f);return java.nio.file.FileVisitResult.CONTINUE;
            }
            @Override public java.nio.file.FileVisitResult postVisitDirectory(java.nio.file.Path d,IOException cause) throws IOException{
                if(cause!=null)throw cause;java.nio.file.Files.delete(d);return java.nio.file.FileVisitResult.CONTINUE;
            }
        });
    }
    @Override protected void onDestroy(){
        if(choosing!=null){choosing.complete(null);choosing=null;}
        if(bound)unbindService(connection);
        workers.shutdownNow();view.removeJavascriptInterface("AndroidPipe");view.destroy();super.onDestroy();
    }
}
