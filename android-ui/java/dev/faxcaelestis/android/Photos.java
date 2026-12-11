package dev.faxcaelestis.android;

import android.content.*;
import android.content.pm.PackageManager;
import android.content.pm.ResolveInfo;
import android.graphics.Bitmap;
import android.net.Uri;
import android.os.Build;
import android.os.ext.SdkExtensions;
import android.provider.MediaStore;
import android.util.Base64;
import android.util.Size;
import org.json.*;
import java.io.*;
import java.util.*;
import java.util.concurrent.*;

/** Selected media stays in its provider. Only a published temporary image is spooled. */
final class Photos {
    private static final String OEM_PICK="androidx.activity.result.contract.action.PICK_IMAGES";
    private static final int TEMP_LIMIT=16<<20;
    private final Context context;
    private final Documents docs;
    private final Map<String,Documents.Entry> drafts=new ConcurrentHashMap<>();

    Photos(Context context){
        this.context=context;
        docs=new Documents(context);
    }
    List<Intent> pickers(boolean persistent){
        List<Intent> candidates=new ArrayList<>();
        if(Build.VERSION.SDK_INT>=33 || (Build.VERSION.SDK_INT>=30 && SdkExtensions.getExtensionVersion(30)>=2)){
            candidates.add(new Intent(MediaStore.ACTION_PICK_IMAGES).setType("image/*")
                .putExtra(MediaStore.EXTRA_PICK_IMAGES_MAX,MediaStore.getPickImagesMaxLimit()));
        }
        Intent oem=new Intent(OEM_PICK);
        ResolveInfo handler=context.getPackageManager().resolveActivity(oem,
            PackageManager.MATCH_DEFAULT_ONLY|PackageManager.MATCH_SYSTEM_ONLY);
        if(handler!=null && handler.activityInfo!=null){
            candidates.add(oem.setClassName(handler.activityInfo.packageName,handler.activityInfo.name)
                .setType("image/*").putExtra("androidx.activity.result.contract.extra.PICK_IMAGES_MAX",Integer.MAX_VALUE));
        }
        // Older galleries commonly grant access only for the current activity.
        if(!persistent)candidates.add(new Intent(Intent.ACTION_PICK).setType("image/*").putExtra(Intent.EXTRA_ALLOW_MULTIPLE,true));
        candidates.add(new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE)
            .setType("image/*").putExtra(Intent.EXTRA_ALLOW_MULTIPLE,true)
            .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION|Intent.FLAG_GRANT_PERSISTABLE_URI_PERMISSION));
        return candidates;
    }
    JSONArray temporary(EngineService service,Collection<Uri> selected,boolean draft) throws Exception {
        JSONArray items=new JSONArray();
        try{
            for(Uri uri:selected){
                Documents.Entry entry=docs.mediaInfo(uri);
                if(!entry.mime.startsWith("image/"))throw new IOException("所选项目不是图片");
                if(entry.size>TEMP_LIMIT)throw tooLarge();
                if(draft){
                    String token=UUID.randomUUID().toString();
                    JSONObject item=new JSONObject().put("token",token).put("name",entry.name);
                    if(Build.VERSION.SDK_INT>=29)try{
                        Bitmap preview=docs.resolver.loadThumbnail(uri,new Size(112,112),null);
                        try{
                            ByteArrayOutputStream bytes=new ByteArrayOutputStream();
                            if(preview.compress(Bitmap.CompressFormat.JPEG,75,bytes))
                                item.put("thumbnail","data:image/jpeg;base64,"+Base64.encodeToString(bytes.toByteArray(),Base64.NO_WRAP));
                        }finally{preview.recycle();}
                    }catch(IOException | RuntimeException unavailable){ /* The draft can still show its name. */ }
                    drafts.put(token,entry);items.put(item);
                }else items.put(publish(service,entry));
            }
        }catch(Exception e){
            if(draft){
                for(int i=0;i<items.length();i++)drafts.remove(items.getJSONObject(i).getString("token"));
            }else if(items.length()>0){
                throw new IOException("已添加 "+items.length()+" 张图片。"+PlatformSocket.message(e),e);
            }
            throw e;
        }
        return items;
    }
    Object publishDraft(EngineService service,String token) throws Exception {
        Documents.Entry entry=drafts.get(token);
        if(entry==null)throw new IOException("图片草稿已失效，请重新选择");
        Object result=publish(service,entry);
        drafts.remove(token);
        return result;
    }
    void discard(String token){drafts.remove(token);}
    private static IOException tooLarge(){return new IOException("单张临时图片上限为 16 MiB，可用「选择图片」登记原图");}
    private Object publish(EngineService service,Documents.Entry entry) throws Exception {
        File dir=new File(context.getFilesDir(),"profile/temporary-content");
        if(!dir.isDirectory() && !dir.mkdirs() && !dir.isDirectory())throw new IOException("无法准备临时图片目录");
        File stage=File.createTempFile("clip-photo-",".fcdata",dir);
        boolean submitted=false;
        try{
            try(InputStream in=docs.resolver.openInputStream(entry.uri);OutputStream out=new FileOutputStream(stage)){
                if(in==null)throw new IOException("无法打开原图");
                byte[] buffer=new byte[64*1024];int total=0,n;
                while((n=in.read(buffer))!=-1){
                    total+=n;
                    if(total>TEMP_LIMIT)throw tooLarge();
                    out.write(buffer,0,n);
                }
                if(total==0 || (entry.size>=0 && entry.size!=total))throw new IOException("原图内容已变化，请重新选择");
            }
            JSONObject args=new JSONObject().put("name",entry.name).put("data",stage.getName());
            CompletableFuture<Object> registered=service.raw("tempPhoto",args);
            registered.whenComplete((value,error)->{if(error!=null)stage.delete();});
            submitted=true;
            return registered.get();
        }finally{if(!submitted)stage.delete();}
    }
}
