package dev.faxcaelestis.android;

import android.content.Context;
import android.net.*;
import android.os.ParcelFileDescriptor;
import java.io.*;
import java.net.*;
import java.nio.charset.StandardCharsets;
import java.util.*;
import java.util.concurrent.*;
import org.json.*;

/** Private return channel for the engine. The kernel identifies the caller's UID. */
final class PlatformSocket implements Closeable {
    final String name="fax-"+UUID.randomUUID();
    private final Context context;
    private final Documents docs;
    private final LocalServerSocket server;
    private final ThreadPoolExecutor workers=new ThreadPoolExecutor(0,24,15,TimeUnit.SECONDS,new SynchronousQueue<>());
    private final Set<LocalSocket> clients=ConcurrentHashMap.newKeySet();
    PlatformSocket(Context context) throws IOException {
        this.context=context; docs=new Documents(context); server=new LocalServerSocket(name);
        new Thread(()-> {
            while (!workers.isShutdown()) try {
                LocalSocket socket=server.accept();
                if (socket.getPeerCredentials().getUid()!=android.os.Process.myUid()) {socket.close();continue;}
                clients.add(socket);
                try {workers.execute(()->serve(socket));}
                catch (RejectedExecutionException e) {clients.remove(socket);socket.close();}
            } catch(IOException e) {break;}
        },"Fax platform listener").start();
    }
    static void write(OutputStream out,JSONObject obj) throws IOException {
        out.write((obj.toString()+"\n").getBytes(StandardCharsets.UTF_8));out.flush();
    }
    private void serve(LocalSocket socket) {
        try (LocalSocket owned=socket) {
            socket.setSoTimeout(15000);
            InputStream input=new BufferedInputStream(socket.getInputStream());OutputStream out=socket.getOutputStream();
            try {
                ByteArrayOutputStream line=new ByteArrayOutputStream();
                int b;
                while ((b=input.read())!=-1 && b!='\n') {
                    if (line.size()>65536) throw new IOException("平台请求过长");
                    line.write(b);
                }
                JSONObject q=new JSONObject(line.toString("UTF-8"));String op=q.getString("op");
                JSONObject response=new JSONObject();
                if ("interfaces".equals(op)) {write(out,response.put("interfaces",interfaces()));return;}
                Uri uri=Uri.parse(q.getString("uri"));
                Documents.Entry entry=docs.resolve(uri,q.optJSONArray("path"));
                switch(op) {
                    case "stat":write(out,response.put("entry",entry.metadata()));break;
                    case "list":write(out,response.put("entries",docs.list(uri,entry)));break;
                    case "open":
                        if (entry.dir) throw new IOException("文件夹不能直接读取");
                        try (ParcelFileDescriptor p=docs.resolver.openFileDescriptor(entry.uri,"r")) {
                            if (p==null) throw new IOException("无法打开源文件");
                            socket.setFileDescriptorsForSend(new FileDescriptor[]{p.getFileDescriptor()});
                            write(out,response);
                        }
                        break;
                    default:throw new IOException("未知平台请求");
                }
            } catch(Exception bad) {write(out,new JSONObject().put("error",message(bad)));}
        } catch(Exception ignored) { /* Engine closed its call or the service stopped. */ }
        finally {clients.remove(socket);}
    }
    static String message(Throwable cause) {
        String text=cause.getMessage();
        return text==null || text.isEmpty() ? cause.getClass().getSimpleName() : text;
    }
    JSONArray interfaces() throws Exception {
        JSONArray list=new JSONArray();
        ConnectivityManager cm=context.getSystemService(ConnectivityManager.class);
        for (Network n:cm.getAllNetworks()) {
            NetworkCapabilities caps=cm.getNetworkCapabilities(n);LinkProperties lp=cm.getLinkProperties(n);
            if (caps==null || lp==null || lp.getInterfaceName()==null
                    || !(caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) || caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET))) continue;
            NetworkInterface iface=NetworkInterface.getByName(lp.getInterfaceName());
            if (iface==null) continue;
            for (LinkAddress la:lp.getLinkAddresses()) if (la.getAddress() instanceof Inet4Address) {
                list.put(new JSONObject().put("name",iface.getName()).put("index",iface.getIndex())
                    .put("ip",la.getAddress().getHostAddress()).put("prefix",la.getPrefixLength()));break;
            }
        }
        return list;
    }
    @Override public void close() throws IOException {
        workers.shutdownNow();server.close();
        for (LocalSocket socket:clients) try {socket.close();}catch(IOException ignored){}
    }
}
