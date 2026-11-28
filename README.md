# SpareDrive

简体中文 · [English](README.en.md)

把闲置安卓手机变成自己的云盘。文件保存在手机上，电脑和平板可以通过浏览器上传、搜索、预览和下载。你也可以选择公开的分区，或者给单个私密文件生成临时分享链接。

**设备要求**：Android 10 或更高版本，ARM64 处理器。安装一个 APK 即可运行，支持免 Root、免刷机部署。

[下载安装](#下载安装) · [选择远程连接](#远程连接) · [备份和迁移](#备份和迁移) · [从源码构建](#从源码构建)

## 下载安装

1. 在 [GitHub Releases](https://github.com/strawberry232/SpareDrive/releases) 下载 `SpareDrive-release.apk`，也可以[从源码构建](#从源码构建)。
2. 在安卓手机上安装 APK，打开 SpareDrive，点「启动云盘」。
3. 用同一 Wi-Fi 下的电脑或手机扫描二维码，也可以在浏览器输入 App 显示的地址。支持 mDNS 的设备可以使用 `http://sparedrive.local:9876`。
4. 在 App 中点「查看管理员口令」，用它登录网页。新建一个分区后就可以上传文件。

在可信的局域网或加密私网上，还可以用「主人登录二维码」快速登录。先在安卓手机上验证锁屏凭据，再用访问设备扫码。二维码在 60 秒内可使用一次。

## 日常使用

- **整理文件**。在网页勾选文件或文件夹，每批最多 200 项。支持批量移入回收站和流式 ZIP 下载。单文件支持 HTTP Range 和断点下载。
- **续传和预览**。上传中断后，在「待续传」里选回原文件。网页支持图片、音视频、PDF、Markdown 和代码预览。
- **分享文件**。分区默认私密。设为公开后，访客可以浏览、预览和下载。私密文件可以单独生成带提取码的临时链接，并设置有效期和下载次数。
- **选择存储位置**。文件默认放在应用专属目录。停服后可在「设置 → 存储目录」改用 `/sdcard/SpareDrive`，并按系统提示授权。两个目录独立使用，切换后可以回到原目录。共享目录文件在卸载后保留，分区公开状态和回收站记录由当前安装管理。Android 10 的共享目录授权取决于系统是否允许旧版共享存储模式。[Android 存储权限](https://developer.android.com/training/data-storage/manage-all-files)
- **管理服务**。可以从 App、通知或快捷磁贴停服，并选择等待当前传输完成。空闲 20 分钟自动停服默认开启。回收站默认手动清理，也可设置 7 天或 30 天保留期，设置在下次启动时生效。

## 远程连接

看文件的访客使用公开区或临时分享。跨网上传和管理使用私有组网，通过 `9876` 登录管理界面。

- **Cloudflare**。需要快速生成浏览器可访问的访客链接，且手头没有公网服务器。
- **[FRP/TCP](deploy/frp/README.md)**。已有可公网访问的服务器，希望把访客 HTTPS 入口放在自己选定的服务器上。
- **IPv4 端口映射或公网 IPv6**。网络允许访客直接入站，并且已准备浏览器信任的 HTTPS 证书。
- **Tailscale 或 WireGuard**。自己从异地上传、下载和管理私密文件。

### Cloudflare

在「远程连接设置」选择 Cloudflare，再点「开启公网访问」。临时隧道每次重新开启都会生成新网址。已有临时分享可以在网页「临时分享」中用新网址重新复制。

如需固定网址，先在 Cloudflare 配置公开主机，将来源指向 `http://127.0.0.1:9877`，再在 App 中填写 HTTPS 域名和 Tunnel Token。公网访问默认关闭，选择开机自启时只启动局域网服务。[Cloudflare 临时隧道说明](https://developers.cloudflare.com/tunnel/get-started/quick-tunnels/)

### IPv4 或 IPv6 直连

- **IPv4 端口映射**。路由器需要有可达的公网 IPv4。将外部 TCP 端口映射到手机的访客 HTTPS 端口，默认 `8443`。公网网址填写映射后的外部端口。
- **公网 IPv6 直连**。手机与访客都需要公网 IPv6，手机所在网络还需要允许入站。在防火墙放行访客 HTTPS 端口，填写已配置 AAAA 记录的域名，或使用 `https://[IPv6]:端口`。

在 App 里选择对应模式，导入包含匹配网址的证书链和未加密私钥的 PEM 文件，然后点「开启公网访问」。证书过期前需要更新。请从另一网络打开网址，检查证书与访问结果。管理端口 `9876` 留在局域网和私网。

### 私网管理

让云盘手机和访问设备加入同一私有网络。在 App 里点「私网管理地址」，使用探测到的 VPN IPv4 或手动填入手机的私网地址。通过该地址的 `9876` 端口访问并登录。私网管理可与访客通道同时使用，连接是否走点对点取决于组网工具和两端网络。

## 备份和迁移

应用专属目录会随卸载或清除数据被删除。需要保留数据时，先停服，再在「备份与恢复」导出归档到应用目录之外。归档含当前存储目录里的文件、分区公开状态和回收站，按未加密的文件保管。

从调试签名的 Beta 迁移时，先用原调试密钥签名的版本覆盖安装并导出归档。在独立安装上验证能恢复后，再卸载旧版。安装正式版，首次启动云盘前选择「从备份恢复」。新安装会生成管理员口令，远程连接、临时分享和未完成上传需要重新配置或创建。

## 兼容性和实测范围

红米 K30 4G 已通过安装、备份恢复、共享目录、USB HTTPS、访客只读验证及分段下载测试。公网 IPv6 入站、路由器公网端口映射、5G 私网上传与断点续传及其他机型的共享目录授权待实测。共享目录当前支持手机内部共享存储 `/sdcard/SpareDrive`。

## 从源码构建

需要 Python 3.12+、JDK 17、Go 1.26+、Android SDK Platform 35、Build Tools 35 和 NDK r28c。可用 `JAVA_HOME`、`ANDROID_HOME` 和 `ANDROID_NDK_HOME` 指定路径。Windows 也可复用父目录中的 JDK 和 SDK。

```powershell
python build.py
adb install -r build/SpareDrive.apk
go test ./...
go vet ./...
```

默认产物 `build/SpareDrive.apk` 使用本地调试签名。应用通过 gomobile 将 Go HTTP 服务嵌入 Android，在本机提供网页、SQLite 元数据和文件流。上传使用 1 MiB 分片和 SHA-256 校验，存储预留 12 GiB。低电量和高温时会限制传输，达到 48 ℃ 时开始停服。

<details>
<summary>正式签名和 GitHub Actions</summary>

本地正式构建需要 `SPAREDRIVE_KEYSTORE`、`SPAREDRIVE_KEY_ALIAS`、`SPAREDRIVE_STORE_PASSWORD` 和 `SPAREDRIVE_KEY_PASSWORD`。签名工具从环境读取密码。

```powershell
python build.py --release --version-name 1.1.0 --version-code 1001000
```

正式产物为 `build/SpareDrive-release.apk`。请保管密钥及解锁密码的离线副本，并用同一密钥签名后续版本。

在 GitHub 仓库创建 `release` 环境，允许正式标签使用。在环境 Secrets 中设置上面的别名和两个密码，再设置 `SPAREDRIVE_KEYSTORE_BASE64` 为密钥文件的 Base64 内容。[Android APK 工作流](.github/workflows/android.yml) 会在推送 `v1.1.0` 等正式标签后签名和发布，版本号按 `major × 1000000 + minor × 1000 + patch` 计算。

演练时允许 `main` 使用该环境，手动运行工作流并启用 `sign_apk`，随后在运行页面下载 APK 与校验文件。

</details>
