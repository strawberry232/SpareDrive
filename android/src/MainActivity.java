package io.sparedrive.app;

import android.Manifest;
import android.animation.LayoutTransition;
import android.app.Activity;
import android.app.AlertDialog;
import android.app.KeyguardManager;
import android.app.StatusBarManager;
import android.content.ClipData;
import android.content.ClipboardManager;
import android.content.ComponentName;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.PackageManager;
import android.content.res.ColorStateList;
import android.graphics.Bitmap;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.Drawable;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.Icon;
import android.graphics.drawable.RippleDrawable;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Environment;
import android.os.Handler;
import android.os.Looper;
import android.provider.Settings;
import android.text.InputType;
import android.text.TextUtils;
import android.view.Gravity;
import android.view.View;
import android.view.WindowInsets;
import android.widget.Button;
import android.widget.EditText;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.Switch;
import android.widget.TextView;
import android.widget.Toast;

import com.google.zxing.BarcodeFormat;
import com.google.zxing.qrcode.QRCodeWriter;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.Locale;

public final class MainActivity extends Activity {
    // 方案二：极简硬件 · 苹果/NAS 工业风色板
    private static final int CANVAS = 0xfff5f6f8;
    private static final int SURFACE = 0xffffffff;
    private static final int SURFACE_ALT = 0xfff8f9fb;
    private static final int INK = 0xff181c20;
    private static final int MUTED = 0xff5a6472;
    private static final int LINE = 0xffe2e6ec;
    private static final int DIVIDER = 0xffedf0f4;
    private static final int ACCENT = 0xff2563eb;
    private static final int ACCENT_DARK = 0xff1d4ed8;
    private static final int ACCENT_TINT = 0xffeff4ff;
    private static final int ACCENT_BORDER = 0xffc7dafe;
    private static final int LIVE_BG = 0xffecfdf3;
    private static final int LIVE_INK = 0xff15803d;
    private static final int LIVE_BORDER = 0xffbbf7d0;
    private static final int WARN_BG = 0xfffffbeb;
    private static final int WARN_INK = 0xffb45309;
    private static final int WARN_BORDER = 0xfffde68a;
    private static final int DANGER = 0xffdc2626;
    private static final int DANGER_BG = 0xfffef2f2;
    private static final int DANGER_BORDER = 0xfffecaca;
    private static final int RIPPLE_LIGHT = 0x26ffffff;
    private static final int RIPPLE_ACCENT = 0x1a2563eb;
    private static final int RIPPLE_DANGER = 0x1adc2626;

    private static final int EXPORT_BACKUP = 10;
    private static final int RESTORE_BACKUP = 11;
    private static final int IMPORT_DIRECT_PEM = 12;
    private static final int AUTHORIZE_STORAGE = 13;
    private static final int CONFIRM_OWNER = 14;

    private final Handler handler = new Handler(Looper.getMainLooper());
    private final Runnable refresh = this::render;

    private LinearLayout links, tunnelCard, metricsGrid, qrWrap, lanRow, localNameRow, publicAddressRow;
    private TextView statusPill, activity, transfers, health, storage, notice;
    private TextView lan, localName, publicAddress, tunnelNotice, tunnelMethod, backupNotice;
    private TextView storageMode, trashPolicy;
    private Button power, tunnel, tunnelSettings, exportBackup, restoreBackup;
    private ImageView qr;
    private String qrValue = "";
    private DirectSettings pendingDirect;
    private String pendingOwnerURL;
    private int lastPowerStyle = -1;
    private int lastTunnelStyle = -1;

    @Override public void onCreate(Bundle saved) {
        super.onCreate(saved);
        if (saved != null) pendingOwnerURL = saved.getString("pendingOwnerURL");
        if (saved != null && saved.containsKey("directImportURL")) {
            pendingDirect = new DirectSettings(saved.getBoolean("directImportIPv6"), saved.getString("directImportURL"),
                Integer.toString(saved.getInt("directImportPort")));
        }

        ScrollView screen = new ScrollView(this);
        screen.setFillViewport(true);
        screen.setBackgroundColor(CANVAS);
        screen.setOverScrollMode(View.OVER_SCROLL_IF_CONTENT_SCROLLS);
        if (Build.VERSION.SDK_INT >= 35) {
            screen.setOnApplyWindowInsetsListener((view, insets) -> {
                android.graphics.Insets safe = insets.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout());
                view.setPadding(safe.left, safe.top, safe.right, safe.bottom);
                return insets;
            });
        }

        LinearLayout content = column();
        content.setPadding(dp(18), dp(20), dp(18), dp(28));
        enableLayoutAnimation(content);
        screen.addView(content);
        setContentView(screen);

        // 顶部品牌与实时状态胶囊
        LinearLayout brand = row();
        brand.setGravity(Gravity.CENTER_VERTICAL);
        brand.setPadding(dp(2), 0, dp(2), dp(4));

        ImageView icon = new ImageView(this);
        icon.setImageResource(R.drawable.sparedrive);
        icon.setContentDescription("SpareDrive");
        brand.addView(icon, new LinearLayout.LayoutParams(dp(44), dp(44)));

        LinearLayout name = column();
        name.setPadding(dp(12), 0, dp(8), 0);
        TextView brandTitle = text("SpareDrive", 23, INK, true);
        brandTitle.setLetterSpacing(-0.025f);
        name.addView(brandTitle);
        name.addView(text("手机私有云盘", 12, MUTED, false));
        brand.addView(name, new LinearLayout.LayoutParams(0, -2, 1f));

        statusPill = pill("已停止", SURFACE, MUTED, LINE);
        brand.addView(statusPill);
        content.addView(brand);

        // 1. 服务主控卡片
        LinearLayout dashboard = card(content, "服务状态", null);
        activity = text("云盘已停止", 20, INK, true);
        activity.setLetterSpacing(-0.02f);
        activity.setPadding(0, dp(4), 0, dp(2));
        dashboard.addView(activity);

        // 运行态指标双列网格
        metricsGrid = row();
        LinearLayout.LayoutParams gridParams = new LinearLayout.LayoutParams(-1, -2);
        gridParams.topMargin = dp(10);
        dashboard.addView(metricsGrid, gridParams);

        LinearLayout transferTile = statTile(metricsGrid, 0, dp(5));
        transferTile.addView(text("传输与请求", 11, MUTED, true));
        transfers = text("", 13, INK, false);
        transfers.setFontFeatureSettings("tnum");
        transfers.setLineSpacing(dp(2), 1.0f);
        transfers.setPadding(0, dp(4), 0, 0);
        transferTile.addView(transfers);

        LinearLayout healthTile = statTile(metricsGrid, dp(5), 0);
        healthTile.addView(text("设备状态", 11, MUTED, true));
        health = text("", 13, INK, false);
        health.setFontFeatureSettings("tnum");
        health.setLineSpacing(dp(2), 1.0f);
        health.setPadding(0, dp(4), 0, 0);
        healthTile.addView(health);

        storage = text("", 13, MUTED, false);
        storage.setFontFeatureSettings("tnum");
        storage.setBackground(shape(SURFACE_ALT, LINE, 10));
        storage.setPadding(dp(12), dp(9), dp(12), dp(9));
        LinearLayout.LayoutParams storageParams = new LinearLayout.LayoutParams(-1, -2);
        storageParams.topMargin = dp(10);
        dashboard.addView(storage, storageParams);

        notice = banner(dashboard);

        power = styledButton("启动云盘", 1, this::toggleDrive);
        addFullButton(dashboard, power, dp(12));

        // 2. 局域网访问卡片
        links = card(content, "局域网访问", null);

        qrWrap = column();
        qrWrap.setGravity(Gravity.CENTER_HORIZONTAL);
        qrWrap.setBackground(shape(SURFACE_ALT, LINE, 14));
        qrWrap.setPadding(dp(16), dp(14), dp(16), dp(12));
        LinearLayout.LayoutParams qrWrapParams = new LinearLayout.LayoutParams(-1, -2);
        qrWrapParams.topMargin = dp(10);
        links.addView(qrWrap, qrWrapParams);

        qr = new ImageView(this);
        qr.setContentDescription("局域网访问二维码");
        qr.setBackground(shape(SURFACE, LINE, 10));
        qr.setPadding(dp(8), dp(8), dp(8), dp(8));
        qrWrap.addView(qr, new LinearLayout.LayoutParams(dp(168), dp(168)));

        TextView qrHint = text("同一 Wi-Fi 下扫码即可打开网页云盘", 12, MUTED, false);
        qrHint.setPadding(0, dp(8), 0, 0);
        qrWrap.addView(qrHint);

        lanRow = copyableRow(links, "局域网地址", view -> copy(DriveService.state.lanUrl()));
        lan = (TextView) lanRow.getTag();

        localNameRow = copyableRow(links, "mDNS 域名", view -> copy(DriveService.LAN_NAME_URL));
        localName = (TextView) localNameRow.getTag();

        addButtonPair(links,
            styledButton("打开本机网页", 2, () -> open("http://127.0.0.1:9876")),
            styledButton("查看管理员口令", 0, this::showPassword),
            dp(12));
        addButtonPair(links,
            styledButton("主人登录二维码", 0, this::chooseOwnerAddress),
            styledButton("私网管理地址", 0, this::showPrivateAccess),
            dp(8));

        // 3. 公网访问卡片
        tunnelMethod = pill("", ACCENT_TINT, ACCENT_DARK, ACCENT_BORDER);
        tunnelCard = card(content, "公网访问", tunnelMethod);
        addParagraph(tunnelCard, "公开分区可供访客预览和下载，私密文件可通过临时分享与提取码访问。");

        publicAddressRow = copyableRow(tunnelCard, "公网访问网址", view -> copy(DriveService.state.publicUrl));
        publicAddress = (TextView) publicAddressRow.getTag();
        publicAddressRow.setBackground(rippleShape(ACCENT_TINT, ACCENT_BORDER, 12, RIPPLE_ACCENT));
        publicAddress.setTextColor(ACCENT_DARK);

        tunnelNotice = banner(tunnelCard);

        tunnel = styledButton("开启公网访问", 1, this::toggleTunnel);
        tunnelSettings = styledButton("远程连接设置", 0, this::chooseTunnel);
        addButtonPair(tunnelCard, tunnel, tunnelSettings, dp(12));

        // 4. 备份与恢复卡片
        LinearLayout backups = card(content, "备份与恢复", null);
        addParagraph(backups, "停服后可导出或恢复云盘数据。归档包含私密文件，请妥善保存在可信位置。");
        backupNotice = banner(backups);
        exportBackup = styledButton("导出备份", 0, () -> chooseBackup(true));
        restoreBackup = styledButton("从备份恢复", 0, () -> chooseBackup(false));
        addButtonPair(backups, exportBackup, restoreBackup, dp(10));

        // 5. 设置卡片
        LinearLayout options = card(content, "设置", null);
        SharedPreferences preferences = DriveService.prefs(this);

        storageMode = settingRow(options, "存储目录", "切换", this::chooseStorage);
        addDivider(options);
        trashPolicy = settingRow(options, "回收站保留期", "调整", this::chooseTrashPolicy);
        addDivider(options);
        addSwitch(options, preferences, "idle", "空闲 20 分钟自动停服", true);
        addDivider(options);
        addSwitch(options, preferences, "boot", "开机自动启动局域网服务", false);
        addDivider(options);

        addFullButton(options, styledButton("打开系统电池优化设置", 0, this::batterySettings), dp(10));
        if (Build.VERSION.SDK_INT >= 33) {
            addFullButton(options, styledButton("添加通知栏快捷磁贴", 0, this::requestTile), dp(8));
        } else {
            addParagraph(options, "在系统通知栏的磁贴编辑页面可添加 SpareDrive 快捷开关。");
        }

        handleIntent(getIntent());
    }

    @Override protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        handleIntent(intent);
    }

    private void handleIntent(Intent intent) {
        if (intent.getBooleanExtra("start", false)) {
            intent.removeExtra("start");
            startDrive();
        }
    }

    @Override protected void onResume() {
        super.onResume();
        render();
    }

    @Override protected void onPause() {
        handler.removeCallbacks(refresh);
        super.onPause();
    }

    @Override protected void onSaveInstanceState(Bundle out) {
        super.onSaveInstanceState(out);
        out.putString("pendingOwnerURL", pendingOwnerURL);
        if (pendingDirect != null) {
            out.putBoolean("directImportIPv6", pendingDirect.ipv6);
            out.putString("directImportURL", pendingDirect.url);
            out.putInt("directImportPort", pendingDirect.port);
        }
    }

    private void render() {
        handler.removeCallbacks(refresh);
        DriveService.State state = DriveService.state;

        if (state.draining) {
            updatePill(statusPill, "正在停机", WARN_BG, WARN_INK, WARN_BORDER);
        } else if (state.running && state.protecting) {
            updatePill(statusPill, "保护中", WARN_BG, WARN_INK, WARN_BORDER);
        } else if (state.running) {
            updatePill(statusPill, "● 运行中", LIVE_BG, LIVE_INK, LIVE_BORDER);
        } else if (state.starting) {
            updatePill(statusPill, "启动中…", SURFACE_ALT, MUTED, LINE);
        } else {
            updatePill(statusPill, "已停止", SURFACE, MUTED, LINE);
        }

        label(activity, state.draining ? "正在等待传输结束" : state.running ? "局域网服务已开启" : state.starting ? "正在启动服务…" : "云盘已停止");
        label(power, state.running ? (state.draining ? "立即停服" : "停止云盘服务") : state.starting ? "启动中…" : "启动云盘");
        int nextPowerStyle = state.running ? (state.draining ? 3 : 2) : 1;
        if (nextPowerStyle != lastPowerStyle) {
            applyButtonStyle(power, nextPowerStyle);
            lastPowerStyle = nextPowerStyle;
        }
        power.setEnabled(!state.starting && !state.backupRunning);
        power.setAlpha(power.isEnabled() ? 1.0f : 0.5f);

        show(metricsGrid, state.running);
        if (state.running) {
            String temperature = state.temperature < 0 ? "—" : String.format(Locale.ROOT, "%.1f ℃", state.temperature / 10.0);
            String percent = state.percent < 0 ? "—" : state.percent + "%";
            label(health, "电量 " + percent + " · " + temperature + (state.protecting ? "\n温控/低电保护中" : "\n硬件运行正常"));
            health.setTextColor(state.protecting ? WARN_INK : INK);
            label(transfers, state.active + " 活跃 · " + state.transfers + " 传输"
                + (state.pending == 0 ? "" : " · " + state.pending + " 待传")
                + "\n↑ " + rate(state.uploadRate) + "  ↓ " + rate(state.downloadRate));
        }

        set(notice, state.message);
        boolean shared = DriveService.sharedEnabled(this);
        long free = (shared ? Environment.getExternalStorageDirectory() : getFilesDir()).getUsableSpace();
        label(storage, String.format(Locale.ROOT, "可用空间 %.1f GiB  ·  写入预留 12 GiB", free / 1073741824.0));
        label(storageMode, shared ? "/sdcard/SpareDrive（共享目录）" : "应用专属目录");
        int days = DriveService.prefs(this).getInt(DriveService.TRASH_DAYS, 0);
        label(trashPolicy, days == 0 ? "手动清理" : "自动保留 " + days + " 天");

        show(links, state.running);
        String address = state.lanUrl();
        label(lan, address.isEmpty() ? "连接 Wi-Fi 后显示访问地址" : address);
        lanRow.setEnabled(!address.isEmpty());
        show(localNameRow, state.mdns);
        if (state.mdns) label(localName, DriveService.LAN_NAME_URL);

        if (!qrValue.equals(address)) {
            qrValue = address;
            qr.setImageBitmap(address.isEmpty() ? null : encodeQR(address));
        }
        show(qrWrap, !address.isEmpty());

        show(tunnelCard, state.running);
        SharedPreferences remote = DriveService.prefs(this);
        String methodName = DirectSettings.selected(remote) ? (DirectSettings.isIPv6(remote) ? "IPv6 直连" : "IPv4 端口映射")
            : FrpSettings.selected(remote) ? "境内 FRP/TCP"
            : remote.getString("tunnel_token", "").isEmpty() ? "Cloudflare 临时" : "Cloudflare 固定";
        label(tunnelMethod, methodName);
        show(publicAddressRow, !state.publicUrl.isEmpty());
        if (!state.publicUrl.isEmpty()) label(publicAddress, state.publicUrl);
        set(tunnelNotice, state.tunnelMessage);

        tunnel.setEnabled(!state.draining && !state.importingDirect);
        tunnel.setAlpha(tunnel.isEnabled() ? 1.0f : 0.5f);
        boolean tunnelActive = !state.publicUrl.isEmpty() || state.tunnelStarting;
        label(tunnel, state.tunnelStarting ? "取消连接" : state.publicUrl.isEmpty() ? "开启公网访问" : "关闭公网访问");
        int nextTunnelStyle = tunnelActive ? 3 : 1;
        if (nextTunnelStyle != lastTunnelStyle) {
            applyButtonStyle(tunnel, nextTunnelStyle);
            lastTunnelStyle = nextTunnelStyle;
        }
        tunnelSettings.setEnabled(!state.tunnelStarting && !state.importingDirect && state.publicUrl.isEmpty() && !state.draining);
        tunnelSettings.setAlpha(tunnelSettings.isEnabled() ? 1.0f : 0.5f);

        boolean backupReady = DriveService.backupAvailable();
        exportBackup.setEnabled(backupReady);
        exportBackup.setAlpha(backupReady ? 1.0f : 0.5f);
        restoreBackup.setEnabled(backupReady);
        restoreBackup.setAlpha(backupReady ? 1.0f : 0.5f);
        set(backupNotice, state.backupMessage);

        handler.postDelayed(refresh, 1000);
    }

    private void chooseBackup(boolean export) {
        if (!DriveService.backupAvailable()) return;
        if (DriveService.sharedEnabled(this) && !export) {
            toast("切回应用专属目录后可在空白安装中恢复备份");
            return;
        }
        boolean hasData = DriveService.dataDirectory(this).isDirectory();
        if (export != hasData) {
            toast(export ? "当前没有可导出的云盘数据" : "请在新安装的 App 首次启动云盘前恢复备份");
            return;
        }
        Intent pick = new Intent(export ? Intent.ACTION_CREATE_DOCUMENT : Intent.ACTION_OPEN_DOCUMENT)
            .addCategory(Intent.CATEGORY_OPENABLE).setType(export ? "application/gzip" : "*/*");
        if (export) pick.putExtra(Intent.EXTRA_TITLE, "SpareDrive-" + java.time.LocalDate.now() + ".tar.gz");
        startActivityForResult(pick, export ? EXPORT_BACKUP : RESTORE_BACKUP);
    }

    @Override protected void onActivityResult(int requestCode, int resultCode, Intent data) {
        super.onActivityResult(requestCode, resultCode, data);
        if (requestCode == AUTHORIZE_STORAGE) {
            enableSharedIfAllowed();
            return;
        }
        if (requestCode == CONFIRM_OWNER) {
            String destination = pendingOwnerURL;
            pendingOwnerURL = null;
            if (resultCode == RESULT_OK && destination != null) showOwnerQR(destination);
            return;
        }
        if (requestCode == IMPORT_DIRECT_PEM) {
            DirectSettings settings = pendingDirect;
            pendingDirect = null;
            if (settings != null && resultCode == RESULT_OK && data != null && data.getData() != null) {
                importDirect(settings, data.getData());
            }
            return;
        }
        if ((requestCode == EXPORT_BACKUP || requestCode == RESTORE_BACKUP)
                && resultCode == RESULT_OK && data != null && data.getData() != null) {
            DriveService.requestBackup(this, data.getData(), requestCode == EXPORT_BACKUP);
        }
    }

    private void toggleDrive() {
        DriveService.State state = DriveService.state;
        if (!state.running && !state.starting) { startDrive(); return; }
        if (state.draining) {
            new AlertDialog.Builder(this).setTitle("立即停服？")
                .setMessage("当前下载会中断，上传残片会保留以便续传。")
                .setNegativeButton("返回", null)
                .setPositiveButton("立即停服", (dialog, which) -> DriveService.request(this, DriveService.STOP)).show();
        } else if (state.transfers > 0 || state.pending > 0) {
            new AlertDialog.Builder(this).setTitle("当前有传输任务")
                .setMessage("可等待上传或下载完成后自动关闭，也可立即停止。")
                .setNeutralButton("返回", null)
                .setNegativeButton("立即停服", (dialog, which) -> DriveService.request(this, DriveService.STOP))
                .setPositiveButton("传完后停服", (dialog, which) -> DriveService.request(this, DriveService.DRAIN)).show();
        } else {
            DriveService.request(this, DriveService.DRAIN);
        }
    }

    private void startDrive() {
        if (DriveService.state.backupRunning) return;
        if (Build.VERSION.SDK_INT >= 33 && checkSelfPermission(Manifest.permission.POST_NOTIFICATIONS) != PackageManager.PERMISSION_GRANTED
                && !DriveService.prefs(this).getBoolean("asked_notifications", false)) {
            DriveService.prefs(this).edit().putBoolean("asked_notifications", true).apply();
            requestPermissions(new String[]{Manifest.permission.POST_NOTIFICATIONS}, 9);
            return;
        }
        DriveService.request(this, DriveService.START);
        render();
    }

    @Override public void onRequestPermissionsResult(int requestCode, String[] permissions, int[] results) {
        super.onRequestPermissionsResult(requestCode, permissions, results);
        if (requestCode == 9) DriveService.request(this, DriveService.START);
        if (requestCode == AUTHORIZE_STORAGE) enableSharedIfAllowed();
    }

    private void chooseStorage() {
        if (!DriveService.backupAvailable()) { toast("请停服后切换存储目录"); return; }
        new AlertDialog.Builder(this).setTitle("存储目录")
            .setItems(new String[]{"应用专属目录", "共享目录 /sdcard/SpareDrive"}, (dialog, index) -> {
                if (!DriveService.backupAvailable()) return;
                if (index == 0) {
                    DriveService.prefs(this).edit().putBoolean(DriveService.SHARED_STORAGE, false).apply();
                    render();
                    return;
                }
                new AlertDialog.Builder(this).setTitle("启用共享目录？")
                    .setMessage("已有文件留在各自目录中。启用后可通过系统文件管理器访问共享目录。")
                    .setNegativeButton("取消", null)
                    .setPositiveButton("继续", (confirmation, button) -> authorizeShared()).show();
            }).setNegativeButton("取消", null).show();
    }

    private void authorizeShared() {
        if (DriveService.hasSharedAccess(this)) {
            enableSharedIfAllowed();
        } else if (Build.VERSION.SDK_INT >= 30) {
            Intent permission = new Intent(Settings.ACTION_MANAGE_APP_ALL_FILES_ACCESS_PERMISSION,
                Uri.parse("package:" + getPackageName()));
            try { startActivityForResult(permission, AUTHORIZE_STORAGE); }
            catch (android.content.ActivityNotFoundException error) { toast("请在系统设置中允许管理所有文件"); }
        } else {
            requestPermissions(new String[]{Manifest.permission.READ_EXTERNAL_STORAGE, Manifest.permission.WRITE_EXTERNAL_STORAGE},
                AUTHORIZE_STORAGE);
        }
    }

    private void enableSharedIfAllowed() {
        if (!DriveService.backupAvailable()) { toast("请停服后切换存储目录"); return; }
        if (!DriveService.hasSharedAccess(this)) { toast("系统未授予共享目录的读写权限"); return; }
        DriveService.prefs(this).edit().putBoolean(DriveService.SHARED_STORAGE, true).apply();
        render();
    }

    private void chooseTrashPolicy() {
        int[] choices = {0, 7, 30};
        int current = DriveService.prefs(this).getInt(DriveService.TRASH_DAYS, 0);
        new AlertDialog.Builder(this).setTitle("回收站保留期 · 下次启动生效")
            .setSingleChoiceItems(new String[]{"手动清理", "保留 7 天", "保留 30 天"},
                current == 7 ? 1 : current == 30 ? 2 : 0, (dialog, index) -> {
                    if (index == 0) saveTrashPolicy(0);
                    else new AlertDialog.Builder(this).setTitle("启用自动清理？")
                        .setMessage("达到保留期限的回收站项目会永久删除，包括已有的过期项目。")
                        .setNegativeButton("取消", null)
                        .setPositiveButton("启用", (confirmation, which) -> saveTrashPolicy(choices[index])).show();
                    dialog.dismiss();
                }).setNegativeButton("取消", null).show();
    }

    private void saveTrashPolicy(int days) {
        DriveService.prefs(this).edit().putInt(DriveService.TRASH_DAYS, days).apply();
        render();
    }

    private void chooseOwnerAddress() {
        String local = DriveService.state.lanUrl();
        SharedPreferences prefs = DriveService.prefs(this);
        String ip = prefs.getString(DriveService.PRIVATE_IP, "");
        if (ip.isEmpty()) ip = DriveService.detectedVPNAddress(this);
        String privateURL = ip.isEmpty() ? "" : "http://" + ip + ":9876";
        if (local.isEmpty() && privateURL.isEmpty()) { toast("请先连接局域网或私网"); return; }
        if (local.isEmpty() || privateURL.isEmpty() || local.equals(privateURL)) {
            confirmOwner(local.isEmpty() ? privateURL : local);
            return;
        }
        new AlertDialog.Builder(this).setTitle("主人登录入口")
            .setItems(new String[]{"局域网", "私网"}, (dialog, index) -> confirmOwner(index == 0 ? local : privateURL))
            .setNegativeButton("取消", null).show();
    }

    private void confirmOwner(String address) {
        KeyguardManager manager = getSystemService(KeyguardManager.class);
        Intent confirm = manager.createConfirmDeviceCredentialIntent("生成主人登录二维码", "验证手机锁屏凭据");
        if (confirm == null) {
            toast("请先设置手机锁屏凭据，再使用主人二维码");
            return;
        }
        pendingOwnerURL = address;
        startActivityForResult(confirm, CONFIRM_OWNER);
    }

    private void showOwnerQR(String address) {
        try {
            String url = address + "/#owner=" + DriveService.ownerCode();
            LinearLayout box = column();
            box.setPadding(dp(22), dp(8), dp(22), dp(8));
            box.setGravity(Gravity.CENTER_HORIZONTAL);
            TextView tip = text("请在可信局域网或加密私网扫码，60 秒内仅可使用一次。", 13, MUTED, false);
            tip.setGravity(Gravity.CENTER);
            tip.setPadding(0, 0, 0, dp(14));
            box.addView(tip);

            ImageView qrImage = new ImageView(this);
            qrImage.setContentDescription("主人登录二维码");
            qrImage.setBackground(shape(SURFACE, LINE, 12));
            qrImage.setPadding(dp(10), dp(10), dp(10), dp(10));
            qrImage.setImageBitmap(encodeQR(url));
            box.addView(qrImage, new LinearLayout.LayoutParams(dp(196), dp(196)));

            TextView badge = pill("60 秒后自动失效", WARN_BG, WARN_INK, WARN_BORDER);
            LinearLayout.LayoutParams badgeParams = new LinearLayout.LayoutParams(-2, -2);
            badgeParams.topMargin = dp(12);
            box.addView(badge, badgeParams);

            AlertDialog dialog = new AlertDialog.Builder(this).setTitle("主人登录二维码").setView(box)
                .setNegativeButton("关闭", null).create();
            dialog.getWindow().addFlags(android.view.WindowManager.LayoutParams.FLAG_SECURE);
            dialog.show();
            handler.postDelayed(dialog::dismiss, 60_000);
        } catch (Exception error) {
            toast(error.getMessage());
        }
    }

    private void toggleTunnel() {
        DriveService.State state = DriveService.state;
        if (!state.publicUrl.isEmpty() || state.tunnelStarting) {
            DriveService.request(this, DriveService.CLOSE_TUNNEL);
            render();
            return;
        }
        SharedPreferences preferences = DriveService.prefs(this);
        String title = DirectSettings.selected(preferences) ? "开启公网 HTTPS 直连？"
            : FrpSettings.selected(preferences) ? "启动 FRP 远程连接？"
            : preferences.getString("tunnel_token", "").isEmpty() ? "开启临时公网链接？" : "启动固定隧道？";
        new AlertDialog.Builder(this).setTitle(title)
            .setMessage("持有公网链接的访客可以浏览和下载所有已公开分区。")
            .setNegativeButton("返回", null)
            .setPositiveButton("开启", (dialog, which) -> DriveService.request(this, DriveService.OPEN_TUNNEL)).show();
    }

    private void chooseTunnel() {
        new AlertDialog.Builder(this).setTitle("远程连接设置")
            .setItems(new String[]{"境内 FRP/TCP", "Cloudflare", "IPv4 端口映射", "公网 IPv6 直连"}, (dialog, index) -> {
                if (index == 0) editFrp();
                else if (index == 1) editTunnel();
                else editDirect(index == 3);
            }).setNegativeButton("返回", null).show();
    }

    private void editDirect(boolean ipv6) {
        SharedPreferences prefs = DriveService.prefs(this);
        LinearLayout inputs = column();
        inputs.setPadding(dp(22), dp(6), dp(22), dp(8));
        addParagraph(inputs, ipv6 ? "在路由器防火墙放行手机的公网 IPv6 和监听端口。访客也需要 IPv6。"
            : "在路由器将公网 TCP 端口映射到手机下方的监听端口。路由器需要可达的公网 IPv4。");
        addParagraph(inputs, "只开放这里的访客端口。9876 是管理入口。");
        boolean sameMode = DirectSettings.isIPv6(prefs) == ipv6;
        EditText site = frpInput(inputs, "公网 HTTPS 地址", ipv6 ? "https://[2001:db8::1]:8443" : "https://drive.example.com:8443",
            sameMode ? DirectSettings.savedURL(prefs) : "", InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        EditText port = frpInput(inputs, "手机监听端口", "8443", DirectSettings.savedPort(prefs), InputType.TYPE_CLASS_NUMBER);
        addParagraph(inputs, "导入一个 PEM 文件，包含匹配该地址的证书链和未加密私钥。");
        TextView problem = body(inputs);
        problem.setTextColor(DANGER);
        ScrollView scroll = new ScrollView(this);
        scroll.addView(inputs);
        AlertDialog.Builder builder = new AlertDialog.Builder(this)
            .setTitle(ipv6 ? "公网 IPv6 直连" : "IPv4 端口映射").setView(scroll)
            .setNegativeButton("取消", null).setPositiveButton("导入 PEM 并使用", null);
        String savedPEM = DirectSettings.savedPEM(prefs);
        if (!savedPEM.isEmpty()) builder.setNeutralButton("用现有证书", null);
        AlertDialog dialog = builder.create();
        dialog.setOnShowListener(event -> {
            dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(button -> {
                try {
                    pendingDirect = new DirectSettings(ipv6, site.getText().toString(), port.getText().toString());
                    Intent choose = new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*");
                    startActivityForResult(choose, IMPORT_DIRECT_PEM);
                    dialog.dismiss();
                } catch (IllegalArgumentException error) {
                    problem.setText(error.getMessage());
                } catch (android.content.ActivityNotFoundException error) {
                    pendingDirect = null;
                    problem.setText("系统没有可用的文件选择器");
                }
            });
            if (!savedPEM.isEmpty()) dialog.getButton(AlertDialog.BUTTON_NEUTRAL).setOnClickListener(button -> {
                try {
                    new DirectSettings(ipv6, site.getText().toString(), port.getText().toString()).save(prefs, savedPEM);
                    dialog.dismiss();
                    render();
                } catch (Exception error) {
                    problem.setText(error.getMessage());
                }
            });
        });
        dialog.show();
    }

    private void importDirect(DirectSettings settings, Uri uri) {
        DriveService.state.importingDirect = true;
        new Thread(() -> {
            String result = "直连设置已保存";
            try (InputStream source = getContentResolver().openInputStream(uri)) {
                if (source == null) throw new IOException("无法读取 PEM 文件");
                ByteArrayOutputStream buffer = new ByteArrayOutputStream();
                byte[] data = new byte[4096];
                int count;
                while ((count = source.read(data)) != -1) {
                    if (buffer.size() + count > DirectSettings.PEM_LIMIT) throw new IOException("PEM 文件不可超过 128 KiB");
                    buffer.write(data, 0, count);
                }
                settings.save(DriveService.prefs(this), new String(buffer.toByteArray(), StandardCharsets.US_ASCII));
            } catch (Exception error) {
                result = "证书导入失败 · " + error.getMessage();
            }
            String message = result;
            runOnUiThread(() -> {
                DriveService.state.importingDirect = false;
                if (!isDestroyed()) {
                    toast(message);
                    render();
                }
            });
        }, "sparedrive-import-tls").start();
    }

    private void showPrivateAccess() {
        SharedPreferences prefs = DriveService.prefs(this);
        String configured = prefs.getString(DriveService.PRIVATE_IP, "");
        String address = configured.isEmpty() ? DriveService.detectedVPNAddress(this) : configured;
        LinearLayout box = column();
        box.setPadding(dp(22), dp(8), dp(22), dp(8));
        addParagraph(box, "主力机和这台手机需加入同一私网。访问仍需管理员口令。");
        if (address.isEmpty()) {
            addParagraph(box, "未发现可用的 VPN IPv4 地址，可手动填写 Tailscale 或 WireGuard 地址。");
        } else {
            String url = "http://" + address + ":9876";
            TextView urlChip = text(url, 14, ACCENT_DARK, true);
            urlChip.setTypeface(Typeface.MONOSPACE, Typeface.BOLD);
            urlChip.setBackground(shape(ACCENT_TINT, ACCENT_BORDER, 10));
            urlChip.setPadding(dp(12), dp(9), dp(12), dp(9));
            urlChip.setGravity(Gravity.CENTER);
            LinearLayout.LayoutParams urlParams = new LinearLayout.LayoutParams(-1, -2);
            urlParams.topMargin = dp(8);
            urlParams.bottomMargin = dp(12);
            box.addView(urlChip, urlParams);

            ImageView image = new ImageView(this);
            image.setContentDescription("私网管理二维码");
            image.setBackground(shape(SURFACE, LINE, 12));
            image.setPadding(dp(8), dp(8), dp(8), dp(8));
            image.setImageBitmap(encodeQR(url));
            LinearLayout.LayoutParams size = new LinearLayout.LayoutParams(dp(168), dp(168));
            size.gravity = Gravity.CENTER_HORIZONTAL;
            box.addView(image, size);
        }
        AlertDialog.Builder dialog = new AlertDialog.Builder(this).setTitle("私网管理").setView(box)
            .setNegativeButton("关闭", null)
            .setNeutralButton("设置地址", (window, which) -> editPrivateAddress(prefs, configured));
        if (!address.isEmpty()) dialog.setPositiveButton("复制地址", (window, which) -> copy("http://" + address + ":9876"));
        dialog.show();
    }

    private void editPrivateAddress(SharedPreferences prefs, String current) {
        LinearLayout box = column();
        box.setPadding(dp(22), dp(6), dp(22), dp(8));
        EditText field = frpInput(box, "这台手机的私网 IPv4", "留空时自动识别 VPN 接口", current,
            InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        AlertDialog dialog = new AlertDialog.Builder(this).setTitle("私网管理地址").setView(box)
            .setNegativeButton("取消", null).setPositiveButton("保存", null).create();
        dialog.setOnShowListener(event -> dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(button -> {
            String input = field.getText().toString().trim();
            String address = DriveService.privateAddress(input);
            if (!input.isEmpty() && address.isEmpty()) {
                field.setError("请输入私网 IPv4，例如 100.64.x.x 或 10.x.x.x");
                return;
            }
            prefs.edit().putString(DriveService.PRIVATE_IP, address).apply();
            dialog.dismiss();
            showPrivateAccess();
        }));
        dialog.show();
    }

    private void editFrp() {
        SharedPreferences preferences = DriveService.prefs(this);
        LinearLayout inputs = column();
        inputs.setPadding(dp(22), dp(6), dp(22), dp(8));
        addParagraph(inputs, "填写 frps 节点和 HTTPS 网关。手机端转发到访客入口 9877。");
        EditText server = frpInput(inputs, "FRP 节点", "frp.example.com",
            preferences.getString(FrpSettings.SERVER, ""), InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        EditText control = frpInput(inputs, "控制端口", "7000",
            preferences.getString(FrpSettings.SERVER_PORT, "7000"), InputType.TYPE_CLASS_NUMBER);
        EditText remote = frpInput(inputs, "转发端口", "19087",
            preferences.getString(FrpSettings.REMOTE_PORT, "19087"), InputType.TYPE_CLASS_NUMBER);
        EditText site = frpInput(inputs, "公网 HTTPS 地址", "https://drive.example.com",
            preferences.getString(FrpSettings.PUBLIC_URL, ""), InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        EditText token = frpInput(inputs, "FRP Token", "与 frps 一致",
            preferences.getString(FrpSettings.TOKEN, ""), InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        EditText ca = frpInput(inputs, "控制端 CA 证书", "可选，留空使用系统 CA",
            preferences.getString(FrpSettings.CA, ""), InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_MULTI_LINE);
        ca.setMaxLines(3);
        TextView errorText = body(inputs);
        errorText.setTextColor(DANGER);
        ScrollView scroll = new ScrollView(this);
        scroll.addView(inputs);
        AlertDialog dialog = new AlertDialog.Builder(this).setTitle("境内 FRP/TCP").setView(scroll)
            .setNegativeButton("取消", null).setPositiveButton("保存并使用", null).create();
        dialog.setOnShowListener(event -> dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(button -> {
            try {
                FrpSettings settings = new FrpSettings(server.getText().toString(), control.getText().toString(),
                    remote.getText().toString(), site.getText().toString(), token.getText().toString(),
                    ca.getText().toString());
                settings.save(preferences);
                dialog.dismiss();
                render();
            } catch (Exception error) {
                errorText.setText(error.getMessage());
            }
        }));
        dialog.show();
    }

    private EditText frpInput(LinearLayout parent, String label, String hint, String value, int inputType) {
        TextView caption = text(label, 12, MUTED, true);
        caption.setPadding(0, dp(10), 0, dp(4));
        parent.addView(caption);
        EditText field = new EditText(this);
        field.setSingleLine((inputType & InputType.TYPE_TEXT_FLAG_MULTI_LINE) == 0);
        field.setInputType(inputType);
        field.setHint(hint);
        field.setText(value);
        field.setTextColor(INK);
        field.setHintTextColor(0xff94a0b0);
        field.setTextSize(14);
        field.setBackground(shape(SURFACE_ALT, LINE, 10));
        field.setPadding(dp(12), dp(10), dp(12), dp(10));
        field.setContentDescription(label);
        parent.addView(field, new LinearLayout.LayoutParams(-1, -2));
        return field;
    }

    private void editTunnel() {
        SharedPreferences preferences = DriveService.prefs(this);
        LinearLayout inputs = column();
        inputs.setPadding(dp(22), dp(6), dp(22), dp(8));
        addParagraph(inputs, "在 Cloudflare 将公开主机的来源设为 http://127.0.0.1:9877。留空会使用临时隧道。");
        EditText host = frpInput(inputs, "公开主机 HTTPS 域名", "https://drive.example.com",
            preferences.getString("tunnel_url", ""), InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_URI);
        EditText token = frpInput(inputs, "Cloudflare Tunnel Token", "留空使用临时隧道",
            preferences.getString("tunnel_token", ""), InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        AlertDialog dialog = new AlertDialog.Builder(this).setTitle("固定隧道设置").setView(inputs)
            .setNegativeButton("取消", null).setPositiveButton("保存", null).create();
        dialog.setOnShowListener(event -> dialog.getButton(AlertDialog.BUTTON_POSITIVE).setOnClickListener(button -> {
            String address = host.getText().toString().trim().replaceFirst("/+$", "");
            String key = token.getText().toString().trim();
            if (address.isEmpty() != key.isEmpty() || !address.isEmpty() && !address.matches("https://[A-Za-z0-9.-]+")) {
                host.setError("请填写 HTTPS 域名和 Token，或将两项留空");
                return;
            }
            preferences.edit().remove(FrpSettings.METHOD_KEY)
                .putString("tunnel_url", address).putString("tunnel_token", key).apply();
            dialog.dismiss();
            render();
        }));
        dialog.show();
    }

    private void requestTile() {
        if (Build.VERSION.SDK_INT >= 33) {
            getSystemService(StatusBarManager.class).requestAddTileService(new ComponentName(this, DriveTile.class),
                "SpareDrive", Icon.createWithResource(this, R.drawable.sparedrive), getMainExecutor(), result -> {});
        }
    }

    private void showPassword() {
        String password = DriveService.password(this);
        LinearLayout box = column();
        box.setPadding(dp(22), dp(10), dp(22), dp(6));
        TextView hint = text("在网页云盘右上角点击「管理员登录」后输入以下口令：", 13, MUTED, false);
        hint.setPadding(0, 0, 0, dp(10));
        box.addView(hint);
        TextView code = text(password, 18, ACCENT_DARK, true);
        code.setTypeface(Typeface.MONOSPACE, Typeface.BOLD);
        code.setTextIsSelectable(true);
        code.setGravity(Gravity.CENTER);
        code.setBackground(shape(ACCENT_TINT, ACCENT_BORDER, 10));
        code.setPadding(dp(14), dp(12), dp(14), dp(12));
        box.addView(code, new LinearLayout.LayoutParams(-1, -2));

        new AlertDialog.Builder(this).setTitle("管理员口令").setView(box)
            .setNegativeButton("关闭", null)
            .setPositiveButton("复制口令", (dialog, which) -> copy(password)).show();
    }

    private void batterySettings() {
        try { startActivity(new Intent(Settings.ACTION_IGNORE_BATTERY_OPTIMIZATION_SETTINGS)); }
        catch (android.content.ActivityNotFoundException error) { toast("可在系统设置中查看省电限制"); }
    }

    private void open(String value) {
        try { startActivity(new Intent(Intent.ACTION_VIEW, Uri.parse(value))); }
        catch (android.content.ActivityNotFoundException error) { toast("请在浏览器中打开 " + value); }
    }

    private void copy(String value) {
        if (value == null || value.isEmpty()) return;
        getSystemService(ClipboardManager.class).setPrimaryClip(ClipData.newPlainText("SpareDrive", value));
        toast("已复制到剪贴板");
    }

    private void toast(String message) { Toast.makeText(this, message, Toast.LENGTH_SHORT).show(); }

    private Bitmap encodeQR(String value) {
        try {
            com.google.zxing.common.BitMatrix matrix = new QRCodeWriter().encode(value, BarcodeFormat.QR_CODE, 384, 384);
            int width = matrix.getWidth();
            int[] pixels = new int[width * width];
            for (int y = 0; y < width; y++) {
                for (int x = 0; x < width; x++) pixels[y * width + x] = matrix.get(x, y) ? INK : Color.WHITE;
            }
            return Bitmap.createBitmap(pixels, width, width, Bitmap.Config.ARGB_8888);
        } catch (com.google.zxing.WriterException error) {
            return null;
        }
    }

    private static String rate(long value) {
        if (value >= 1024 * 1024) return String.format(Locale.ROOT, "%.1f MiB/s", value / 1048576.0);
        return String.format(Locale.ROOT, "%.0f KiB/s", value / 1024.0);
    }

    private void enableLayoutAnimation(LinearLayout container) {
        LayoutTransition transition = new LayoutTransition();
        transition.setDuration(180);
        transition.enableTransitionType(LayoutTransition.CHANGING);
        container.setLayoutTransition(transition);
    }

    private LinearLayout column() {
        LinearLayout box = new LinearLayout(this);
        box.setOrientation(LinearLayout.VERTICAL);
        return box;
    }

    private LinearLayout row() {
        LinearLayout box = new LinearLayout(this);
        box.setOrientation(LinearLayout.HORIZONTAL);
        return box;
    }

    private LinearLayout card(LinearLayout parent, String title, View trailing) {
        LinearLayout box = column();
        enableLayoutAnimation(box);
        box.setBackground(shape(SURFACE, LINE, 16));
        box.setElevation(dp(1));
        box.setPadding(dp(16), dp(15), dp(16), dp(16));

        LinearLayout header = row();
        header.setGravity(Gravity.CENTER_VERTICAL);
        TextView heading = text(title, 12, MUTED, true);
        heading.setLetterSpacing(0.05f);
        header.addView(heading, new LinearLayout.LayoutParams(0, -2, 1f));
        if (trailing != null) header.addView(trailing);
        box.addView(header);

        LinearLayout.LayoutParams params = new LinearLayout.LayoutParams(-1, -2);
        params.topMargin = dp(12);
        parent.addView(box, params);
        return box;
    }

    private LinearLayout statTile(LinearLayout parent, int leftMargin, int rightMargin) {
        LinearLayout tile = column();
        tile.setBackground(shape(SURFACE_ALT, LINE, 12));
        tile.setPadding(dp(11), dp(9), dp(11), dp(10));
        LinearLayout.LayoutParams params = new LinearLayout.LayoutParams(0, -1, 1f);
        params.setMargins(leftMargin, 0, rightMargin, 0);
        parent.addView(tile, params);
        return tile;
    }

    private LinearLayout copyableRow(LinearLayout parent, String caption, View.OnClickListener onClick) {
        LinearLayout box = row();
        box.setGravity(Gravity.CENTER_VERTICAL);
        box.setBackground(rippleShape(SURFACE_ALT, LINE, 11, RIPPLE_ACCENT));
        box.setPadding(dp(12), dp(10), dp(12), dp(10));
        box.setClickable(true);
        box.setFocusable(true);
        box.setOnClickListener(onClick);

        LinearLayout info = column();
        info.addView(text(caption, 11, MUTED, true));
        TextView value = text("", 13, INK, true);
        value.setTypeface(Typeface.MONOSPACE, Typeface.BOLD);
        value.setSingleLine(true);
        value.setEllipsize(TextUtils.TruncateAt.MIDDLE);
        value.setPadding(0, dp(2), 0, 0);
        info.addView(value);
        box.addView(info, new LinearLayout.LayoutParams(0, -2, 1f));

        TextView action = text("复制", 12, ACCENT, true);
        action.setPadding(dp(10), dp(4), dp(2), dp(4));
        box.addView(action);

        box.setTag(value);
        LinearLayout.LayoutParams params = new LinearLayout.LayoutParams(-1, -2);
        params.topMargin = dp(8);
        parent.addView(box, params);
        return box;
    }

    private TextView settingRow(LinearLayout parent, String title, String actionLabel, Runnable action) {
        LinearLayout box = row();
        box.setGravity(Gravity.CENTER_VERTICAL);
        box.setBackground(rippleShape(SURFACE, Color.TRANSPARENT, 10, RIPPLE_ACCENT));
        box.setPadding(dp(2), dp(10), dp(2), dp(10));
        box.setClickable(true);
        box.setFocusable(true);
        box.setOnClickListener(view -> action.run());

        LinearLayout left = column();
        left.addView(text(title, 15, INK, true));
        TextView subtitle = text("", 13, MUTED, false);
        subtitle.setPadding(0, dp(2), 0, 0);
        left.addView(subtitle);
        box.addView(left, new LinearLayout.LayoutParams(0, -2, 1f));

        TextView chip = pill(actionLabel, SURFACE_ALT, ACCENT, LINE);
        box.addView(chip);

        LinearLayout.LayoutParams params = new LinearLayout.LayoutParams(-1, -2);
        params.topMargin = dp(4);
        parent.addView(box, params);
        return subtitle;
    }

    private void addDivider(LinearLayout parent) {
        View line = new View(this);
        line.setBackgroundColor(DIVIDER);
        LinearLayout.LayoutParams params = new LinearLayout.LayoutParams(-1, dp(1));
        params.topMargin = dp(4);
        params.bottomMargin = dp(4);
        parent.addView(line, params);
    }

    private TextView pill(String value, int bg, int fg, int border) {
        TextView view = text(value, 12, fg, true);
        view.setBackground(shape(bg, border, 999));
        view.setPadding(dp(10), dp(4), dp(10), dp(4));
        return view;
    }

    private void updatePill(TextView view, String value, int bg, int fg, int border) {
        label(view, value);
        view.setTextColor(fg);
        view.setBackground(shape(bg, border, 999));
    }

    private TextView banner(LinearLayout parent) {
        TextView view = text("", 13, WARN_INK, false);
        view.setBackground(shape(WARN_BG, WARN_BORDER, 10));
        view.setPadding(dp(12), dp(9), dp(12), dp(9));
        view.setVisibility(View.GONE);
        LinearLayout.LayoutParams params = new LinearLayout.LayoutParams(-1, -2);
        params.topMargin = dp(8);
        parent.addView(view, params);
        return view;
    }

    private TextView text(String value, int size, int color, boolean bold) {
        TextView text = new TextView(this);
        text.setText(value);
        text.setTextSize(size);
        text.setTextColor(color);
        if (bold) text.setTypeface(Typeface.DEFAULT, Typeface.BOLD);
        return text;
    }

    private TextView body(LinearLayout parent) {
        TextView text = text("", 13, MUTED, false);
        text.setLineSpacing(dp(2), 1.0f);
        text.setPadding(0, dp(6), 0, dp(2));
        parent.addView(text);
        return text;
    }

    private void addParagraph(LinearLayout parent, String label) { body(parent).setText(label); }

    private void addSwitch(LinearLayout parent, SharedPreferences prefs, String key, String label, boolean initial) {
        Switch control = new Switch(this);
        control.setText(label);
        control.setTextColor(INK);
        control.setTextSize(15);
        control.setMinHeight(dp(48));
        control.setPadding(dp(2), dp(4), dp(2), dp(4));
        control.setChecked(prefs.getBoolean(key, initial));
        control.setOnCheckedChangeListener((view, checked) -> prefs.edit().putBoolean(key, checked).apply());
        parent.addView(control, new LinearLayout.LayoutParams(-1, -2));
    }

    /** style: 0=neutral outline, 1=primary cobalt, 2=soft cobalt tint, 3=soft danger */
    private Button styledButton(String label, int style, Runnable action) {
        Button button = new Button(this);
        button.setText(label);
        button.setAllCaps(false);
        button.setTextSize(14);
        button.setTypeface(Typeface.DEFAULT, style == 1 ? Typeface.BOLD : Typeface.NORMAL);
        button.setStateListAnimator(null);
        button.setPadding(dp(12), 0, dp(12), 0);
        button.setSingleLine(true);
        button.setEllipsize(TextUtils.TruncateAt.END);
        applyButtonStyle(button, style);
        button.setOnClickListener(view -> action.run());
        return button;
    }

    private void applyButtonStyle(Button button, int style) {
        if (style == 1) {
            button.setTextColor(Color.WHITE);
            button.setTypeface(Typeface.DEFAULT, Typeface.BOLD);
            button.setBackground(rippleShape(ACCENT, ACCENT, 10, RIPPLE_LIGHT));
        } else if (style == 2) {
            button.setTextColor(ACCENT_DARK);
            button.setTypeface(Typeface.DEFAULT, Typeface.BOLD);
            button.setBackground(rippleShape(ACCENT_TINT, ACCENT_BORDER, 10, RIPPLE_ACCENT));
        } else if (style == 3) {
            button.setTextColor(DANGER);
            button.setTypeface(Typeface.DEFAULT, Typeface.BOLD);
            button.setBackground(rippleShape(DANGER_BG, DANGER_BORDER, 10, RIPPLE_DANGER));
        } else {
            button.setTextColor(INK);
            button.setTypeface(Typeface.DEFAULT, Typeface.NORMAL);
            button.setBackground(rippleShape(SURFACE_ALT, LINE, 10, RIPPLE_ACCENT));
        }
    }

    private void addFullButton(LinearLayout box, Button button, int topMargin) {
        LinearLayout.LayoutParams params = new LinearLayout.LayoutParams(-1, dp(46));
        params.topMargin = topMargin;
        box.addView(button, params);
    }

    private void addButtonPair(LinearLayout box, Button left, Button right, int topMargin) {
        LinearLayout pair = row();
        LinearLayout.LayoutParams leftParams = new LinearLayout.LayoutParams(0, dp(45), 1f);
        leftParams.rightMargin = dp(4);
        LinearLayout.LayoutParams rightParams = new LinearLayout.LayoutParams(0, dp(45), 1f);
        rightParams.leftMargin = dp(4);
        pair.addView(left, leftParams);
        pair.addView(right, rightParams);
        LinearLayout.LayoutParams rowParams = new LinearLayout.LayoutParams(-1, -2);
        rowParams.topMargin = topMargin;
        box.addView(pair, rowParams);
    }

    private GradientDrawable shape(int fill, int border, int radius) {
        GradientDrawable drawable = new GradientDrawable();
        drawable.setColor(fill);
        if (border != Color.TRANSPARENT) drawable.setStroke(dp(1), border);
        drawable.setCornerRadius(dp(radius));
        return drawable;
    }

    private Drawable rippleShape(int fill, int border, int radius, int rippleColor) {
        GradientDrawable content = shape(fill, border, radius);
        GradientDrawable mask = shape(Color.WHITE, Color.TRANSPARENT, radius);
        return new RippleDrawable(ColorStateList.valueOf(rippleColor), content, mask);
    }

    private void set(TextView view, String text) {
        label(view, text);
        show(view, !text.isEmpty());
    }

    private static void label(TextView view, String value) {
        if (!value.contentEquals(view.getText())) view.setText(value);
    }

    private void show(View view, boolean visible) { view.setVisibility(visible ? View.VISIBLE : View.GONE); }
    private int dp(float value) { return Math.round(value * getResources().getDisplayMetrics().density); }
}
