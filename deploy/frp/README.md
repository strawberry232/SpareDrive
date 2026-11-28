# FRP/TCP 远程访问

适合已经有公网服务器，想让访客用浏览器访问云盘的用户。运行 SpareDrive 的安卓设备会主动连到服务器，即使手机所在网络无法接收入站连接，也可以建立隧道。服务器位置可以按访客所在地区选择，App 中的入口名为「境内 FRP/TCP」。

```text
访客浏览器 → 服务器 Nginx (HTTPS 443) → 同机 frps (127.0.0.1:19087)
                                          ↓ FRP 隧道
                                   安卓设备 (127.0.0.1:9877)
```

访客入口提供公开区和临时分享。管理员的登录、上传和写入走局域网或私网的 `9876`。

## 1. 准备服务器

准备一台具有公网 IPv4 的服务器，安装 Nginx 和 [frps 0.72.0](https://github.com/fatedier/frp/releases/tag/v0.72.0)，与 APK 内置的 frpc 版本对应。示例使用 `drive.example.com`，请替换为已指向服务器的域名，并配置相应证书。

- Nginx 证书需要覆盖访客网址，并受访客浏览器信任。
- frps 证书需要覆盖 App 中填写的 FRP 节点域名或 IPv4 地址。FRP 节点填 IP 时，证书的 SAN 需包含该 IP。
- 访客网址也可使用 IPv4，但该入口同样需要浏览器信任的证书，且 SAN 需覆盖该 IP。

用 [frps.toml](frps.toml) 和 [nginx.conf](nginx.conf) 作为配置起点。将域名、证书链和私钥路径换成实际值，并给运行账户读取所需文件的权限。服务器安全组或防火墙放行 TCP `7000` 和 `443`。转发端口 `19087` 仅监听服务器回环地址。

## 2. 生成共享 Token

在服务器上用有权写入配置的账号运行。frps 和 Nginx 使用同一个 Token，重复运行会沿用已有的 Token。

```sh
umask 077
mkdir -p /etc/frp /etc/nginx/snippets
if [ ! -s /etc/frp/sparedrive-token ]; then
  openssl rand -hex 32 > /etc/frp/sparedrive-token
fi
printf 'proxy_set_header X-SpareDrive-Proxy-Key "%s";\n' "$(cat /etc/frp/sparedrive-token)" > /etc/nginx/snippets/sparedrive-frp-key.conf
```

将示例配置放入 frps 和 Nginx 的配置目录。执行 `frps verify -c /etc/frp/frps.toml` 和 `nginx -t` 检查配置，然后启动 frps、加载 Nginx 配置。

## 3. 配置 SpareDrive

打开「远程连接设置 → 境内 FRP/TCP」，按上面的示例填写。

| App 字段 | 填写内容 |
| --- | --- |
| FRP 节点 | frps 的域名或 IPv4 地址 |
| 控制端口 | `7000` |
| 转发端口 | `19087` |
| 公网 HTTPS 地址 | Nginx 的访客网址，例如 `https://drive.example.com` |
| FRP Token | `/etc/frp/sparedrive-token` 中的值 |
| 控制端 CA 证书 | 使用公开 CA 时留空。使用私有 CA 时，粘贴它的 PEM 证书 |

点「保存并使用」，再点「开启公网访问」。

## 4. 用另一网络验证

App 显示网址表示 frps 已注册转发。用另一网络打开该网址，验证证书和公开文件下载。在示例配置中，Nginx 写入网关密钥与访客 IP 请求头，SpareDrive 据此识别访客并限流。

[返回 SpareDrive 使用说明](../../README.md#远程连接)
