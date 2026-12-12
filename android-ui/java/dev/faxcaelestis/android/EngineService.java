package dev.faxcaelestis.android;

import android.app.*;
import android.content.*;
import android.net.wifi.WifiManager;
import android.os.*;
import android.provider.Settings;
import android.util.Log;
import org.json.*;
import java.io.*;
import java.nio.charset.StandardCharsets;
import java.util.*;
import java.util.concurrent.*;
import java.util.concurrent.atomic.AtomicLong;

/** The service owns the engine and its pipes independently of any activity. */
public final class EngineService extends Service {
    static final String STOP="dev.faxcaelestis.android.STOP";
    static String model(Context ctx) {
        String name=null;
        try {name=Settings.Global.getString(ctx.getContentResolver(),Settings.Global.DEVICE_NAME);}catch(SecurityException ignored){}
        return name==null || name.trim().isEmpty() ? Build.MODEL : name;
    }
    public final class LocalBinder extends Binder {EngineService service(){return EngineService.this;}}
    private final LocalBinder binder=new LocalBinder();
    private final ExecutorService writes=Executors.newSingleThreadExecutor();
    private final ScheduledExecutorService maintenance=Executors.newSingleThreadScheduledExecutor();
    private final Map<Long,CompletableFuture<Object>> pending=new ConcurrentHashMap<>();
    private final AtomicLong next=new AtomicLong();
    private PlatformSocket platform;
    private java.lang.Process process;
    private BufferedWriter input;
    private WifiManager.MulticastLock multicast;
    private PowerManager.WakeLock sharingCpu;
    private boolean lanActive;
    private volatile String failure;
    private volatile boolean stopping;
    private boolean exportCheckScheduled;
    private boolean receiptsChecked;
    Exports exports;

    @Override public IBinder onBind(Intent intent) {return binder;}
    @Override public void onCreate() {
        super.onCreate();exports=new Exports(this);
        NotificationManager manager=getSystemService(NotificationManager.class);
        manager.createNotificationChannel(new NotificationChannel("connections","设备连接与共享",NotificationManager.IMPORTANCE_LOW));
        PendingIntent activity=PendingIntent.getActivity(this,0,new Intent(this,MainActivity.class),PendingIntent.FLAG_IMMUTABLE|PendingIntent.FLAG_UPDATE_CURRENT);
        int icon=getResources().getIdentifier("notification_mark","drawable",getPackageName());
        Notification note=new Notification.Builder(this,"connections").setSmallIcon(icon).setContentTitle("FaxCaelestis")
            .setContentText("设备连接服务正在运行 · 轻触打开").setContentIntent(activity).setOngoing(true).setShowWhen(false).build();
        startForeground(7134,note);
        PowerManager power=getSystemService(PowerManager.class);
        sharingCpu=power.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK,"FaxCaelestis:LanSharing");
        sharingCpu.setReferenceCounted(false);
        WifiManager wifi=getApplicationContext().getSystemService(WifiManager.class);
        if(wifi!=null){
            multicast=wifi.createMulticastLock("FaxCaelestis discovery");
            multicast.setReferenceCounted(false);
        }
        writes.execute(this::startEngine);
        maintenance.execute(exports::recover);
        scheduleExportCheck(1);
    }
    // Startup, a new SAF transfer or resume starts a check. Idle and paused queues do no polling.
    synchronized void scheduleExportCheck(int seconds) {
        if(stopping || failure!=null || exportCheckScheduled)return;
        exportCheckScheduled=true;
        maintenance.schedule(this::checkExports,seconds,TimeUnit.SECONDS);
    }
    private void checkExports() {
        // A fetch arriving while we copy a large file must be able to queue another check.
        synchronized(this){exportCheckScheduled=false;}
        if(stopping || failure!=null)return;
        try {
            // Only inspect keys that predate the queue snapshot. A concurrent
            // save for a new task must not be mistaken for a trimmed receipt.
            Set<String> receipts=receiptsChecked ? null : exports.prefs.getAll().keySet();
            JSONArray tasks=(JSONArray)raw("tasks",new JSONObject()).get(15,TimeUnit.SECONDS);
            if(receipts!=null){
                exports.pruneReceipts(receipts,tasks);
                receiptsChecked=true;
            }
            JSONArray ack=new JSONArray();
            boolean active=exports.publishCompleted(tasks,ack);
            if(ack.length()>0)raw("exportAck",new JSONObject().put("ids",ack)).get(15,TimeUnit.SECONDS);
            if(active)scheduleExportCheck(4);
        } catch(InterruptedException stop) {
            Thread.currentThread().interrupt();
        } catch(Exception err) {
            if(!stopping)Log.w("FaxEngine","接收位置尚未准备好");
            scheduleExportCheck(4);
        }
    }
    @Override public int onStartCommand(Intent intent,int flags,int id){
        if(intent!=null && STOP.equals(intent.getAction())){stopSharing();stopSelf();return START_NOT_STICKY;}
        return START_STICKY;
    }
    private void startEngine(){
        try{
            platform=new PlatformSocket(getApplicationContext(),this::updateLanLocks);
            File profile=new File(getFilesDir(),"profile");
            if(!profile.isDirectory() && !profile.mkdirs())throw new IOException("无法创建应用数据目录");
            File exe=new File(getApplicationInfo().nativeLibraryDir,"libfaxservice.so");
            ProcessBuilder builder=new ProcessBuilder(exe.getAbsolutePath(),"-profile",profile.getAbsolutePath(),"-name",model(this));
            builder.directory(profile);builder.environment().put("FAX_SAF_SOCKET",platform.name);
            builder.environment().put("TMPDIR",getCacheDir().getAbsolutePath());
            java.lang.Process child=builder.start();
            process=child;input=new BufferedWriter(new OutputStreamWriter(child.getOutputStream(),StandardCharsets.UTF_8));
            new Thread(()->{
                try(BufferedReader br=new BufferedReader(new InputStreamReader(child.getErrorStream(),StandardCharsets.UTF_8))){
                    String line;while((line=br.readLine())!=null)Log.w("FaxEngine",line);
                }catch(IOException ignored){}
            },"Fax engine diagnostics").start();
            new Thread(()->readReplies(child),"Fax engine responses").start();
        }catch(Exception e){failed(e);}
    }
    // Discovery already enumerates usable LANs, including tethering downstreams.
    // Waiting for an inbound request requires the CPU even before a peer connects.
    private synchronized void updateLanLocks(boolean hasLan) {
        boolean serving=hasLan && !stopping && failure==null;
        if(serving==lanActive)return;
        lanActive=serving;
        try{
            if(serving)sharingCpu.acquire();
            else if(sharingCpu.isHeld())sharingCpu.release();
        }catch(SecurityException denied){Log.w("FaxEngine","系统限制了后台 CPU 锁",denied);}
        if(multicast!=null)try{
            if(serving)multicast.acquire();
            else if(multicast.isHeld())multicast.release();
        }catch(SecurityException denied){Log.w("FaxEngine","系统限制了局域网组播锁",denied);}
    }
    private void readReplies(java.lang.Process child) {
        try(BufferedReader br=new BufferedReader(new InputStreamReader(child.getInputStream(),StandardCharsets.UTF_8))){
            String line;
            while((line=br.readLine())!=null) {
                JSONObject reply=new JSONObject(line);CompletableFuture<Object> target=pending.remove(reply.getLong("id"));
                if(target==null)continue;
                String error=reply.optString("error","");
                if(error.isEmpty())target.complete(reply.opt("value"));else target.completeExceptionally(new IOException(error));
            }
            if(!stopping)throw new IOException("设备服务已停止，退出并重新打开可恢复");
        }catch(Exception e){failed(e);}
    }
    private void failed(Exception e) {
        failure=PlatformSocket.message(e);
        updateLanLocks(false);
        if(!stopping)Log.e("FaxEngine",failure);
        for(CompletableFuture<Object> request:pending.values())request.completeExceptionally(e);
        pending.clear();
    }
    CompletableFuture<Object> raw(String op,JSONObject args){
        CompletableFuture<Object> reply=new CompletableFuture<>();
        if(stopping || writes.isShutdown()){reply.completeExceptionally(new IOException("服务已退出"));return reply;}
        if("resume".equals(op) || ("fetch".equals(op) && !args.optString("exportTree").isEmpty()))
            reply.thenRun(()->scheduleExportCheck(1));
        try {writes.execute(()->{
            long id=next.incrementAndGet();
            try{
                pending.put(id,reply);
                if(failure!=null || input==null || stopping)throw new IOException(failure==null?"服务未准备好":failure);
                input.write(new JSONObject().put("id",id).put("op",op).put("args",args).toString());
                input.newLine();input.flush();
            }catch(Exception e){pending.remove(id);reply.completeExceptionally(e);}
        });} catch(RejectedExecutionException e){reply.completeExceptionally(e);}
        return reply;
    }
    JSONObject task(String id) throws Exception {
        JSONArray list=(JSONArray)raw("tasks",new JSONObject()).get(15,TimeUnit.SECONDS);
        for(int i=0;i<list.length();i++)if(id.equals(list.getJSONObject(i).optString("id")))return list.getJSONObject(i);
        throw new IOException("未找到此传输记录");
    }
    Object clearHistory() throws Exception {
        JSONArray tasks=(JSONArray)raw("tasks",new JSONObject()).get();
        for(int i=0;i<tasks.length();i++){
            JSONObject task=tasks.getJSONObject(i);
            String state=task.optString("status");
            if(task.optString("exportTree").isEmpty() && !"paused".equals(state) && !"interrupted".equals(state) && !exports.destinationTree(task).isEmpty())
                throw new IOException("所选文件夹仍有传输或保存任务，请稍后清理");
        }
        Object result=raw("historyClear",new JSONObject()).get();
        SharedPreferences.Editor edit=exports.prefs.edit();
        for(int i=0;i<tasks.length();i++){
            JSONObject task=tasks.getJSONObject(i);
            if("completed".equals(task.optString("status")) && task.optString("exportTree").isEmpty()){
                String id=task.getString("id");edit.remove("saved."+id).remove("error."+id);
            }
        }
        edit.apply();return result;
    }
    private synchronized void stopSharing(){
        if(stopping)return;
        stopping=true;updateLanLocks(false);maintenance.shutdownNow();
        writes.execute(()->{
            try{if(input!=null)input.close();}catch(IOException ignored){}
            try{if(process!=null && !process.waitFor(4,TimeUnit.SECONDS))process.destroyForcibly();}
            catch(InterruptedException e){Thread.currentThread().interrupt();}
            try{if(platform!=null)platform.close();}catch(IOException ignored){}
            failed(new IOException("服务已退出"));
        });
        writes.shutdown();stopForeground(STOP_FOREGROUND_REMOVE);
    }
    @Override public void onDestroy(){
        stopSharing();super.onDestroy();
    }
}
