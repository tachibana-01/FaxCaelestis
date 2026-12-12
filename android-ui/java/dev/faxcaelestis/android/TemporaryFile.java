package dev.faxcaelestis.android;

import java.io.*;
import java.util.concurrent.CompletableFuture;
import org.json.JSONObject;

/** Stream an original exactly once while its activity still holds the provider grant. */
final class TemporaryFile {
    static void checkPhotoSize(long size) throws IOException {
        if(size>16<<20)throw new IOException("单张临时图片上限为 16 MiB，可用「选择图片」登记原图");
    }
    static Object publish(EngineService service,Documents.Entry entry,boolean shared) throws Exception {
        File dir=new File(service.getFilesDir(),"profile/temporary-content");
        if(!dir.isDirectory() && !dir.mkdirs() && !dir.isDirectory())throw new IOException("无法准备临时资源目录");
        File stage=File.createTempFile(shared?"clip-share-":"clip-photo-",".fcdata",dir);
        boolean submitted=false;
        try{
            try(InputStream in=service.getContentResolver().openInputStream(entry.uri);OutputStream out=new FileOutputStream(stage)){
                if(in==null)throw new IOException("无法打开分享内容");
                byte[] buffer=new byte[128*1024];
                long total=0,nextCheck=0;
                for(int n;(n=in.read(buffer))!=-1;){
                    if(Thread.currentThread().isInterrupted())throw new InterruptedIOException();
                    if(shared && total>=nextCheck){
                        if(Math.max(entry.size-total,n)>dir.getUsableSpace()-(16L<<20))
                            throw new IOException("可用空间不足，请释放空间后重试");
                        nextCheck=total+(8L<<20);
                    }
                    total+=n;
                    if(!shared)checkPhotoSize(total);
                    if(entry.size>=0 && total>entry.size)throw new IOException("文件内容已变化，请重新选择");
                    out.write(buffer,0,n);
                }
                if((!shared && total==0) || (entry.size>=0 && entry.size!=total))
                    throw new IOException("文件内容已变化，请重新选择");
            }
            if(Thread.currentThread().isInterrupted())throw new InterruptedIOException();
            JSONObject args=new JSONObject().put("name",entry.name).put("data",stage.getName());
            CompletableFuture<Object> registered=service.raw(shared?"tempShare":"tempPhoto",args);
            registered.whenComplete((value,error)->{if(error!=null)stage.delete();});
            submitted=true;
            return registered.get();
        }finally{if(!submitted)stage.delete();}
    }
}
