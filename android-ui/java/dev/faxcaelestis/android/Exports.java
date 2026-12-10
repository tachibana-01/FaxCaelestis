package dev.faxcaelestis.android;

import android.content.*;
import android.database.Cursor;
import android.net.Uri;
import android.provider.DocumentsContract;
import android.provider.DocumentsContract.Document;
import java.io.*;
import java.util.*;
import org.json.*;

/** The verified local download survives failed or interrupted exports to other providers. */
final class Exports {
    final Context ctx;
    final Documents docs;
    final SharedPreferences prefs;
    private final SharedPreferences staging;
    private final Map<String,?> unfinished;
    Exports(Context ctx) {
        this.ctx=ctx;docs=new Documents(ctx);prefs=ctx.getSharedPreferences("destinations",0);
        staging=ctx.getSharedPreferences("export-staging",0);unfinished=staging.getAll();
    }
    void recover() {
        for(Map.Entry<String,?> item:unfinished.entrySet()){
            if(!(item.getValue() instanceof String))continue;
            Uri target=Uri.parse(item.getKey());
            try{
                if(item.getValue().equals(docs.info(target).name))DocumentsContract.deleteDocument(docs.resolver,target);
                staging.edit().remove(item.getKey()).apply();
            }catch(FileNotFoundException missing){staging.edit().remove(item.getKey()).apply();}
            catch(Exception ignored){ /* A temporarily disconnected document provider may return later. */ }
        }
    }
    JSONObject location() throws Exception {
        return new JSONObject().put("uri",prefs.getString("tree","")).put("name",prefs.getString("label","应用接收目录"));
    }
    JSONObject set(Uri uri) throws Exception {
        if(uri==null) prefs.edit().remove("tree").remove("label").apply();
        else {
            docs.requireGrant(uri,true);
            String name=docs.info(Documents.rootDocument(uri)).name;
            prefs.edit().putString("tree",uri.toString()).putString("label",name).apply();
        }
        return location();
    }
    void remember(JSONArray ids,String tree) {
        if (ids==null || tree.isEmpty()) return;
        SharedPreferences.Editor editor=prefs.edit();
        for (int i=0;i<ids.length();i++) editor.putString("pending."+ids.optString(i),tree);
        editor.commit();
    }
    boolean hasPending() {
        for (String key:prefs.getAll().keySet()) if (key.startsWith("pending.")) return true;
        return false;
    }
    void publishCompleted(JSONArray tasks) {
        for(int i=0;i<tasks.length();i++) {
            JSONObject task=tasks.optJSONObject(i);if(task==null)continue;
            String id=task.optString("id"), tree=prefs.getString("pending."+id,null);
            if(tree==null || !"completed".equals(task.optString("status")))continue;
            try {
                Uri out=copyTask(task,Uri.parse(tree));
                prefs.edit().putString("saved."+id,out.toString()).remove("pending."+id).remove("error."+id).commit();
            } catch(InterruptedIOException stop) {return;}
            catch(Exception err) {
                prefs.edit().putString("error."+id,PlatformSocket.message(err)).remove("pending."+id).commit();
            }
        }
    }
    void decorate(JSONArray tasks) throws Exception {
        for(int i=0;i<tasks.length();i++){
            JSONObject task=tasks.getJSONObject(i);String id=task.getString("id");
            task.put("destinationLabel","应用接收目录 / "+new File(task.optString("destination")).getName());
            String error=prefs.getString("error."+id,null), saved=prefs.getString("saved."+id,null);
            if(error!=null)task.put("exportError",error);
            if(saved!=null)task.put("exportUri",saved);
            if(prefs.contains("pending."+id))task.put("exportPending",true);
        }
    }
    File completed(JSONObject task) throws Exception {
        if (!"completed".equals(task.optString("status")))throw new IOException("文件尚未接收完成");
        File f=new File(task.getString("destination")).getCanonicalFile();
        if (!ReceivedProvider.contains(ReceivedProvider.downloads(ctx),f) || !f.exists()) throw new FileNotFoundException("本机接收文件已不可用");
        return f;
    }
    Uri copyTask(JSONObject task, Uri tree) throws Exception {
        return copyReceived(completed(task),tree);
    }
    Uri copyReceived(File source, Uri tree) throws Exception {
        if(!ReceivedProvider.contains(ReceivedProvider.downloads(ctx),source))throw new IOException("所选文件不在接收目录");
        docs.requireGrant(tree,true);
        Uri parent=Documents.rootDocument(tree);
        String stageName=".faxcaelestis-"+UUID.randomUUID()+".partial";
        Uri stage=create(source,parent,stageName);
        boolean published=false;
        try {
            Documents.Entry entry=docs.info(stage);
            if((entry.flags&Document.FLAG_SUPPORTS_RENAME)==0)
                throw new IOException("所选位置不支持完整文件发布，请选择其他文件夹或通过系统分享");
            if(!staging.edit().putString(stage.toString(),entry.name).commit())throw new IOException("无法保存导出进度");
            fill(source,stage);
            synchronized(this){
                Set<String> names=names(tree,parent);
                String base=source.getName(), name=base;int dot=source.isDirectory()?-1:base.lastIndexOf('.');
                if(dot<1)dot=base.length();
                for(int n=2;names.contains(name);n++)name=base.substring(0,dot)+" ("+n+")"+base.substring(dot);
                Uri finalFile=DocumentsContract.renameDocument(docs.resolver,stage,name);
                if(finalFile==null)throw new IOException("目标位置未能发布完整文件");
                published=true;return finalFile;
            }
        } finally {
            boolean finished=published;
            if(!published)try{finished=DocumentsContract.deleteDocument(docs.resolver,stage);}catch(Exception ignored){}
            if(finished)staging.edit().remove(stage.toString()).apply();
        }
    }
    private Set<String> names(Uri tree,Uri parent) throws Exception {
        Set<String> names=new TreeSet<>(String.CASE_INSENSITIVE_ORDER);
        Uri query=DocumentsContract.buildChildDocumentsUriUsingTree(tree,DocumentsContract.getDocumentId(parent));
        try(Cursor c=docs.resolver.query(query,new String[]{Document.COLUMN_DISPLAY_NAME},null,null,null)){
            if(c==null || c.getExtras().getBoolean(DocumentsContract.EXTRA_LOADING)
                || c.getExtras().getString(DocumentsContract.EXTRA_ERROR)!=null)throw new IOException("无法确认目标目录");
            while(c.moveToNext())names.add(c.getString(0));
        }
        return names;
    }
    private Uri create(File source,Uri parent,String name) throws Exception {
        if(Thread.currentThread().isInterrupted())throw new InterruptedIOException("保存已中断");
        if(!Documents.safeName(source.getName()) || !source.getCanonicalFile().equals(source.getAbsoluteFile()))throw new IOException("无法保存此路径");
        Uri target=DocumentsContract.createDocument(docs.resolver,parent,source.isDirectory()?Document.MIME_TYPE_DIR:ReceivedProvider.mime(source.getName()),name);
        if(target==null)throw new IOException("系统无法创建目标文件");
        return target;
    }
    private void fill(File source,Uri target) throws Exception {
            if(source.isDirectory()) {
                File[] children=source.listFiles();if(children==null)throw new IOException("不能读取已接收目录");
                for(File child:children)fill(child,create(child,target,child.getName()));
            }else{
                long count=0;
                try(InputStream in=new FileInputStream(source);OutputStream out=docs.resolver.openOutputStream(target,"w")){
                    if(out==null)throw new IOException("目标文件不可写");
                    byte[] buffer=new byte[128*1024];int n;
                    while((n=in.read(buffer))!=-1) {
                        if(Thread.currentThread().isInterrupted())throw new InterruptedIOException();
                        out.write(buffer,0,n);count+=n;
                    }
                }
                if(count!=source.length())throw new IOException("源文件在保存期间有变化");
                long written=docs.info(target).size;
                if(written>=0 && count!=written)throw new IOException("目标文件保存不完整");
            }
    }
}
