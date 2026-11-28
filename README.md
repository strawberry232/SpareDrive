# SpareDrive

SpareDrive 把闲置的 ARM64 安卓手机变成私有云盘。安装 APK 后，手机直接运行网页服务、文件存储和可选的公网隧道。基准设备为红米 K30 4G，最低系统版本为 Android 10。

## 使用

1. 在 [GitHub Releases](https://github.com/strawberry232/SpareDrive/releases) 下载 `SpareDrive-release.apk`，安装后打开 SpareDrive，点「启动云盘」。
2. 在同一 Wi-Fi 的设备上扫描二维码，或打开 App 显示的 IP 地址。支持 mDNS 的设备也可打开 `http://sparedrive.local:9876`。
3. 在安卓 App 里点「查看管理员口令」，然后在网页右上角登录。新建一个分区后即可上传文件。分区默认私密，通过「设为公开」开放浏览、预览和下载。
4. 跨网访问时，在安卓 App 里点「开启公网访问」，把生成的 HTTPS 链接发给访客。对私密文件可在文件菜单生成临时链接和提取码。
5. 可在安卓 App、前台通知或已添加的快捷磁贴里停服。传输中可选择等当前任务完成后停服。空闲自动停服默认为 20 分钟，可在设置关闭。

文件默认写入应用专属目录，卸载或清除数据会删除该目录的文件。停服后可在「设置 → 存储目录」选择 `/sdcard/SpareDrive`，按系统提示授权。两个目录各自保存文件，切换时不会搬运原文件。共享目录的文件保留在系统共享存储中，回收站、公开状态等记录仍由当前安装管理。新安装启用共享目录后，发现的分区默认私密。Android 10 仅在系统允许旧版共享存储模式时支持直接写入。 [Android 存储权限](https://developer.android.com/training/data-storage/manage-all-files)

网页文件列表可以勾选当前分区、目录或搜索结果中的文件和文件夹，每批上限 200 项。单个文件保持原生下载和断点续传。多个项目或单个文件夹用 ZIP 流打包，手机下载过程中无需写临时压缩包。管理员可批量移入回收站，在回收站恢复。默认手动清理，也可设置 7 天或 30 天自动永久清理，设置从下次启动生效。

手机 App 的「主人登录二维码」需要先验证锁屏凭据。主力机在可信局域网或加密私网扫码，链接在 60 秒内仅能兑换一次管理员会话。

## 备份与从 Beta 迁移

1. 使用与已安装 Beta **相同的调试密钥**构建备份版，覆盖安装后停服。在「备份与恢复」点「导出备份」，将归档保存到应用目录之外，并在另一处保留副本。
2. 在另一部手机或隔离的测试安装上先恢复归档，核对文件、目录、分区公开状态和回收站。确认可读后，再卸载使用旧签名的 Beta。
3. 安装正式签名的 APK。首次启动云盘前点「从备份恢复」，选择已验证的归档。看到恢复成功后启动云盘。

备份包含当前存储目录里的公开与私密文件、目录、分区公开状态和回收站。共享目录也可以导出；恢复时使用空白的应用专属目录。保管好归档，内容未加密。新安装会生成新的管理员口令，远程连接配置需要重新填写，临时分享需重新生成，未完成的上传需重新开始。

## 数据和接入

| 组件 | 实现 |
| --- | --- |
| 安卓 | Java 原生界面、前台服务、Wake Lock、Wi-Fi Lock、二维码和通知栏快捷磁贴 |
| 引擎 | Go HTTP 服务，通过 gomobile AAR 加载到 App 进程 |
| 网页 | 内嵌响应式界面，支持拖放上传、相册选择、搜索、筛选、排序和图片、音视频、PDF、Markdown、代码预览 |
| 分区 | 应用目录里的一级文件夹，SQLite 保存公开状态、上传进度、回收站记录和临时分享，文件属性从磁盘读取 |
| 局域网 | IPv4 TCP 9876，mDNS 广播 `sparedrive.local` |
| 公网 | 安卓版 cloudflared 子进程连接 `127.0.0.1:9877`，该入口只提供对外读权限和提取码验证，无管理员登录 |
| 文件传输 | 1 MiB 上传分片、断点续传、SHA-256 校验、HTTP Range、12 GiB 存储预留 |
| 硬件保护 | 低于 15% 电量或电池温度达到 43 ℃ 时暂停上传并限制下载。48 ℃ 时开始停服，最多等待 2 分钟。 |

上传中断后，从「待续传」选择原文件即可恢复进度。分享次数按开始的整文件下载计数。公开区预览和普通下载支持 Range。图片和受系统解码支持的视频使用 WebP 缩略图缓存。

Cloudflare Quick Tunnel 每次重新开启时会生成新链接。已存在的分享可以在网页「临时分享」里重新复制链接。固定隧道可在 App 填写 HTTPS 域名和 Tunnel Token，Cloudflare 端的公开主机来源填写 `http://127.0.0.1:9877`。公网隧道默认关闭，开机自启只启动局域网。 [Cloudflare Quick Tunnel 文档](https://developers.cloudflare.com/tunnel/get-started/quick-tunnels/)

公网隧道优先使用 HTTP/2。在 K30 有 IPv4 默认路由时，先连接 Cloudflare 的 IPv4 边缘地址。注册失败时会自动再试一次，由 cloudflared 选择地址和协议。App 会在注册成功后显示公网网址。

### 不使用云服务器

在安卓 App 的「远程连接设置」中选直连方式。两种方式都使用单独的 HTTPS 访客端口（默认 `8443`），继续按公开分区和临时分享的权限访问。服务启动后还需要手动点「开启公网访问」。

| 方式 | 所需网络条件 | 配置 |
| --- | --- | --- |
| IPv4 端口映射 | 路由器有可达的公网 IPv4，且可以配置端口映射 | 将路由器的公网 TCP 端口映射到手机的监听端口。公网地址使用映射后的外部端口。 |
| 公网 IPv6 直连 | 手机与访客都具备可达的公网 IPv6，且网络允许入站 | 对手机 IPv6 放行所选 TCP 端口。填写 AAAA 域名或 `https://[IPv6]:端口`。 |

导入一个 PEM 文件，依次放入与网址匹配的服务器证书链和对应的未加密私钥。证书需要受到访客浏览器信任，过期前换入续签的证书。私钥导入后保存在应用私有配置中。SpareDrive 负责本机 TLS 监听，路由器规则、DNS 和证书签发由部署者设置。开启后从另一网络验证地址和证书。访客公网入口只需放行所选的 HTTPS 端口，管理员端口 `9876` 留在局域网和私网。

自己跨网管理时，可以在手机和访问设备上先配置 Tailscale、WireGuard 或其他可入站的私有组网。在「局域网访问」点「私网管理地址与二维码」，使用探测到的 VPN IPv4，或手动填入手机的私网地址。扫码访问 `9876` 后仍需管理员登录。这一入口可与已有的公网访客方式并用。实际能否点对点直连取决于组网工具、网络和访问规则。

### 境内 FRP/TCP

FRP 适用于 K30 主动连到有公网 IPv4 的境内服务器，访客从该服务器的 HTTPS 入口访问。APK 内置 frpc 0.72.0。公网隧道选择 FRP 或 Cloudflare，服务器端的 FRP 入口转发到手机的访客端口 `127.0.0.1:9877`，管理员入口使用 `9876`。

1. 在服务器安装同版本的 [frps](https://github.com/fatedier/frp/releases/tag/v0.72.0) 和 Nginx。配置域名与证书，将示例中的 `drive.example.com` 换成实际域名。frps 控制端的证书应覆盖 App 中填写的节点域名。两个进程需要读取各自的证书和私钥。
2. 使用 [frps.toml](deploy/frp/frps.toml) 和 [nginx.conf](deploy/frp/nginx.conf) 配置服务器。对外开放 TCP `7000` 和 `443`。frps 的 `19087` 仅监听服务器本机。
3. 在服务器用有权限的账号生成 Token 和 Nginx 请求头配置。首次生成后保留同一 Token，重新生成需要更新手机配置。

```sh
umask 077
mkdir -p /etc/frp /etc/nginx/snippets
openssl rand -hex 32 > /etc/frp/sparedrive-token
printf 'proxy_set_header X-SpareDrive-Proxy-Key "%s";\n' "$(cat /etc/frp/sparedrive-token)" > /etc/nginx/snippets/sparedrive-frp-key.conf
```

4. 用 `frps verify -c /etc/frp/frps.toml` 和 `nginx -t` 核对配置，再启动 frps 并加载 Nginx 配置。
5. 在 App 的「远程连接设置」选「境内 FRP/TCP」，填节点域名、控制端口 `7000`、转发端口 `19087`、公网 HTTPS 地址和同一 Token。frps 使用私有 CA 时，在控制端 CA 证书栏粘贴 PEM。保存后点「开启公网访问」。

App 显示网址时表示 frps 已注册转发。再从校外访问该 HTTPS 网址，验证域名、证书和 HTTPS 网关。Nginx 覆盖访客提交的网关密钥和 IP 请求头。SpareDrive 校验密钥后按实际访客 IP 限流。

## 构建与测试

构建需要 Python 3.12+、JDK 17、Go 1.26+、Android SDK Platform 35、Build Tools 35 和 NDK r28c。Windows 可用 `JAVA_HOME`、`ANDROID_HOME`、`ANDROID_NDK_HOME` 配置，也可复用上级目录的 JDK 和 SDK。构建脚本固定 gomobile、ZXing、cloudflared 和 frpc 版本。cloudflared 构建时由 Go 自动安装其要求的工具链。默认构建使用本地调试密钥。

~~~powershell
python build.py
adb install -r build/SpareDrive.apk
~~~

正式构建使用长期保管的 Release Keystore。设置环境变量 `SPAREDRIVE_KEYSTORE`、`SPAREDRIVE_KEY_ALIAS`、`SPAREDRIVE_STORE_PASSWORD` 和 `SPAREDRIVE_KEY_PASSWORD`，再运行下列命令。环境变量缺失时构建会失败，密码由签名工具从环境读取。保留密钥的离线副本，后续发布继续使用同一签名并递增版本号。首次公开分发前，用同一签名的两个 APK 验证覆盖升级和数据保留。

~~~powershell
python build.py --release --version-name 1.1.0 --version-code 1001000
~~~

正式产物位于 `build/SpareDrive-release.apk`。用于已有 Beta 的迁移包仍须使用旧调试密钥。

将本目录作为独立 GitHub 仓库根目录时，[Android APK 工作流](.github/workflows/android.yml) 会验证提交、构建调试 APK，并在推送形如 `v1.1.0` 的正式标签时签名与发布。先在 GitHub 创建 `release` 环境，允许发版标签。在环境的 Secrets 中配置 `SPAREDRIVE_KEY_ALIAS`、`SPAREDRIVE_STORE_PASSWORD`、`SPAREDRIVE_KEY_PASSWORD` 和 `SPAREDRIVE_KEYSTORE_BASE64`。最后一项为正式密钥文件的 Base64 内容。演练时允许 `main` 使用该环境，再手动运行工作流并启用 `sign_apk`，即可在运行页面下载已签名的 APK 与校验文件。签名密码与密钥须离线留有加密副本。发布的 Android 版本号从标签按 `major*1000000+minor*1000+patch` 计算，修改发布规则时要保留递增顺序。

有 Go 环境时可在 Windows 或 Linux 独立运行核心测试。测试覆盖分区隔离、写入拦截、跨重启续传、Range、分享次数、回收站和停机流程。

~~~powershell
go test ./...
go vet ./...
~~~

已在红米 K30 通过 USB 验证 HTTPS 直连、只读权限和分段下载。公网 IPv6 入站、路由器公网端口映射、经 5G 私网的上传，以及不同 ROM 的共享目录授权仍需在对应环境验证。TF 卡和 OTG 外部卷映射不包含在当前共享目录选项中。
