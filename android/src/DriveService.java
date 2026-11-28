package io.sparedrive.app;

import android.Manifest;
import android.app.Notification;
import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.app.Service;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.net.ConnectivityManager;
import android.net.LinkProperties;
import android.net.Network;
import android.net.NetworkCapabilities;
import android.net.Uri;
import android.net.wifi.WifiManager;
import android.os.BatteryManager;
import android.os.Build;
import android.os.Environment;
import android.os.Handler;
import android.os.IBinder;
import android.os.Looper;
import android.os.ParcelFileDescriptor;
import android.os.PowerManager;
import android.os.SystemClock;
import android.util.Base64;
import android.util.Log;

import org.json.JSONObject;

import java.io.BufferedReader;
import java.io.File;
import java.io.InputStreamReader;
import java.net.Inet4Address;
import java.net.InetAddress;
import java.net.NetworkInterface;
import java.security.SecureRandom;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
import java.util.regex.Pattern;

import mobile.Drive;
import mobile.Mobile;

public final class DriveService extends Service {
    static final String START = "start";
    static final String DRAIN = "drain";
    static final String STOP = "stop";
    static final String OPEN_TUNNEL = "open-tunnel";
    static final String CLOSE_TUNNEL = "close-tunnel";
    static final String LAN_NAME_URL = "http://sparedrive.local:9876";
    static final String PRIVATE_IP = "private_management_ip";
    static final String SHARED_STORAGE = "shared_storage";
    static final String TRASH_DAYS = "trash_days";
    private static final String EXPORT_BACKUP = "export-backup";
    private static final String RESTORE_BACKUP = "restore-backup";
    private static final String CHANNEL = "sparedrive";
    private static final int NOTIFICATION = 9876;
    private static final int IDLE_SECONDS = 20 * 60;
    private static final long TUNNEL_START_TIMEOUT_MS = 40_000;
    private static final Pattern QUICK_URL = Pattern.compile("https://[a-z0-9-]+\\.trycloudflare\\.com");
    static final State state = new State();
    private static Drive ownerDrive;

    static final class State {
        boolean running, starting, draining, protecting, tunnelStarting, backupRunning, importingDirect;
        int transfers, pending, active, percent = -1, temperature = -1;
        long uploadRate, downloadRate;
        String ip = "", publicUrl = "", message = "", tunnelMessage = "", backupMessage = "";
        boolean mdns;

        String lanUrl() { return ip.isEmpty() ? "" : "http://" + ip + ":9876"; }
    }

    private final Handler ui = new Handler(Looper.getMainLooper());
    private final ExecutorService disk = Executors.newSingleThreadExecutor();
    private final ExecutorService discovery = Executors.newSingleThreadExecutor();
    private PowerManager.WakeLock wake;
    private WifiManager.WifiLock wifi;
    private WifiManager.MulticastLock multicast;
    private Drive drive;
    private boolean destroyed;
    private boolean closing;
    private boolean drainRequested;
    private long lastTick, up, down;
    private long thermalStop;
    private Tunnel tunnel;
    private String lastNotification = "";
    private final Runnable tick = this::update;

    static SharedPreferences prefs(Context context) {
        return context.getSharedPreferences("drive", MODE_PRIVATE);
    }

    static File dataDirectory(Context context) {
        return new File(context.getFilesDir(), sharedEnabled(context) ? "sparedrive-shared" : "sparedrive");
    }

    static boolean sharedEnabled(Context context) {
        return prefs(context).getBoolean(SHARED_STORAGE, false);
    }

    static File sharedRoot() {
        return new File(Environment.getExternalStorageDirectory(), "SpareDrive");
    }

    static boolean hasSharedAccess(Context context) {
        if (Build.VERSION.SDK_INT >= 30) return Environment.isExternalStorageManager();
        return Environment.isExternalStorageLegacy()
            && context.checkSelfPermission(Manifest.permission.WRITE_EXTERNAL_STORAGE) == PackageManager.PERMISSION_GRANTED
            && context.checkSelfPermission(Manifest.permission.READ_EXTERNAL_STORAGE) == PackageManager.PERMISSION_GRANTED;
    }

    static String ownerCode() throws Exception {
        if (ownerDrive == null || !state.running || state.draining) throw new IllegalStateException("请先启动云盘服务");
        return ownerDrive.newOwnerCode();
    }

    static boolean backupAvailable() {
        return !state.running && !state.starting && !state.backupRunning;
    }

    static void requestBackup(Context context, Uri uri, boolean export) {
        if (!backupAvailable()) {
            state.backupMessage = "请先停止云盘服务并等待当前备份操作完成";
            return;
        }
        state.backupRunning = true;
        state.backupMessage = export ? "正在导出备份…" : "正在恢复备份…";
        Intent intent = new Intent(context, DriveService.class)
            .setAction(export ? EXPORT_BACKUP : RESTORE_BACKUP).setData(uri);
        try {
            context.startForegroundService(intent);
        } catch (IllegalStateException | SecurityException error) {
            state.backupRunning = false;
            state.backupMessage = "系统限制了后台启动，请返回 App 重试";
            Log.w("SpareDrive", "Backup launch restricted", error);
        }
    }

    static synchronized String password(Context context) {
        SharedPreferences prefs = prefs(context);
        String current = prefs.getString("password", "");
        if (!current.isEmpty()) return current;
        byte[] key = new byte[15];
        new SecureRandom().nextBytes(key);
        String value = Base64.encodeToString(key, Base64.NO_PADDING | Base64.NO_WRAP | Base64.URL_SAFE);
        prefs.edit().putString("password", value).commit();
        return value;
    }

    static void request(Context context, String action) {
        Intent intent = new Intent(context, DriveService.class).setAction(action);
        try {
            if (START.equals(action)) context.startForegroundService(intent);
            else context.startService(intent);
        } catch (IllegalStateException | SecurityException error) {
            state.message = "系统限制了后台启动，请从 App 打开服务";
            Log.w("SpareDrive", "Service launch restricted", error);
        }
    }

    private final BroadcastReceiver battery = new BroadcastReceiver() {
        @Override public void onReceive(Context context, Intent intent) {
            state.temperature = intent.getIntExtra(BatteryManager.EXTRA_TEMPERATURE, -1);
            int level = intent.getIntExtra(BatteryManager.EXTRA_LEVEL, -1);
            int scale = intent.getIntExtra(BatteryManager.EXTRA_SCALE, 100);
            state.percent = level < 0 || scale <= 0 ? -1 : level * 100 / scale;
            boolean cool = state.temperature < 430;
            state.protecting = !cool || state.percent >= 0 && state.percent < 15;
            if (drive != null) {
                drive.setProtection(state.protecting);
                if (state.temperature >= 480 && thermalStop == 0) {
                    thermalStop = SystemClock.elapsedRealtime() + 120_000;
                    drain("电池温度过高，正在关闭服务");
                }
            }
        }
    };

    @Override public void onCreate() {
        super.onCreate();
        NotificationManager manager = getSystemService(NotificationManager.class);
        manager.createNotificationChannel(new NotificationChannel(CHANNEL, "SpareDrive 服务", NotificationManager.IMPORTANCE_LOW));
        Intent currentBattery = registerReceiver(battery, new IntentFilter(Intent.ACTION_BATTERY_CHANGED));
        if (currentBattery != null) battery.onReceive(this, currentBattery);
    }

    @Override public int onStartCommand(Intent intent, int flags, int id) {
        String action = intent == null ? START : intent.getAction();
        if (START.equals(action)) {
            startForeground(NOTIFICATION, notification());
            startDrive();
        } else if (EXPORT_BACKUP.equals(action) || RESTORE_BACKUP.equals(action)) {
            startForeground(NOTIFICATION, notification());
            runBackup(intent.getData(), EXPORT_BACKUP.equals(action));
        } else if (DRAIN.equals(action) && !state.backupRunning) {
            drain("等待当前传输完成");
        } else if (STOP.equals(action) && !state.backupRunning) {
            stopDrive("服务已关闭");
        } else if (OPEN_TUNNEL.equals(action)) {
            startTunnel();
        } else if (CLOSE_TUNNEL.equals(action)) {
            stopTunnel("");
        }
        if (drive == null && !state.starting && !state.backupRunning && !closing) stopSelf();
        return START_NOT_STICKY;
    }

    private void startDrive() {
        if (drive != null || state.starting || state.backupRunning || closing) return;
        if (sharedEnabled(this) && !hasSharedAccess(this)) {
            state.message = "共享目录权限已失效，请在设置中重新授权或切回应用专属目录";
            return;
        }
        if (state.temperature >= 480) {
            state.message = "电池温度过高，冷却后可重新启动";
            stopSelf();
            return;
        }
        state.starting = true;
        state.message = "";
        state.tunnelMessage = "";
        DriveTile.invalidate(this);
        acquireLocks();
        String key = password(this);
        File location = dataDirectory(this);
        String files = sharedEnabled(this) ? sharedRoot().getAbsolutePath() : "";
        int trashDays = prefs(this).getInt(TRASH_DAYS, 0);
        disk.execute(() -> {
            try {
                Drive opened = Mobile.start(location.getAbsolutePath(), files, key, trashDays, new Thumbnails());
                ui.post(() -> {
                    state.starting = false;
                    if (destroyed) {
                        new Thread(opened::stop, "sparedrive-stop").start();
                        return;
                    }
                    drive = opened;
                    ownerDrive = opened;
                    state.running = true;
                    drive.setProtection(state.protecting);
                    DriveTile.invalidate(this);
                    if (drainRequested) drain("正在关闭服务");
                    update();
                });
            } catch (Exception error) {
                Log.e("SpareDrive", "Could not start drive", error);
                ui.post(() -> {
                    state.starting = false;
                    state.message = "服务启动失败 · " + error.getMessage();
                    stopSelf();
                });
            }
        });
    }

    private void runBackup(Uri uri, boolean export) {
        if (sharedEnabled(this) && (!export || !hasSharedAccess(this))) {
            state.backupMessage = export ? "请重新授权共享目录" : "请先切回应用专属目录再恢复备份";
            state.backupRunning = false;
            stopForeground(STOP_FOREGROUND_REMOVE);
            return;
        }
        PowerManager manager = getSystemService(PowerManager.class);
        wake = manager.newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "SpareDrive:backup");
        wake.acquire();
        disk.execute(() -> {
            String note;
            try (ParcelFileDescriptor descriptor = getContentResolver().openFileDescriptor(uri, export ? "w" : "r")) {
                if (descriptor == null) throw new java.io.IOException("文件不可用");
                String directory = dataDirectory(this).getAbsolutePath();
                String files = sharedEnabled(this) ? sharedRoot().getAbsolutePath() : "";
                int fd = descriptor.detachFd();
                if (export) Mobile.exportBackup(directory, files, fd);
                else Mobile.restoreBackup(directory, fd);
                note = export ? "备份已导出 · 请保留到恢复验证完成" : "备份已恢复 · 可以启动云盘";
            } catch (Exception error) {
                note = (export ? "导出失败 · 请勿使用未完成的备份" : "恢复失败 · 原有数据未被覆盖")
                    + "\n" + error.getMessage();
                Log.w("SpareDrive", "Backup operation failed", error);
            }
            String result = note;
            ui.post(() -> {
                state.backupMessage = result;
                state.backupRunning = false;
                if (wake != null && wake.isHeld()) wake.release();
                stopForeground(STOP_FOREGROUND_REMOVE);
                stopSelf();
            });
        });
    }

    @SuppressWarnings("deprecation")
    private void acquireLocks() {
        wake = getSystemService(PowerManager.class).newWakeLock(PowerManager.PARTIAL_WAKE_LOCK, "SpareDrive:server");
        wake.acquire();
        WifiManager manager = getApplicationContext().getSystemService(WifiManager.class);
        if (manager == null) return;
        wifi = manager.createWifiLock(WifiManager.WIFI_MODE_FULL_HIGH_PERF, "SpareDrive:network");
        multicast = manager.createMulticastLock("SpareDrive:mDNS");
        wifi.acquire();
        multicast.acquire();
    }

    private void drain(String note) {
        state.message = note;
        if (drive == null) {
            drainRequested = true;
            return;
        }
        drive.drain();
        state.draining = true;
        DriveTile.invalidate(this);
    }

    private void update() {
        ui.removeCallbacks(tick);
        if (drive == null || closing) return;
        try {
            JSONObject status = new JSONObject(drive.status());
            state.active = status.getInt("Active");
            state.transfers = status.getInt("Transfers");
            state.pending = status.getInt("PendingUploads");
            long now = SystemClock.elapsedRealtime();
            long sent = status.getLong("DownBytes");
            long received = status.getLong("UpBytes");
            if (lastTick != 0) {
                long delta = Math.max(1, now - lastTick);
                state.uploadRate = Math.max(0, (received - up) * 1000 / delta);
                state.downloadRate = Math.max(0, (sent - down) * 1000 / delta);
            }
            lastTick = now;
            up = received;
            down = sent;
            if (thermalStop != 0 && now >= thermalStop) {
                stopDrive("电池过热，服务已关闭");
                return;
            }
            if (state.active == 0 && state.pending == 0) {
                if (state.draining) {
                    stopDrive(thermalStop == 0 ? "服务已关闭" : "电池过热，服务已关闭");
                    return;
                }
                if (prefs(this).getBoolean("idle", true) && status.getLong("IdleSeconds") >= IDLE_SECONDS) {
                    stopDrive("空闲 20 分钟，服务已关闭");
                    return;
                }
            }
        } catch (Exception error) {
            Log.w("SpareDrive", "Could not read drive status", error);
        }
        updateDiscovery();
        String note = notificationText();
        if (!note.equals(lastNotification)) {
            lastNotification = note;
            getSystemService(NotificationManager.class).notify(NOTIFICATION, notification());
        }
        ui.postDelayed(tick, 1000);
    }

    private void updateDiscovery() {
        String address = localAddress();
        if (address.equals(state.ip)) return;
        state.ip = address;
        state.mdns = false;
        Drive active = drive;
        discovery.execute(() -> {
            boolean success = false;
            try {
                active.advertise(address);
                success = !address.isEmpty();
            } catch (Exception error) {
                Log.w("SpareDrive", "Could not advertise mDNS", error);
            }
            boolean advertised = success;
            ui.post(() -> {
                if (drive == active && address.equals(state.ip)) state.mdns = advertised;
            });
        });
    }

    private String localAddress() {
        ConnectivityManager connectivity = getSystemService(ConnectivityManager.class);
        Network active = connectivity.getActiveNetwork();
        if (active != null) {
            LinkProperties link = connectivity.getLinkProperties(active);
            if (link != null && isLan(link.getInterfaceName())) {
                for (android.net.LinkAddress address : link.getLinkAddresses()) {
                    if (address.getAddress() instanceof Inet4Address) return address.getAddress().getHostAddress();
                }
            }
        }
        try {
            for (NetworkInterface network : Collections.list(NetworkInterface.getNetworkInterfaces())) {
                if (!network.isUp() || !isLan(network.getName())) continue;
                for (InetAddress address : Collections.list(network.getInetAddresses())) {
                    if (address instanceof Inet4Address) return address.getHostAddress();
                }
            }
        } catch (Exception error) {
            Log.w("SpareDrive", "Could not read local interfaces", error);
        }
        return "";
    }

    private static boolean isLan(String name) {
        return name != null && (name.startsWith("wlan") || name.startsWith("ap") || name.startsWith("eth")
            || name.startsWith("swlan") || name.startsWith("p2p"));
    }

    static String privateAddress(String value) {
        String[] parts = value.trim().split("\\.", -1);
        if (parts.length != 4) return "";
        int[] ip = new int[4];
        for (int i = 0; i < ip.length; i++) {
            if (!parts[i].matches("[0-9]{1,3}")) return "";
            ip[i] = Integer.parseInt(parts[i]);
            if (ip[i] > 255) return "";
        }
        if (!(ip[0] == 10 || ip[0] == 172 && ip[1] >= 16 && ip[1] <= 31 || ip[0] == 192 && ip[1] == 168
                || ip[0] == 100 && ip[1] >= 64 && ip[1] <= 127)) return "";
        return ip[0] + "." + ip[1] + "." + ip[2] + "." + ip[3];
    }

    static String detectedVPNAddress(Context context) {
        ConnectivityManager connectivity = context.getSystemService(ConnectivityManager.class);
        for (Network network : connectivity.getAllNetworks()) {
            NetworkCapabilities capabilities = connectivity.getNetworkCapabilities(network);
            LinkProperties links = connectivity.getLinkProperties(network);
            if (links == null || capabilities == null || !capabilities.hasTransport(NetworkCapabilities.TRANSPORT_VPN)) continue;
            for (android.net.LinkAddress address : links.getLinkAddresses()) {
                String candidate = privateAddress(address.getAddress().getHostAddress());
                if (!candidate.isEmpty()) return candidate;
            }
        }
        return "";
    }

    private Notification notification() {
        Intent open = new Intent(this, MainActivity.class);
        PendingIntent activity = PendingIntent.getActivity(this, 0, open, PendingIntent.FLAG_IMMUTABLE);
        Intent stop = new Intent(this, DriveService.class).setAction(DRAIN);
        PendingIntent stopAction = PendingIntent.getService(this, 1, stop, PendingIntent.FLAG_IMMUTABLE);
        Notification.Builder builder = new Notification.Builder(this, CHANNEL).setSmallIcon(R.drawable.sparedrive)
            .setContentTitle("SpareDrive").setContentText(notificationText()).setContentIntent(activity)
            .setOngoing(true).setOnlyAlertOnce(true);
        if (!state.backupRunning) builder.addAction(new Notification.Action.Builder(null, "停服", stopAction).build());
        return builder.build();
    }

    private String notificationText() {
        if (state.backupRunning) return state.backupMessage;
        if (state.draining) return "等待当前传输完成";
        if (state.protecting) return "电量或温度保护已开启";
        return state.running ? state.active + " 个活跃请求 · " + state.transfers + " 个传输" : "正在启动";
    }

    private void stopDrive(String note) {
        if (closing) return;
        closing = true;
        state.message = note;
        ui.removeCallbacks(tick);
        stopTunnel("");
        Drive active = drive;
        drive = null;
        if (ownerDrive == active) ownerDrive = null;
        if (active != null) {
            disk.execute(() -> {
                active.stop();
                ui.post(this::finishStop);
            });
        } else {
            finishStop();
        }
    }

    private void finishStop() {
        state.running = false;
        state.draining = false;
        state.ip = "";
        state.mdns = false;
        state.active = state.transfers = state.pending = 0;
        state.uploadRate = state.downloadRate = 0;
        stopForeground(STOP_FOREGROUND_REMOVE);
        stopSelf();
        DriveTile.invalidate(this);
    }

    @Override public void onDestroy() {
        destroyed = true;
        ui.removeCallbacks(tick);
        unregisterReceiver(battery);
        stopTunnel("");
        if (drive != null) stopDrive("服务已关闭");
        if (wake != null && wake.isHeld()) wake.release();
        if (wifi != null && wifi.isHeld()) wifi.release();
        if (multicast != null && multicast.isHeld()) multicast.release();
        discovery.shutdownNow();
        disk.shutdown();
        super.onDestroy();
    }

    @Override public IBinder onBind(Intent intent) { return null; }

    private void startTunnel() {
        if (drive == null || closing || state.draining || state.importingDirect || tunnel != null || !state.publicUrl.isEmpty()) return;
        SharedPreferences preferences = prefs(this);
        if (DirectSettings.selected(preferences)) {
            try {
                DirectSettings settings = DirectSettings.load(preferences);
                drive.startDirect(settings.ipv6, settings.port, settings.url, DirectSettings.savedPEM(preferences));
                state.publicUrl = settings.url;
                state.tunnelMessage = "直连监听已开启，请用其他网络验证公网地址";
                drive.setPublicURL(settings.url);
            } catch (Exception error) {
                state.tunnelMessage = "直连启动失败 · " + error.getMessage();
            }
            return;
        }
        if (FrpSettings.selected(preferences)) {
            startFrp();
            return;
        }
        drive.setFRPProxyKey("");
        startTunnelAttempt(false);
    }

    private void startFrp() {
        FrpSettings settings;
        try {
            settings = FrpSettings.load(prefs(this));
        } catch (Exception error) {
            state.tunnelMessage = "请检查 FRP 远程连接设置";
            return;
        }
        // Keep the gateway check enabled until the next Cloudflare start.
        drive.setFRPProxyKey(settings.token);
        Tunnel attempt = new Tunnel(false, true);
        beginTunnel(attempt, "正在连接 FRP 节点…", "FRP 注册超时，请检查节点地址、端口和证书");
        new Thread(() -> runFrp(attempt, settings), "sparedrive-frpc").start();
    }

    private void runFrp(Tunnel attempt, FrpSettings settings) {
        File config = null;
        File trust = null;
        try {
            String address = resolveFrpNode(settings.server);
            config = File.createTempFile("sparedrive-frpc-", ".json", getCacheDir());
            trust = File.createTempFile("sparedrive-frpc-", ".pem", getCacheDir());
            settings.write(config, trust, address);
            File binary = new File(getApplicationInfo().nativeLibraryDir, "libfrpc.so");
            ProcessBuilder builder = tunnelProcess(new ProcessBuilder(binary.toString(), "-c", config.getAbsolutePath()));
            superviseTunnel(attempt, builder, settings.publicUrl, settings.token);
        } catch (Exception error) {
            Log.w("SpareDriveTunnel", "Could not prepare FRP configuration", error);
            ui.post(() -> finishTunnelAttempt(attempt, "FRP 配置无法加载，请检查证书和节点设置"));
        } finally {
            if (config != null) config.delete();
            if (trust != null) trust.delete();
        }
    }

    private String resolveFrpNode(String host) throws java.net.UnknownHostException {
        ConnectivityManager connectivity = getSystemService(ConnectivityManager.class);
        Network network = connectivity.getActiveNetwork();
        // Use Android's resolver because the bundled frpc is built without cgo.
        InetAddress[] addresses = network == null ? InetAddress.getAllByName(host) : network.getAllByName(host);
        for (InetAddress address : addresses) {
            if (address instanceof Inet4Address) return address.getHostAddress();
        }
        return addresses[0].getHostAddress();
    }

    private void startTunnelAttempt(boolean fallback) {
        SharedPreferences preferences = prefs(this);
        String fixed = preferences.getString("tunnel_url", "");
        String token = preferences.getString("tunnel_token", "");
        ConnectivityManager connectivity = getSystemService(ConnectivityManager.class);
        Network active = connectivity.getActiveNetwork();
        LinkProperties link = active == null ? null : connectivity.getLinkProperties(active);
        String protocol = fallback ? "auto" : "http2";
        String edgeIP = !fallback && hasIPv4Route(link) ? "4" : "auto";
        File binary = new File(getApplicationInfo().nativeLibraryDir, "libcloudflared.so");
        List<String> command = new ArrayList<>();
        Collections.addAll(command, binary.toString(), "tunnel", "--no-autoupdate",
            "--protocol", protocol, "--edge-ip-version", edgeIP);
        if (token.isEmpty()) {
            Collections.addAll(command, "--url", "http://127.0.0.1:9877");
        } else {
            command.add("run");
        }
        Tunnel attempt = new Tunnel(fallback, false);
        beginTunnel(attempt, fallback ? "正在尝试备用公网连接…" : "正在连接 Cloudflare…",
            "公网隧道注册超时，可切换 K30 的网络后重试");
        String resolvers = networkResolvers(link);
        Log.i("SpareDriveTunnel", "Starting tunnel with protocol " + protocol + ", edge IP " + edgeIP);
        ProcessBuilder builder = tunnelProcess(new ProcessBuilder(command));
        builder.environment().put("SPAREDRIVE_DNS", resolvers);
        if (!token.isEmpty()) builder.environment().put("TUNNEL_TOKEN", token);
        new Thread(() -> superviseTunnel(attempt, builder, fixed, token), "sparedrive-tunnel").start();
    }

    private void beginTunnel(Tunnel attempt, String message, String timeout) {
        attempt.timeout = () -> finishTunnelAttempt(attempt, timeout);
        tunnel = attempt;
        state.tunnelStarting = true;
        state.tunnelMessage = message;
        ui.postDelayed(attempt.timeout, TUNNEL_START_TIMEOUT_MS);
    }

    private static boolean hasIPv4Route(LinkProperties link) {
        if (link != null) {
            for (android.net.RouteInfo route : link.getRoutes()) {
                if (route.isDefaultRoute() && route.getDestination().getAddress() instanceof Inet4Address) return true;
            }
        }
        return false;
    }

    private static String networkResolvers(LinkProperties properties) {
        List<String> addresses = new ArrayList<>();
        if (properties != null) {
            for (InetAddress resolver : properties.getDnsServers()) {
                if (resolver instanceof Inet4Address) addresses.add(0, resolver.getHostAddress());
                else addresses.add(resolver.getHostAddress());
            }
        }
        return String.join(",", addresses);
    }

    private ProcessBuilder tunnelProcess(ProcessBuilder builder) {
        builder.redirectErrorStream(true).directory(getFilesDir());
        builder.environment().put("HOME", getFilesDir().getAbsolutePath());
        builder.environment().put("TMPDIR", getCacheDir().getAbsolutePath());
        builder.environment().put("GOMAXPROCS", "2");
        builder.environment().put("GOGC", "60");
        builder.environment().put("GOMEMLIMIT", "24MiB");
        return builder;
    }

    private void superviseTunnel(Tunnel attempt, ProcessBuilder builder, String fixed, String token) {
        Process process = null;
        try {
            synchronized (attempt) {
                if (attempt.cancelled) return;
                process = builder.start();
                attempt.process = process;
            }
            String address = fixed;
            boolean registered = false;
            boolean announced = false;
            try (BufferedReader input = new BufferedReader(new InputStreamReader(process.getInputStream()))) {
                String line;
                while ((line = input.readLine()) != null) {
                    if (attempt.frp) {
                        if (line.contains("[" + FrpSettings.PROXY_NAME + "] start proxy success")) registered = true;
                        if (announced && line.contains("try to connect to server")) {
                            registered = false;
                            announced = false;
                            ui.post(() -> {
                                if (tunnel != attempt || drive == null) return;
                                state.tunnelStarting = true;
                                state.tunnelMessage = "FRP 正在重新连接…";
                                state.publicUrl = "";
                                drive.setPublicURL("");
                            });
                        }
                    } else {
                        java.util.regex.Matcher match = QUICK_URL.matcher(line);
                        if (token.isEmpty() && match.find()) address = match.group();
                        if (line.contains("Registered tunnel connection")) registered = true;
                    }
                    if (line.contains(" ERR ") || line.contains("failed to request quick Tunnel")
                            || attempt.frp && (line.contains("[W]") || line.contains("[E]"))) {
                        String detail = token.isEmpty() ? line : line.replace(token, "[redacted]");
                        if (detail.length() > 480) detail = detail.substring(0, 480);
                        Log.w("SpareDriveTunnel", QUICK_URL.matcher(detail).replaceAll("[quick-url]"));
                    }
                    if (!announced && registered && !address.isEmpty()) {
                        announced = true;
                        String ready = address;
                        ui.post(() -> {
                            if (tunnel == attempt && drive != null) {
                                ui.removeCallbacks(attempt.timeout);
                                state.tunnelStarting = false;
                                state.tunnelMessage = "";
                                state.publicUrl = ready;
                                drive.setPublicURL(ready);
                            }
                        });
                    }
                }
            }
            process.waitFor();
        } catch (Exception error) {
            Log.w("SpareDriveTunnel", "Tunnel process failed", error);
        } finally {
            if (process != null && process.isAlive()) process.destroyForcibly();
        }
        ui.post(() -> finishTunnelAttempt(attempt, state.tunnelStarting
            ? attempt.frp ? "FRP 未能注册，请检查节点设置" : "公网隧道未能注册，可切换 K30 的网络后重试"
            : "公网隧道已断开，可重新连接"));
    }

    private void finishTunnelAttempt(Tunnel attempt, String reason) {
        if (tunnel != attempt) return;
        boolean retry = state.tunnelStarting && !attempt.frp && !attempt.fallback
            && drive != null && !closing && !state.draining;
        stopTunnel(reason);
        if (retry) startTunnelAttempt(true);
    }

    private void stopTunnel(String reason) {
        Tunnel previous = tunnel;
        tunnel = null;
        if (previous != null) {
            ui.removeCallbacks(previous.timeout);
            synchronized (previous) {
                previous.cancelled = true;
                if (previous.process != null) {
                    Process process = previous.process;
                    if (state.tunnelStarting || previous.frp) {
                        process.destroyForcibly();
                    } else {
                        process.destroy();
                        ui.postDelayed(() -> { if (process.isAlive()) process.destroyForcibly(); }, 3000);
                    }
                }
            }
        }
        state.tunnelStarting = false;
        state.publicUrl = "";
        state.tunnelMessage = reason;
        if (drive != null) {
            drive.stopDirect();
            drive.setPublicURL("");
        }
    }

    private static final class Tunnel {
        final boolean fallback;
        final boolean frp;
        Runnable timeout;
        Process process;
        boolean cancelled;

        Tunnel(boolean fallback, boolean frp) {
            this.fallback = fallback;
            this.frp = frp;
        }
    }
}
