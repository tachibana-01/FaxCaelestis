package dev.faxcaelestis.android;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.*;
import android.database.Cursor;
import android.net.Uri;
import android.os.Bundle;
import android.os.IBinder;
import android.provider.OpenableColumns;
import android.webkit.MimeTypeMap;
import android.widget.Toast;
import java.io.IOException;
import java.util.*;
import java.util.concurrent.*;
import java.util.concurrent.atomic.AtomicBoolean;
import org.json.JSONObject;

/** A share target, not a sender. Never publish an externally supplied intent without confirmation. */
public final class ShareActivity extends Activity implements ServiceConnection {
    static final AtomicBoolean changed=new AtomicBoolean();
    private final ExecutorService worker=Executors.newSingleThreadExecutor();
    private final List<Documents.Entry> files=new ArrayList<>();
    private String text;
    private AlertDialog dialog;
    private boolean bound, started;
    private volatile int added;

    @Override public void onCreate(Bundle saved){
        super.onCreate(saved);
        if(saved!=null){finish();return;}
        dialog=new AlertDialog.Builder(this)
            .setTitle("加入本机开放区？").setMessage("正在读取分享内容…")
            .setNegativeButton("取消",null).setPositiveButton("加入",null)
            .setOnDismissListener(d->finish()).show();
        dialog.getButton(AlertDialog.BUTTON_POSITIVE).setEnabled(false);
        worker.execute(()->{
            try {
                String description=describe(getIntent());
                runOnUiThread(()->{
                    if(isFinishing() || isDestroyed())return;
                    dialog.setMessage("作为临时资源加入，已获授权的设备可获取。服务停止后清除。\n\n"+description);
                    dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(v->accept());
                    dialog.getButton(AlertDialog.BUTTON_POSITIVE).setEnabled(true);
                });
            }catch(Exception e){complete("无法读取分享内容，请从原应用重新分享");}
        });
    }

    private String describe(Intent intent) throws IOException {
        boolean multiple=Intent.ACTION_SEND_MULTIPLE.equals(intent.getAction());
        if(!multiple && !Intent.ACTION_SEND.equals(intent.getAction()))throw new IOException();
        ClipData clip=intent.getClipData();
        Set<Uri> granted=new LinkedHashSet<>(),streams=new LinkedHashSet<>();
        if(intent.getData()!=null)granted.add(intent.getData());
        if(clip!=null)for(int i=0;i<clip.getItemCount();i++){
            Uri uri=clip.getItemAt(i).getUri();
            if(uri!=null)granted.add(uri);
        }
        if(intent.hasExtra(Intent.EXTRA_STREAM)){
            if(multiple)streams.addAll(intent.getParcelableArrayListExtra(Intent.EXTRA_STREAM));
            else streams.add(intent.getParcelableExtra(Intent.EXTRA_STREAM));
        }else{
            // A browser may include a thumbnail in ClipData alongside the actual shared URL.
            CharSequence value=multiple?null:intent.getCharSequenceExtra(Intent.EXTRA_TEXT);
            if(multiple){
                List<CharSequence> values=intent.getCharSequenceArrayListExtra(Intent.EXTRA_TEXT);
                if(values!=null)value=android.text.TextUtils.join("\n",values);
            }
            if(value==null && clip!=null && clip.getItemCount()==1)value=clip.getItemAt(0).getText();
            if(value!=null && !value.toString().trim().isEmpty()){
                text=value.toString();
                return text.length()>400?text.substring(0,400)+"…":text;
            }
            streams.addAll(granted);
        }
        // Android grants access via ClipData/data, never via arbitrary URI extras.
        if(streams.isEmpty() || streams.size()>256 || !granted.containsAll(streams)
            || (intent.getFlags() & Intent.FLAG_GRANT_READ_URI_PERMISSION)==0)throw new IOException();
        StringBuilder names=new StringBuilder();
        for(Uri raw:streams){
            Uri uri=Uri.parse(raw.toString());
            String authority=uri.getAuthority();
            if(!"content".equals(uri.getScheme()) || authority==null || authority.isEmpty() ||
                (getPackageName()+".received").equalsIgnoreCase(authority.substring(authority.lastIndexOf('@')+1)))
                throw new IOException();
            Documents.Entry file=inspect(uri);
            files.add(file);
            if(names.length()>0)names.append('\n');
            names.append(file.name);
        }
        return files.size()+" 个文件\n"+names;
    }
    private Documents.Entry inspect(Uri uri) throws IOException {
        String name=null;
        long size=-1;
        try(Cursor c=getContentResolver().query(uri,new String[]{OpenableColumns.DISPLAY_NAME,OpenableColumns.SIZE},null,null,null)){
            if(c!=null && c.moveToFirst()){
                int label=c.getColumnIndex(OpenableColumns.DISPLAY_NAME),bytes=c.getColumnIndex(OpenableColumns.SIZE);
                if(label>=0)name=c.getString(label);
                if(bytes>=0 && !c.isNull(bytes))size=c.getLong(bytes);
            }
        }
        if(name==null || name.isEmpty()){
            String ext=MimeTypeMap.getSingleton().getExtensionFromMimeType(getContentResolver().getType(uri));
            name="分享文件"+(ext==null?"":"."+ext);
        }
        if(!Documents.safeName(name))throw new IOException();
        name=name.replaceAll("[\\p{Cntrl}:*\"?<>|]","_");
        return new Documents.Entry(uri,name,"",size);
    }
    private void accept(){
        dialog.getButton(AlertDialog.BUTTON_POSITIVE).setEnabled(false);
        dialog.setTitle("正在加入本机开放区");
        dialog.setMessage("正在准备…");
        dialog.setCanceledOnTouchOutside(false);
        try{
            Intent service=new Intent(this,EngineService.class);
            startForegroundService(service);
            bound=bindService(service,this,BIND_AUTO_CREATE);
            if(!bound)complete("无法启动共享服务，请打开 FaxCaelestis 后重试");
        }catch(RuntimeException unavailable){complete("无法启动共享服务，请打开 FaxCaelestis 后重试");}
    }
    @Override public void onServiceConnected(ComponentName name,IBinder binder){
        if(started || isFinishing())return;
        started=true;
        EngineService service=((EngineService.LocalBinder)binder).service();
        worker.execute(()->{
            try{
                if(text!=null){
                    service.raw("temp",new JSONObject().put("kind","text").put("text",text)).get();
                    changed.set(true);added++;
                }else{
                    // On a cold start, wait for cleanup of the previous session's spool.
                    service.raw("snapshot",new JSONObject()).get(15,TimeUnit.SECONDS);
                    for(Documents.Entry file:files){
                        if(Thread.currentThread().isInterrupted())return;
                        String progress=(added+1)+" / "+files.size()+"\n"+file.name;
                        runOnUiThread(()->dialog.setMessage(progress));
                        TemporaryFile.publish(service,file,true);
                        changed.set(true);added++;
                    }
                }
                complete("已加入本机开放区 · "+added+" 项");
            }catch(Exception e){
                String hint=e instanceof IOException ? PlatformSocket.message(e) : "请检查分享内容或可用空间后重试";
                complete((added>0?"已加入 "+added+" 项，其余未加入。":"未能加入。")+hint);
            }
        });
    }
    @Override public void onServiceDisconnected(ComponentName name){complete("共享服务已停止");}
    private void complete(String message){
        runOnUiThread(()->{
            if(isFinishing() || isDestroyed())return;
            Toast.makeText(this,message,Toast.LENGTH_SHORT).show();
            finish();
        });
    }
    @Override protected void onDestroy(){
        worker.shutdownNow();
        if(bound)unbindService(this);
        if(dialog!=null)dialog.dismiss();
        super.onDestroy();
    }
}
