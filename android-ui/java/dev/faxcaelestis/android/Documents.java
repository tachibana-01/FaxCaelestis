package dev.faxcaelestis.android;

import android.content.*;
import android.database.Cursor;
import android.net.Uri;
import android.provider.DocumentsContract;
import android.provider.DocumentsContract.Document;
import android.provider.OpenableColumns;
import org.json.*;
import java.io.*;
import java.util.*;

/** Only provider-returned children of an expressly retained SAF root can be opened. */
final class Documents {
    static final String[] COLUMNS = {Document.COLUMN_DOCUMENT_ID, Document.COLUMN_DISPLAY_NAME,
            Document.COLUMN_MIME_TYPE, Document.COLUMN_SIZE, Document.COLUMN_LAST_MODIFIED, Document.COLUMN_FLAGS};
    final ContentResolver resolver;
    private final Context context;
    Documents(Context context) { this.context=context; resolver = context.getContentResolver(); }

    static final class Entry {
        final Uri uri;
        final String id, name, mime;
        final long size, modified;
        final int flags;
        final boolean dir;
        Entry(Uri uri, Cursor cursor) throws IOException {
            this.uri = uri;
            id = cursor.getString(0); name = cursor.getString(1); mime = cursor.getString(2);
            if (id == null || name == null || mime == null) throw new IOException("无法读取文档信息");
            dir = Document.MIME_TYPE_DIR.equals(mime);
            flags=cursor.getInt(5);
            size = dir || cursor.isNull(3) || (flags & Document.FLAG_VIRTUAL_DOCUMENT) != 0 ? -1 : cursor.getLong(3);
            modified = cursor.isNull(4) ? 0 : cursor.getLong(4);
        }
        Entry(Uri uri,String name,String mime,long size){
            this.uri=uri;this.id=uri.toString();this.name=name;this.mime=mime;
            this.size=size;modified=0;flags=0;dir=false;
        }
        JSONObject metadata() throws JSONException {
            return new JSONObject().put("name", name).put("dir",dir).put("size",size).put("modified",modified);
        }
    }

    void requireGrant(Uri root, boolean write) throws IOException {
        if ("content".equals(root.getScheme())) for (UriPermission g : resolver.getPersistedUriPermissions()) {
            if (g.getUri().equals(root) && g.isReadPermission() && (!write || g.isWritePermission())) return;
        }
        throw new IOException("系统文件访问授权已失效，请重新选择");
    }

    static boolean safeName(String name) {
        return name != null && !name.isEmpty() && name.length() <= 255 && !name.equals(".") && !name.equals("..")
            && name.indexOf('/') < 0 && name.indexOf('\\') < 0 && name.indexOf(0) < 0
            && !name.regionMatches(true, 0,".faxcaelestis-",0,".faxcaelestis-".length());
    }
    static Uri rootDocument(Uri root) {
        return DocumentsContract.isTreeUri(root) ? DocumentsContract.buildDocumentUriUsingTree(root, DocumentsContract.getTreeDocumentId(root)) : root;
    }
    Entry info(Uri doc) throws IOException {
        if(!DocumentsContract.isTreeUri(doc) && !DocumentsContract.isDocumentUri(context,doc))return mediaInfo(doc);
        try (Cursor c = resolver.query(doc,COLUMNS,null,null,null)) {
            if (c == null || !c.moveToFirst()) throw new FileNotFoundException("系统文件已不可用");
            return new Entry(doc,c);
        }
    }
    // Photo Picker URIs expose OpenableColumns, not SAF document IDs or child paths.
    Entry mediaInfo(Uri uri) throws IOException {
        String mime=resolver.getType(uri);
        if(mime==null)throw new IOException("无法读取资源类型");
        try(Cursor c=resolver.query(uri,new String[]{OpenableColumns.DISPLAY_NAME,OpenableColumns.SIZE},null,null,null)){
            if(c==null || !c.moveToFirst())throw new FileNotFoundException("图片已不可用");
            String name=c.getString(0);
            if(!safeName(name))throw new IOException("无法读取图片名称");
            return new Entry(uri,name,mime,c.isNull(1)?-1:c.getLong(1));
        }
    }
    private List<Entry> children(Uri tree, String parent, String wanted) throws IOException {
        if (!DocumentsContract.isTreeUri(tree)) throw new FileNotFoundException("此授权不含子目录");
        Uri query = DocumentsContract.buildChildDocumentsUriUsingTree(tree,parent);
        List<Entry> entries = new ArrayList<>();
        Set<String> names = new TreeSet<>(String.CASE_INSENSITIVE_ORDER);
        try (Cursor c = resolver.query(query,COLUMNS,null,null,null)) {
            if (c == null || c.getExtras().getBoolean(DocumentsContract.EXTRA_LOADING)
                    || c.getExtras().getString(DocumentsContract.EXTRA_ERROR) != null) throw new IOException("文档提供程序尚未返回完整目录");
            while (c.moveToNext()) {
                String name=c.getString(1);
                if (!safeName(name)) continue;
                if (names.size()>=4096) throw new IOException("目录超过 4096 项，请开放较小的子目录");
                if (!names.add(name)) throw new IOException("系统目录中有无法区分的同名项目");
                // A path lookup still checks all names for ambiguity but only
                // builds a provider URI and metadata for the requested child.
                if (wanted!=null && !wanted.equals(name)) continue;
                entries.add(new Entry(DocumentsContract.buildDocumentUriUsingTree(tree,c.getString(0)),c));
            }
        }
        return entries;
    }
    Entry resolve(Uri root, JSONArray names) throws Exception {
        requireGrant(root,false);
        Entry entry=info(rootDocument(root));
        if (names == null) return entry;
        if (names.length() > 128) throw new IOException("目录层级过深");
        for (int i=0; i<names.length(); i++) {
            String name=names.getString(i);
            if (!entry.dir || !safeName(name)) throw new FileNotFoundException("资源位置无效");
            List<Entry> match=children(root,entry.id,name);
            if (match.isEmpty()) throw new FileNotFoundException("此资源已移除或移动");
            entry=match.get(0);
        }
        return entry;
    }
    JSONArray list(Uri root, Entry entry) throws Exception {
        if (!entry.dir) throw new IOException("此项目不是目录");
        JSONArray out=new JSONArray();
        for (Entry child:children(root,entry.id,null)) out.put(child.metadata());
        return out;
    }
}
