"""Build and sign the ARM64 Android APK with Android SDK command-line tools."""

import argparse
import hashlib
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tarfile
import tempfile
import urllib.request
import zipfile
from xml.etree import ElementTree


PROJECT = Path(__file__).resolve().parent
TOOLS = PROJECT / ".tools"
OUTPUT = PROJECT / "build"
BUILTIN_SDK = PROJECT.parent / ".tools"
CLOUDFLARED = "2026.11.2"
CLOUDFLARED_SHA = "e135894809a639d248f46636088ea8b659ed4d063be4873a541b2d9c2de36790"
ZXING = "3.5.4"
ZXING_SHA = "71de5d89341b5fcf5dd89da7f44e84d825d0e084cdf3ec77c9abe26b0f0ceb13"
FRP = "0.72.0"
FRP_SHA = "096ef4ab7c89ce8893713eaad644fa1b6462ac97d2ae97b5a47890e0780ba3d4"
MOBILE = "v0.0.0-20261117202452-47699113848a"
SUFFIX = ".exe" if os.name == "nt" else ""


def locate(paths, hint):
    for candidate in paths:
        if candidate.is_file():
            return candidate.resolve()
    raise RuntimeError(hint)


def run(*args, **options):
    subprocess.run([str(arg) for arg in args], check=True, **options)


def sha256(path):
    with path.open("rb") as data:
        return hashlib.file_digest(data, "sha256").hexdigest()


def download(path, url, digest):
    if path.is_file() and sha256(path) == digest:
        return path
    staging = path.with_suffix(path.suffix + ".download")
    with urllib.request.urlopen(url, timeout=90) as response, staging.open("wb") as output:
        shutil.copyfileobj(response, output)
    if sha256(staging) != digest:
        raise RuntimeError(f"Checksum mismatch for {path.name}")
    staging.replace(path)
    return path


def compile_native(environment, go, sdk, ndk, java):
    environment = dict(environment)
    binaries = TOOLS / "bin"
    binaries.mkdir(exist_ok=True)
    environment.update(
        ANDROID_HOME=str(sdk), ANDROID_SDK_ROOT=str(sdk), ANDROID_NDK_HOME=str(ndk),
        JAVA_HOME=str(java.parent.parent), GOBIN=str(binaries),
        PATH=os.pathsep.join(map(str, (go.parent, binaries, java.parent, environment["PATH"]))),
    )
    for name in ("gomobile", "gobind"):
        run(go, "install", f"golang.org/x/mobile/cmd/{name}@{MOBILE}", env=environment, cwd=PROJECT)
    aar = TOOLS / "sparedrive.aar"
    run(binaries / f"gomobile{SUFFIX}", "bind", "-target", "android/arm64", "-androidapi", "29",
        "-ldflags", "-s -w", "-o", aar, "./mobile", env=environment, cwd=PROJECT)

    archive = download(TOOLS / "cloudflared.tar.gz",
                       f"https://codeload.github.com/cloudflare/cloudflared/tar.gz/refs/tags/{CLOUDFLARED}",
                       CLOUDFLARED_SHA)
    tunnel = TOOLS / f"cloudflared-{CLOUDFLARED}"
    if not (tunnel / "go.mod").is_file():
        with tarfile.open(archive) as source:
            source.extractall(TOOLS, filter="data")
    shutil.copyfile(PROJECT / "android/tunnel/sparedrive_dns_android.go",
                    tunnel / "cmd/cloudflared/sparedrive_dns_android.go")
    clang = locate(list(ndk.glob(f"toolchains/llvm/prebuilt/*/bin/clang{SUFFIX}")), "NDK clang not found")
    environment.update(
        GOOS="android", GOARCH="arm64", CGO_ENABLED="1",
        CC=f'"{clang}" --target=aarch64-linux-android29',
        CXX=f'"{clang.with_name(f"clang++{SUFFIX}")}" --target=aarch64-linux-android29',
    )
    binary = TOOLS / "libcloudflared-android.so"
    run(go, "build", "-trimpath", "-ldflags", f"-s -w -X main.Version={CLOUDFLARED}",
        "-o", binary, "./cmd/cloudflared", env=environment, cwd=tunnel)
    return aar, binary, tunnel / "LICENSE"


def read_frp_client():
    release = f"frp_{FRP}_android_arm64"
    archive = download(TOOLS / "frp-android.tar.gz",
                       f"https://github.com/fatedier/frp/releases/download/v{FRP}/{release}.tar.gz",
                       FRP_SHA)
    with tarfile.open(archive) as source:
        with source.extractfile(f"{release}/frpc") as binary, source.extractfile(f"{release}/LICENSE") as license_file:
            return binary.read(), license_file.read()


def package(work, java, platform, tools, aar, binary, license_file, zxing, frp, release_key, output, version):
    app = shutil.copytree(PROJECT / "android", work / "app")
    platform = Path(shutil.copyfile(platform, work / "android.jar"))
    generated = work / "generated"
    classes = work / "classes"
    dex = work / "dex"
    for directory in (generated, classes, dex):
        directory.mkdir()
    resources = work / "resources.zip"
    unsigned = work / "unsigned.apk"
    aapt = tools / f"aapt2{SUFFIX}"
    version_args = ["--replace-version", *version] if "--version-code" in version or "--version-name" in version else version
    run(aapt, "compile", "--dir", app / "res", "-o", resources)
    run(aapt, "link", "-I", platform, "--manifest", app / "AndroidManifest.xml",
        *version_args, "--java", generated, "-o", unsigned, resources)
    if version_args is not version:
        badging = subprocess.check_output([str(aapt), "dump", "badging", str(unsigned)], encoding="utf-8")
        package_line = next((line for line in badging.splitlines() if line.startswith("package:")), "")
        for flag, attribute in (("--version-code", "versionCode"), ("--version-name", "versionName")):
            if flag in version:
                expected = f"{attribute}='{version[version.index(flag) + 1]}'"
                if expected not in package_line.split(" platformBuildVersionName=", 1)[0]:
                    raise RuntimeError(f"APK manifest does not contain the requested {attribute}")
    with zipfile.ZipFile(aar) as android_library:
        bind_classes = Path(android_library.extract("classes.jar", work))
        bind_native = android_library.read("jni/arm64-v8a/libgojni.so")
    zxing = Path(shutil.copyfile(zxing, work / "zxing.jar"))
    classpath = os.pathsep.join(map(str, (platform, bind_classes, zxing)))
    run(java.with_name(f"javac{SUFFIX}"), "-encoding", "UTF-8", "--release", "8",
        "-classpath", classpath, "-d", classes, *sorted((app / "src").glob("*.java")),
        *sorted(generated.rglob("*.java")))
    own_classes = work / "classes.zip"
    with zipfile.ZipFile(own_classes, "w") as archive:
        for file in classes.rglob("*.class"):
            archive.write(file, file.relative_to(classes))
    run(java, "-cp", tools / "lib/d8.jar", "com.android.tools.r8.D8", "--min-api", "29",
        "--lib", platform, "--output", dex, own_classes, bind_classes, zxing)
    with zipfile.ZipFile(unsigned, "a", compression=zipfile.ZIP_DEFLATED, compresslevel=9) as archive:
        for file in dex.glob("*.dex"):
            archive.write(file, file.name)
        archive.writestr("lib/arm64-v8a/libgojni.so", bind_native)
        archive.write(binary, "lib/arm64-v8a/libcloudflared.so")
        archive.write(license_file, "assets/licenses/cloudflared.txt")
        archive.writestr("lib/arm64-v8a/libfrpc.so", frp[0])
        archive.writestr("assets/licenses/frp.txt", frp[1])
        with zipfile.ZipFile(zxing) as vendor:
            for name in ("META-INF/LICENSE", "META-INF/NOTICE"):
                if name in vendor.namelist():
                    archive.writestr("assets/licenses/zxing-" + name.split("/")[-1].lower() + ".txt", vendor.read(name))

    if release_key:
        signing = ["--ks", release_key, "--ks-key-alias", os.environ["SPAREDRIVE_KEY_ALIAS"],
                   "--ks-pass", "env:SPAREDRIVE_STORE_PASSWORD", "--key-pass", "env:SPAREDRIVE_KEY_PASSWORD"]
    else:
        key = OUTPUT / "sparedrive-debug.jks"
        if not key.exists():
            run(java.with_name(f"keytool{SUFFIX}"), "-genkeypair", "-keystore", key, "-storepass", "android",
                "-keypass", "android", "-alias", "sparedrive", "-dname", "CN=SpareDrive Local Debug",
                "-keyalg", "RSA", "-keysize", "2048", "-validity", "10000")
        signing = ["--ks", key, "--ks-key-alias", "sparedrive", "--ks-pass", "pass:android", "--key-pass", "pass:android"]
    aligned = work / "aligned.apk"
    signed = work / "SpareDrive.apk"
    run(tools / f"zipalign{SUFFIX}", "-f", "4", unsigned, aligned)
    signer = tools / "lib/apksigner.jar"
    run(java, "-jar", signer, "sign", *signing, "--out", signed, aligned)
    run(java, "-jar", signer, "verify", "--verbose", "--print-certs", signed)
    output.parent.mkdir(parents=True, exist_ok=True)
    return Path(shutil.copyfile(signed, output))


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--release", action="store_true", help="Require an explicit release keystore")
    parser.add_argument("--output", type=Path, help="Override the output APK path")
    parser.add_argument("--version-name", help="Release version displayed by Android")
    parser.add_argument("--version-code", type=int, help="Increasing Android release version code")
    args = parser.parse_args()
    release_key = None
    version = []
    if args.release:
        required = ("SPAREDRIVE_KEYSTORE", "SPAREDRIVE_KEY_ALIAS",
                    "SPAREDRIVE_STORE_PASSWORD", "SPAREDRIVE_KEY_PASSWORD")
        missing = [name for name in required if not os.environ.get(name)]
        if missing:
            parser.error("missing release signing settings: " + ", ".join(missing))
        release_key = Path(os.environ["SPAREDRIVE_KEYSTORE"]).resolve()
        if not release_key.is_file() or release_key == (OUTPUT / "sparedrive-debug.jks").resolve():
            parser.error("SPAREDRIVE_KEYSTORE must point to an existing release keystore")
        manifest = ElementTree.parse(PROJECT / "android/AndroidManifest.xml").getroot()
        beta_code = int(manifest.attrib["{http://schemas.android.com/apk/res/android}versionCode"])
        if not args.version_name or not args.version_code or args.version_code <= beta_code:
            parser.error(f"release builds require --version-name and --version-code greater than {beta_code}")
        version = ["--version-name", args.version_name, "--version-code", args.version_code]
    elif args.version_name or args.version_code:
        parser.error("version overrides require --release")
    output = args.output or OUTPUT / ("SpareDrive-release.apk" if args.release else "SpareDrive.apk")
    TOOLS.mkdir(exist_ok=True)
    OUTPUT.mkdir(exist_ok=True)
    java = locate(
        [Path(os.environ.get("JAVA_HOME", ".")) / f"bin/java{SUFFIX}",
         *BUILTIN_SDK.glob(f"jdk/*/bin/java{SUFFIX}"), Path(shutil.which("java") or ".")],
        "Install JDK 17 or set JAVA_HOME",
    )
    sdk_home = Path(os.environ.get("ANDROID_HOME") or os.environ.get("ANDROID_SDK_ROOT") or BUILTIN_SDK)
    platform = locate([sdk_home / "platforms/android-35/android.jar"], "Install Android SDK Platform 35")
    tools = locate(
        [sdk_home / f"build-tools/35.0.0/aapt2{SUFFIX}", *sdk_home.glob(f"build-tools/*/aapt2{SUFFIX}")],
        "Install Android SDK Build Tools 35",
    ).parent
    ndk = locate(
        [Path(os.environ.get("ANDROID_NDK_HOME", ".")) / "source.properties",
         TOOLS / "android-ndk-r28c/source.properties", sdk_home / "ndk/28.2.13676358/source.properties"],
        "Install NDK r28c (28.2.13676358) or set ANDROID_NDK_HOME",
    ).parent
    go = locate([TOOLS / f"go/bin/go{SUFFIX}", Path(shutil.which("go") or ".")], "Install Go 1.26 or newer")
    zxing = download(TOOLS / "zxing.jar",
                     f"https://repo.maven.apache.org/maven2/com/google/zxing/core/{ZXING}/core-{ZXING}.jar",
                     ZXING_SHA)
    frp = read_frp_client()
    aar, binary, license_file = compile_native(os.environ, go, sdk_home, ndk, java)
    with tempfile.TemporaryDirectory(prefix="sparedrive-") as temporary:
        result = package(Path(temporary), java, platform, tools, aar, binary, license_file, zxing, frp, release_key, output, version)
    print(f"{result} ({result.stat().st_size / 1048576:.2f} MiB)")


if __name__ == "__main__":
    try:
        main()
    except (OSError, RuntimeError, subprocess.CalledProcessError) as error:
        sys.exit(str(error))
