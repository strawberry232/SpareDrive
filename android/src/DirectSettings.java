package io.sparedrive.app;

import android.content.SharedPreferences;

import java.net.URI;

import mobile.Mobile;

final class DirectSettings {
    private static final String METHOD_IPV4 = "direct_ipv4";
    private static final String METHOD_IPV6 = "direct_ipv6";
    private static final String PORT = "direct_port";
    private static final String URL = "direct_url";
    private static final String PEM = "direct_pem";
    static final int PEM_LIMIT = 128 * 1024;

    final boolean ipv6;
    final int port;
    final String url;

    static boolean selected(SharedPreferences preferences) {
        String method = preferences.getString(FrpSettings.METHOD_KEY, "");
        return METHOD_IPV4.equals(method) || METHOD_IPV6.equals(method);
    }

    static DirectSettings load(SharedPreferences preferences) {
        return new DirectSettings(isIPv6(preferences), savedURL(preferences), savedPort(preferences));
    }

    static boolean isIPv6(SharedPreferences preferences) {
        return METHOD_IPV6.equals(preferences.getString(FrpSettings.METHOD_KEY, ""));
    }

    static String savedURL(SharedPreferences preferences) { return preferences.getString(URL, ""); }
    static String savedPort(SharedPreferences preferences) { return preferences.getString(PORT, "8443"); }
    static String savedPEM(SharedPreferences preferences) { return preferences.getString(PEM, ""); }

    DirectSettings(boolean ipv6, String url, String localPort) {
        this.ipv6 = ipv6;
        try {
            port = Integer.parseInt(localPort.trim());
        } catch (NumberFormatException error) {
            throw new IllegalArgumentException("请输入有效的手机监听端口");
        }
        if (port < 1024 || port > 65535 || port == 9876 || port == 9877) {
            throw new IllegalArgumentException("监听端口应为 1024–65535，且不能使用 9876 或 9877");
        }
        URI site;
        try {
            site = URI.create(url.trim());
        } catch (IllegalArgumentException error) {
            throw new IllegalArgumentException("请输入公网 HTTPS 地址");
        }
        if (!"https".equalsIgnoreCase(site.getScheme()) || site.getHost() == null || site.getUserInfo() != null
                || site.getRawAuthority().contains("%") || site.getRawAuthority().endsWith(":")
                || site.getRawQuery() != null || site.getRawFragment() != null || site.getPort() == 0
                || site.getPort() > 65535 || !(site.getRawPath().isEmpty() || "/".equals(site.getRawPath()))) {
            throw new IllegalArgumentException("HTTPS 地址可带端口，IPv6 地址需要方括号");
        }
        String host = site.getHost();
        if (host.startsWith("[") && !ipv6 || host.matches("[0-9.]+") && ipv6) {
            throw new IllegalArgumentException("HTTPS 地址的 IP 类型与所选模式不符");
        }
        this.url = "https://" + host + (site.getPort() < 0 || site.getPort() == 443 ? "" : ":" + site.getPort());
    }

    void save(SharedPreferences preferences, String pem) throws Exception {
        Mobile.checkDirectTLS(url, pem);
        preferences.edit().putString(FrpSettings.METHOD_KEY, ipv6 ? METHOD_IPV6 : METHOD_IPV4)
            .putString(URL, url).putString(PORT, Integer.toString(port)).putString(PEM, pem).apply();
    }
}
