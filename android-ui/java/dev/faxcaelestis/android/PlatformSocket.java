package dev.faxcaelestis.android;

import android.content.Context;
import android.net.*;
import android.os.ParcelFileDescriptor;
import java.io.*;
import java.net.*;
import java.nio.charset.StandardCharsets;
import java.util.*;
import java.util.concurrent.*;
import java.util.function.Consumer;
import java.util.regex.Pattern;
import org.json.*;

/** Private return channel for the engine. The kernel identifies the caller's UID. */
final class PlatformSocket implements Closeable {
    final String name="fax-"+UUID.randomUUID();
    private final Context context;
    private final Documents docs;
    private final Consumer<Boolean> lanState;
    private final LocalServerSocket server;
    private final ThreadPoolExecutor workers=new ThreadPoolExecutor(0,24,15,TimeUnit.SECONDS,new SynchronousQueue<>());
    private final Set<LocalSocket> clients=ConcurrentHashMap.newKeySet();
    PlatformSocket(Context context, Consumer<Boolean> lanState) throws IOException {
        this.context=context; this.lanState=lanState; docs=new Documents(context); server=new LocalServerSocket(name);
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
                if ("interfaces".equals(op)) {
                    JSONArray links=interfaces();
                    lanState.accept(links.length()>0);
                    write(out,response.put("interfaces",links));
                    return;
                }
                if ("clipboardPng".equals(op)) {
                    String name=q.getString("name");
                    if(!name.matches("clip-(photo|share)-[A-Za-z0-9-]+\\.fcdata"))throw new IOException("无效的临时图片");
                    File dir=new File(context.getFilesDir(),"profile/temporary-content").getCanonicalFile();
                    File source=new File(dir,name);
                    if(!source.equals(source.getCanonicalFile()) || !source.isFile())throw new IOException("临时图片已失效");
                    ByteArrayOutputStream png=ClipboardImages.png(context.getContentResolver(),Uri.fromFile(source));
                    write(out,response.put("size",png.size()));
                    png.writeTo(out);
                    return;
                }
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
    // The common Wi-Fi HAL names, including Android's bridged (dual-band) AP.
    private static final Pattern WIFI_INTERFACE = Pattern.compile(
        "(?:ap_br_|br[-_])?(?:wlan|swlan|wifi|softap|ap|sap|mlan)[0-9]+(?:[.-][0-9]+)?",
        Pattern.CASE_INSENSITIVE);

    private static boolean wifiFacing(String name) {
        if (WIFI_INTERFACE.matcher(name).matches()) return true;
        // Some vendors use another name, or put IPv4 on a plain bridge such as br0.
        // Use kernel Wi-Fi/bridge membership if readable; a private address alone
        // does not identify a Wi-Fi link (cellular networks and VPNs use them too).
        File sys = new File("/sys/class/net", name);
        if (new File(sys, "phy80211").exists()) return true;
        String[] members = new File(sys, "brif").list();
        if (members != null) for (String member : members) {
            if (WIFI_INTERFACE.matcher(member).matches() ||
                    new File("/sys/class/net/" + member, "phy80211").exists()) return true;
        }
        return false;
    }

    private static void addLink(JSONArray list, NetworkInterface iface, InetAddress ip, int prefix) throws JSONException {
        list.put(new JSONObject().put("name", iface.getName()).put("index", iface.getIndex())
            .put("ip", ip.getHostAddress()).put("prefix", prefix));
    }

    private static LinkAddress lanIPv4(LinkProperties properties) {
        for (LinkAddress address : properties.getLinkAddresses()) {
            if (address.getAddress() instanceof Inet4Address && address.getPrefixLength() > 0) return address;
        }
        return null;
    }

    JSONArray interfaces() throws Exception {
        JSONArray list = new JSONArray();
        Set<String> otherNetworks = new HashSet<>();
        Map<String, LinkAddress> lan = new HashMap<>();
        ConnectivityManager cm = context.getSystemService(ConnectivityManager.class);
        for (Network n : cm.getAllNetworks()) {
            LinkProperties lp = cm.getLinkProperties(n);
            if (lp == null || lp.getInterfaceName() == null) continue;
            NetworkCapabilities caps = cm.getNetworkCapabilities(n);
            if (caps == null) continue;
            if (!caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN) &&
                    (caps.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) || caps.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET))) {
                LinkAddress address = lanIPv4(lp);
                if (address != null) lan.put(lp.getInterfaceName(), address);
            } else {
                otherNetworks.add(lp.getInterfaceName());
            }
        }
        Enumeration<NetworkInterface> interfaces;
        try { interfaces = NetworkInterface.getNetworkInterfaces(); }
        catch (SocketException | NullPointerException unavailable) { return list; } // pre-Android 12 virtual-interface race
        while (interfaces != null && interfaces.hasMoreElements()) {
            NetworkInterface iface = interfaces.nextElement();
            String name = iface.getName();
            if (iface.getIndex() <= 0) continue;
            LinkAddress address = lan.get(name);
            if (address != null) {
                addLink(list, iface, address.getAddress(), address.getPrefixLength());
                continue;
            }
            if (otherNetworks.contains(name)) continue;
            // A tethering downstream need not be a ConnectivityManager.Network,
            // even when some other Wi-Fi network is concurrently active.
            try {
                if (!iface.isUp() || iface.isLoopback() || iface.isPointToPoint() || !iface.supportsMulticast()) continue;
                for (InterfaceAddress binding : iface.getInterfaceAddresses()) {
                    InetAddress ip = binding.getAddress();
                    int prefix = binding.getNetworkPrefixLength();
                    if (!(ip instanceof Inet4Address) || !ip.isSiteLocalAddress() || prefix <= 0 || prefix >= 32) continue;
                    if (wifiFacing(name)) addLink(list, iface, ip, prefix);
                    break;
                }
            } catch (SocketException | SecurityException unavailable) { /* Interface removed or hidden by this device. */ }
        }
        return list;
    }
    @Override public void close() throws IOException {
        workers.shutdownNow();server.close();
        for (LocalSocket socket:clients) try {socket.close();}catch(IOException ignored){}
    }
}
