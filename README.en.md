# SpareDrive

[简体中文](README.md) · English

Turn a spare Android phone into your own file server. Files stay on the phone, and you can upload, search, preview, and download them from a browser. Make a storage section public or create a temporary link for an individual private file.

SpareDrive runs on ARM64 devices with Android 10 or later. Install the APK on your existing Android system without rooting or flashing the device.

[Install](#install) · [Remote access](#remote-access) · [Backup and migration](#backup-and-migration) · [Build from source](#build-from-source)

## Install

1. Download `SpareDrive-release.apk` from [GitHub Releases](https://github.com/strawberry232/SpareDrive/releases) or [build from source](#build-from-source).
2. Install the APK on the Android phone, open SpareDrive, and tap **Start drive** (启动云盘).
3. From a device on the same Wi-Fi network, scan the QR code or enter the address shown in the app. Devices with mDNS support can use `http://sparedrive.local:9876`.
4. Tap **Show administrator password** (查看管理员口令) in the app and sign in through the browser. Create your first storage section to start uploading files.

On a trusted local network or an encrypted private network, you can also use **Owner sign-in QR code** (主人登录二维码). Verify your screen-lock credentials on the Android phone and scan the code from the device you want to sign in on. The code works once within 60 seconds.

## Using the drive

- **Manage files.** Select up to 200 files or folders at a time in the browser. Move selections to the trash or download them as a streamed ZIP. Individual files support HTTP Range requests and resumable downloads.
- **Resume uploads and preview files.** To continue an interrupted upload, choose the original file under **Pending uploads** (待续传). Preview images, audio, video, PDF, Markdown, and source code in the browser.
- **Share files.** Sections are private by default. Visitors can browse, preview, and download files in sections you make public. For an individual private file, create a temporary link with an access code, an expiry date, and a download limit.
- **Choose a storage location.** The drive uses app-specific storage by default. To use `/sdcard/SpareDrive`, stop the drive, go to **Settings → Storage directory** (设置 → 存储目录), and grant access when prompted. The two locations are separate, and you can switch back later. Files in shared storage survive uninstalling the app. Section visibility and trash records belong to the current installation. On Android 10, shared storage access depends on whether the system allows legacy storage mode. [Android storage permissions](https://developer.android.com/training/data-storage/manage-all-files)
- **Run and stop the drive.** Stop it from the app, its notification, or the Quick Settings tile, with the option to wait for transfers to finish. By default, the drive stops after 20 minutes of inactivity. Trash is cleared manually by default. You can choose a 7-day or 30-day retention period, which takes effect the next time the drive starts.

## Remote access

Visitors can browse public sections and use temporary share links. For remote uploads and administration, connect over a private network and sign in on port `9876`.

- **Cloudflare** for a browser-accessible visitor link without setting up a public server.
- **FRP/TCP** for hosting your own public HTTPS gateway on a server of your choice.
- **IPv4 port forwarding or public IPv6** for direct access when your network accepts inbound traffic and you have a browser-trusted HTTPS certificate.
- **Tailscale or WireGuard** for uploading, downloading, and managing private files remotely.

### Cloudflare

Select Cloudflare under **Remote connection settings** (远程连接设置), then tap **Enable public access** (开启公网访问). Restarting a temporary tunnel creates a new URL. You can copy an existing share link with the new URL under **Temporary shares** (临时分享).

For a fixed URL, configure a public hostname in Cloudflare with `http://127.0.0.1:9877` as its origin. Enter the HTTPS hostname and tunnel token in the app. You enable public access separately. The start-on-boot option brings up the local network service. [Cloudflare Quick Tunnels](https://developers.cloudflare.com/tunnel/get-started/quick-tunnels/)

### FRP/TCP

Run frps 0.72.0 and Nginx on a public server. In the sample setup, the phone connects to frps on TCP port `7000`, visitors connect to Nginx on HTTPS port `443`, and Nginx forwards requests through frps at `127.0.0.1:19087`. The tunnel reaches the phone's visitor endpoint at `127.0.0.1:9877`.

Use the [frps configuration](deploy/frp/frps.toml) and [Nginx configuration](deploy/frp/nginx.conf) as starting points. Replace the example hostname and certificate paths, and configure the same token in frps, Nginx, and SpareDrive. In the app, select **FRP/TCP** (境内 FRP/TCP), enter the server, ports, HTTPS URL, and token, then enable public access. If frps uses a private CA, add its certificate in the app. [Full FRP setup guide in Chinese](deploy/frp/README.md)

### Direct IPv4 or IPv6 access

- **IPv4 port forwarding.** Your router needs a reachable public IPv4 address. Forward an external TCP port to the phone's visitor HTTPS port, which defaults to `8443`. Use the router's external port in the public URL.
- **Public IPv6.** Both the phone and the visitor need public IPv6 connectivity, and the phone's network must allow inbound traffic. Open the visitor HTTPS port in the firewall and use a hostname with an AAAA record or a URL such as `https://[IPv6]:8443`.

Select the corresponding mode, import a PEM file with the matching certificate chain and unencrypted private key, and enable public access. Renew the certificate before it expires. Test the URL and certificate from another network. Keep the administration port `9876` on local and private networks.

### Administration over a private network

Join the phone and your other device to the same private network. In the app, open **Private network address** (私网管理地址) and use the detected VPN IPv4 address or enter the phone's private address manually. Open that address on port `9876` and sign in. Private administration can run alongside visitor access. Peer-to-peer connectivity depends on the VPN and both networks.

## Backup and migration

Uninstalling the app or clearing its data removes app-specific storage. To keep a copy, stop the drive and export a backup from **Backup and restore** (备份与恢复) to a location outside the app directory. The archive contains files from the current storage location, section visibility, and trash records. Store it securely because it is unencrypted.

To migrate from a debug-signed beta, first update it in place with a build signed by the original debug key and export a backup. Verify that the archive restores in a separate installation before uninstalling the beta. Install the release and choose **Restore from backup** (从备份恢复) before starting the drive. A fresh installation generates a new administrator password. Set up remote access again, recreate temporary share links, and restart incomplete uploads.

## Compatibility and testing

Installation, backup restore, shared storage, HTTPS over USB, guest read-only access, and ranged downloads have been verified on the Redmi K30 4G. Inbound public IPv6, router port forwarding, upload and resume over a private network on 5G, and shared storage permissions on other devices still need field testing. The shared storage option currently uses `/sdcard/SpareDrive` on the phone's internal shared storage.

## Build from source

Use Python 3.12 or later, JDK 17, Go 1.26 or later, Android SDK Platform 35, Build Tools 35, and NDK r28c. Specify paths with `JAVA_HOME`, `ANDROID_HOME`, and `ANDROID_NDK_HOME`. On Windows, the build can also use the JDK and SDK in the parent directory.

```powershell
python build.py
adb install -r build/SpareDrive.apk
go test ./...
go vet ./...
```

The default artifact, `build/SpareDrive.apk`, uses a local debug signature. The Android app incorporates a Go HTTP server through gomobile and serves the web app, SQLite metadata, and file streams on the phone. Uploads use 1 MiB chunks with SHA-256 verification, and the drive keeps 12 GiB of free storage in reserve. Low battery and high temperatures limit transfers. At 48 °C, the drive begins shutting down.

<details>
<summary>Release signing and GitHub Actions</summary>

Local release builds require `SPAREDRIVE_KEYSTORE`, `SPAREDRIVE_KEY_ALIAS`, `SPAREDRIVE_STORE_PASSWORD`, and `SPAREDRIVE_KEY_PASSWORD`. The signing tool reads passwords from the environment.

```powershell
python build.py --release --version-name 1.1.0 --version-code 1001000
```

The release artifact is `build/SpareDrive-release.apk`. Keep offline copies of the keystore and its passwords, and sign future releases with the same key.

Create a GitHub environment named `release` and allow release tags to use it. Add the alias and both passwords as environment secrets, then set `SPAREDRIVE_KEYSTORE_BASE64` to the Base64 contents of the keystore. The [Android APK workflow](.github/workflows/android.yml) signs and publishes the APK when a tag such as `v1.1.0` is pushed. It calculates the Android version code as `major × 1000000 + minor × 1000 + patch`.

To rehearse signing, allow `main` to use the environment and run the workflow manually with `sign_apk` enabled. The APK and checksum are available on the workflow run page.

</details>
