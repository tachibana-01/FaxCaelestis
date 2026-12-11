package dev.faxcaelestis.android;

import android.content.ContentResolver;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.net.Uri;
import java.io.*;

/** Converts clipboard content at full resolution within the existing clipboard budget. */
final class ClipboardImages {
    static synchronized ByteArrayOutputStream png(ContentResolver resolver,Uri uri) throws IOException {
        BitmapFactory.Options bounds=new BitmapFactory.Options();bounds.inJustDecodeBounds=true;
        try(InputStream in=resolver.openInputStream(uri)){BitmapFactory.decodeStream(in,null,bounds);}
        if(bounds.outWidth<=0 || bounds.outHeight<=0 || (long)bounds.outWidth*bounds.outHeight>16000000L)
            throw new IOException("图片尺寸超过剪贴板限制或格式不支持，可获取原文件");
        ByteArrayOutputStream bytes=new ByteArrayOutputStream();
        if("image/png".equals(bounds.outMimeType)){
            try(InputStream in=resolver.openInputStream(uri)){
                byte[] buf=new byte[65536];int n;
                while((n=in.read(buf))!=-1){if(bytes.size()+n>16<<20)throw new IOException("剪贴板图片上限为 16 MiB");bytes.write(buf,0,n);}
            }
        }else{
            Bitmap bitmap;
            try(InputStream in=resolver.openInputStream(uri)){bitmap=BitmapFactory.decodeStream(in);}
            if(bitmap==null)throw new IOException("无法读取图片");
            try{
                OutputStream bounded=new OutputStream(){
                    @Override public void write(int b) throws IOException {if(bytes.size()>=16<<20)throw new IOException("剪贴板图片超过 16 MiB");bytes.write(b);}
                    @Override public void write(byte[] b,int off,int len) throws IOException {
                        if(len>(16<<20)-bytes.size())throw new IOException("剪贴板图片超过 16 MiB");
                        bytes.write(b,off,len);
                    }
                };
                if(!bitmap.compress(Bitmap.CompressFormat.PNG,100,bounded))throw new IOException("图片无法在 16 MiB 内复制，可获取原文件");
            }finally{bitmap.recycle();}
        }
        if(bytes.size()>16<<20)throw new IOException("剪贴板图片上限为 16 MiB，可共享原文件");
        return bytes;
    }
}
