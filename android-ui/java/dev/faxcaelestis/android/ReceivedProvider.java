package dev.faxcaelestis.android;

import android.content.*;
import android.database.*;
import android.net.Uri;
import android.os.*;
import android.provider.OpenableColumns;
import android.webkit.MimeTypeMap;
import java.io.*;
import java.util.*;

/** Issues individual read-only grants for completed downloads and user-copied pictures. */
public final class ReceivedProvider extends ContentProvider {
    static File downloads(Context ctx) throws IOException {
        // Android's emulated external storage rejects both RENAME_NOREPLACE and hard links.
        // Keep verified tasks and resumable partials on the internal filesystem; SAF exports
        // and individual URI grants provide access in the user's chosen file manager.
        File base=new File(ctx.getFilesDir(),"received");
        if (!base.isDirectory() && !base.mkdirs()) throw new IOException("应用接收位置不可用");
        return base.getCanonicalFile();
    }
    static File clipboard(Context ctx) {return new File(ctx.getCacheDir(),"clipboard");}
    static boolean contains(File root,File candidate) throws IOException {
        return candidate.getCanonicalPath().startsWith(root.getCanonicalPath()+File.separator);
    }
    static Uri uri(Context ctx,File file) throws IOException {
        File received=downloads(ctx), images=clipboard(ctx).getCanonicalFile(), which;
        String type;
        if (contains(received,file)) {which=received;type="received";}
        else if (contains(images,file)) {which=images;type="clipboard";}
        else throw new FileNotFoundException("超出应用共享位置");
        Uri.Builder b=new Uri.Builder().scheme("content").authority(ctx.getPackageName()+".received").appendPath(type);
        for(String name:file.getCanonicalPath().substring(which.getPath().length()+1).split("/")) {
            if (!Documents.safeName(name)) throw new FileNotFoundException("无效的文件位置");
            b.appendPath(name);
        }
        return b.build();
    }
    private File resolve(Uri uri) throws IOException {
        List<String> parts=uri.getPathSegments();
        if (parts.size()<2 || !(getContext().getPackageName()+".received").equals(uri.getAuthority())) throw new FileNotFoundException();
        File root;
        switch(parts.get(0)) {
            case "received":root=downloads(getContext());break;
            case "clipboard":root=clipboard(getContext());break;
            default:throw new FileNotFoundException();
        }
        File result=root;
        for (String p:parts.subList(1,parts.size())) {
            if (!Documents.safeName(p)) throw new FileNotFoundException();
            result=new File(result,p);
        }
        if (!contains(root,result) || !result.isFile()) throw new FileNotFoundException();
        return result;
    }
    static String mime(String name) {
        int dot=name.lastIndexOf('.');
        String type=dot==-1?null:MimeTypeMap.getSingleton().getMimeTypeFromExtension(name.substring(dot+1).toLowerCase(Locale.ROOT));
        return type==null?"application/octet-stream":type;
    }
    @Override public boolean onCreate(){return true;}
    @Override public String getType(Uri uri) {try{return mime(resolve(uri).getName());}catch(IOException e){return null;}}
    @Override public Cursor query(Uri uri,String[] projection,String where,String[] args,String sort){
        try {
            File f=resolve(uri);String[] keys=projection==null?new String[]{OpenableColumns.DISPLAY_NAME,OpenableColumns.SIZE}:projection;
            MatrixCursor cursor=new MatrixCursor(keys,1);Object[] row=new Object[keys.length];
            for(int i=0;i<keys.length;i++) {
                if (OpenableColumns.DISPLAY_NAME.equals(keys[i])) row[i]=f.getName();
                if (OpenableColumns.SIZE.equals(keys[i])) row[i]=f.length();
            }
            cursor.addRow(row);return cursor;
        }catch(IOException e){return null;}
    }
    @Override public ParcelFileDescriptor openFile(Uri uri,String mode) throws FileNotFoundException {
        if (!"r".equals(mode)) throw new FileNotFoundException("只读");
        try{return ParcelFileDescriptor.open(resolve(uri),ParcelFileDescriptor.MODE_READ_ONLY);}
        catch(IOException e){throw new FileNotFoundException(e.getMessage());}
    }
    @Override public Uri insert(Uri u,ContentValues v){throw new UnsupportedOperationException();}
    @Override public int update(Uri u,ContentValues v,String w,String[] a){throw new UnsupportedOperationException();}
    @Override public int delete(Uri u,String w,String[] a){throw new UnsupportedOperationException();}
}
