package io.sparedrive.app;

import android.content.SharedPreferences;
import android.util.Base64;

import org.json.JSONArray;
import org.json.JSONObject;

import java.io.ByteArrayInputStream;
import java.io.File;
import java.io.FileOutputStream;
import java.net.URI;
import java.nio.charset.StandardCharsets;
import java.security.KeyStore;
import java.security.cert.Certificate;
import java.security.cert.CertificateFactory;
import java.util.Collection;
import java.util.Enumeration;

final class FrpSettings {
    static final String METHOD = "frp";
    static final String METHOD_KEY = "remote_method";
    static final String SERVER = "frp_server";
    static final String SERVER_PORT = "frp_server_port";
    static final String REMOTE_PORT = "frp_remote_port";
    static final String PUBLIC_URL = "frp_public_url";
    static final String TOKEN = "frp_token";
    static final String CA = "frp_ca";
    static final String PROXY_NAME = "sparedrive-visitor";

    final String server;
    final int serverPort;
    final int remotePort;
    final String publicUrl;
    final String token;
    final String ca;

    static boolean selected(SharedPreferences preferences) {
        return METHOD.equals(preferences.getString(METHOD_KEY, ""));
    }

    static FrpSettings load(SharedPreferences preferences) throws Exception {
        return new FrpSettings(preferences.getString(SERVER, ""), preferences.getString(SERVER_PORT, "7000"),
            preferences.getString(REMOTE_PORT, "19087"), preferences.getString(PUBLIC_URL, ""),
            preferences.getString(TOKEN, ""), preferences.getString(CA, ""));
    }

    FrpSettings(String server, String serverPort, String remotePort, String publicUrl, String token, String ca)
            throws Exception {
        this.server = server.trim();
        if (!this.server.matches("[A-Za-z0-9.-]{1,253}")
                || URI.create("https://" + this.server).getHost() == null) {
            throw new IllegalArgumentException("请填写 FRP 节点的域名或 IPv4 地址");
        }
        this.serverPort = port(serverPort, "控制端口");
        this.remotePort = port(remotePort, "转发端口");
        if (this.serverPort == this.remotePort) throw new IllegalArgumentException("控制端口和转发端口应使用不同端口");
        URI site;
        try {
            site = URI.create(publicUrl.trim());
        } catch (IllegalArgumentException error) {
            throw new IllegalArgumentException("请填可公开访问的 HTTPS 网址");
        }
        if (!"https".equalsIgnoreCase(site.getScheme()) || site.getHost() == null || site.getUserInfo() != null
                || site.getRawQuery() != null || site.getRawFragment() != null || site.getPort() == 0 || site.getPort() > 65535
                || !(site.getPath().isEmpty() || "/".equals(site.getPath()))) {
            throw new IllegalArgumentException("请填 HTTPS 域名，可带端口");
        }
        this.publicUrl = "https://" + site.getRawAuthority();
        this.token = token.trim();
        if (!this.token.matches("[A-Za-z0-9_-]{16,256}")) {
            throw new IllegalArgumentException("Token 需为 16–256 位字母、数字、下划线或连字符");
        }
        this.ca = ca.trim();
        if (!this.ca.isEmpty()) {
            try {
                if (this.ca.length() > 128 * 1024) throw new IllegalArgumentException();
                certificates(this.ca);
            } catch (Exception error) {
                throw new IllegalArgumentException("FRP 控制端 CA 证书格式无效");
            }
        }
    }

    private static int port(String value, String label) {
        try {
            int parsed = Integer.parseInt(value.trim());
            if (parsed > 0 && parsed <= 65535) return parsed;
        } catch (NumberFormatException ignored) {
        }
        throw new IllegalArgumentException(label + "应为 1–65535");
    }

    void save(SharedPreferences preferences) {
        preferences.edit().putString(METHOD_KEY, METHOD).putString(SERVER, server)
            .putString(SERVER_PORT, Integer.toString(serverPort)).putString(REMOTE_PORT, Integer.toString(remotePort))
            .putString(PUBLIC_URL, publicUrl).putString(TOKEN, token).putString(CA, ca).apply();
    }

    void write(File clientConfig, File trustFile, String nodeAddress) throws Exception {
        writeTrust(trustFile);
        JSONObject tls = new JSONObject().put("enable", true).put("serverName", server)
            .put("trustedCaFile", trustFile.getAbsolutePath());
        JSONObject auth = new JSONObject().put("method", "token").put("token", token)
            .put("additionalScopes", new JSONArray().put("HeartBeats").put("NewWorkConns"));
        JSONObject proxy = new JSONObject().put("name", PROXY_NAME).put("type", "tcp")
            .put("localIP", "127.0.0.1").put("localPort", 9877).put("remotePort", remotePort);
        JSONObject config = new JSONObject().put("serverAddr", nodeAddress).put("serverPort", serverPort)
            .put("loginFailExit", false).put("auth", auth)
            .put("transport", new JSONObject().put("protocol", "tcp").put("tls", tls))
            .put("log", new JSONObject().put("to", "console").put("level", "info").put("disablePrintColor", true))
            .put("proxies", new JSONArray().put(proxy));
        try (FileOutputStream stream = new FileOutputStream(clientConfig)) {
            stream.write(config.toString().getBytes(StandardCharsets.UTF_8));
        }
    }

    private void writeTrust(File trustFile) throws Exception {
        try (FileOutputStream stream = new FileOutputStream(trustFile)) {
            if (!ca.isEmpty()) {
                for (Certificate certificate : certificates(ca)) writeCertificate(stream, certificate);
                return;
            }
            KeyStore roots = KeyStore.getInstance("AndroidCAStore");
            roots.load(null);
            Enumeration<String> aliases = roots.aliases();
            int count = 0;
            while (aliases.hasMoreElements()) {
                String alias = aliases.nextElement();
                if (!alias.startsWith("system:")) continue;
                Certificate certificate = roots.getCertificate(alias);
                if (certificate == null) continue;
                writeCertificate(stream, certificate);
                count++;
            }
            if (count == 0) throw new IllegalStateException("系统没有可用的 CA 证书");
        }
    }

    private static Collection<? extends Certificate> certificates(String value) throws Exception {
        byte[] encoded = value.contains("-----BEGIN CERTIFICATE-----") ? value.getBytes(StandardCharsets.US_ASCII)
            : Base64.decode(value, Base64.DEFAULT);
        Collection<? extends Certificate> result = CertificateFactory.getInstance("X.509")
            .generateCertificates(new ByteArrayInputStream(encoded));
        if (result.isEmpty()) throw new IllegalArgumentException("empty certificate list");
        return result;
    }

    private static void writeCertificate(FileOutputStream stream, Certificate certificate) throws Exception {
        String pem = "-----BEGIN CERTIFICATE-----\n"
            + Base64.encodeToString(certificate.getEncoded(), Base64.NO_WRAP) + "\n-----END CERTIFICATE-----\n";
        stream.write(pem.getBytes(StandardCharsets.US_ASCII));
    }
}
