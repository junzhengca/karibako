# Android emulator sandboxes

Karibako can provision one headless Android emulator for each Linux sandbox on a Windows x64 host with WHPX or a Linux x86-64 host with KVM. The host runs the emulator as a separate process. Gradle, the test client, and the sandbox’s ADB server run in the Linux VM. Two sandboxes can use the same sandbox-local ADB port. Each has a separate device, writable AVD directory, and copy of the workspace.

## Install the host SDK

Download the standalone Android SDK Command-Line Tools from [Android Developers](https://developer.android.com/tools/sdkmanager). Unpack them under `$ANDROID_HOME/cmdline-tools/latest` and use a standalone JDK to run `sdkmanager`. Set `ANDROID_HOME` to the absolute SDK path before starting Karibako.

On Windows PowerShell:

```powershell
$env:ANDROID_HOME = "$env:LOCALAPPDATA\Android\karibako-sdk"
$sdkmanager = "$env:ANDROID_HOME\cmdline-tools\latest\bin\sdkmanager.bat"
& $sdkmanager "--sdk_root=$env:ANDROID_HOME" --licenses
& $sdkmanager "--sdk_root=$env:ANDROID_HOME" "emulator" "platform-tools" "system-images;android-35;default;x86_64"
& "$env:ANDROID_HOME\emulator\emulator.exe" -accel-check
```

On Linux:

```sh
export ANDROID_HOME="$HOME/android-karibako-sdk"
sdkmanager="$ANDROID_HOME/cmdline-tools/latest/bin/sdkmanager"
"$sdkmanager" --sdk_root="$ANDROID_HOME" --licenses
"$sdkmanager" --sdk_root="$ANDROID_HOME" emulator platform-tools 'system-images;android-35;default;x86_64'
"$ANDROID_HOME/emulator/emulator" -accel-check
```

The accelerator check must report that WHPX or KVM is usable. Karibako creates the AVD at startup using the installed SDK image, so there is no Android Studio or `avdmanager` step. Use a recent emulator with the `-network-user-mode-options` and `-wifi-user-mode-options` options.

## Grant and use a device

In the project manifest:

```toml
[[services]]
name = "android"
kind = "android-emulator"
image = "system-images;android-35;default;x86_64"
port = 9555
```

In `$KARIBAKO_HOME/config.toml`, put the same name, kind, image, and port in a checkout grant:

```toml
[[grants]]
repo = 'C:\src\android-app'
name = "android"
kind = "android-emulator"
image = "system-images;android-35;default;x86_64"
port = 9555
```

Use `karibako plan --repo .` to check the grant and `karibako create android-test --repo .` to start. Provision an Alpine-compatible JDK, Linux SDK tools (including ADB and AAPT2), and a populated Gradle cache for offline builds. Use checksum-pinned [guest packs](extensions.md) for smaller bundles, or stream larger preverified archives over `karibako exec` stdin into the sandbox. Set `JAVA_HOME` and `ANDROID_HOME` in the sandbox to those guest installations.

Inside the sandbox:

```sh
export ANDROID_SERIAL=127.0.0.1:9555
until [ "$(adb shell getprop sys.boot_completed 2>/dev/null | tr -d '\r')" = 1 ]; do
    adb connect "$ANDROID_SERIAL"
    sleep 2
done
./gradlew --offline assembleDebug testDebugUnitTest connectedDebugAndroidTest
cp -r app/build/reports /artifacts/
adb logcat -d > /artifacts/logcat.txt
adb exec-out screencap -p > /artifacts/screen.png
adb shell screenrecord --time-limit 10 /data/local/tmp/test.mp4
adb pull /data/local/tmp/test.mp4 /artifacts/
```

Use `karibako export android-test --commits --artifacts` to recover commits and results. `karibako logs android-test` includes the emulator log. Stop shuts down both VMs and retains AVD data. Destroy removes the AVD with the sandbox. Stopping and restarting rechecks the checkout grant.

The broker forwards only the device's ADB transport. Each emulator gets a separate debugging key shared with its own sandbox. The emulator's host ports are loopback-only and the Android network uses restricted user-mode networking with shared Wi-Fi disabled. The host is trusted, like the host filesystem and the supervisor.

## Integration test

From a checkout, build Karibako for the host and stage the Alpine guest test tools using Docker. Supply the archive to the integration test:

```sh
docker run --rm -v "$PWD:/repo:ro" -v "$PWD/build:/out" alpine:3.23 \
    sh /repo/scripts/prepare-android-test-tools.sh /out/guest-tools.tar.gz
python3 scripts/test-android.py build/linux-amd64/karibako build/guest-tools.tar.gz
```

On Windows, pass `build/karibako.exe` as the first argument. Install `platforms;android-35` and `build-tools;36.0.0` in the host SDK for the fixture. The test starts two sandboxes together, compiles and signs an APK in each guest, runs Android instrumentation, checks device isolation and process teardown, and exports results.

## Qualify Gradle on Windows

The Gradle fixture runs the Android Gradle Plugin's `:app:connectedDebugAndroidTest` inside the offline Alpine sandbox, using the Windows WHPX emulator from the standalone SDK configured above. Set `ANDROID_HOME` to that SDK and run `sdkmanager --licenses` before staging the Linux guest tools. A separate x64 container downloads Gradle 8.9, AGP 8.7.3, the SDK, and the instrumentation dependencies. It packages an isolated glibc runtime for the guest tools.

Run from the repository root in PowerShell with Docker configured for Linux containers:

```powershell
$out = Join-Path $env:TEMP 'karibako-gradle-tools'
New-Item -ItemType Directory -Force $out | Out-Null
docker run --rm --platform linux/amd64 `
  --mount "type=bind,source=$($PWD.Path)/scripts,target=/scripts,readonly" `
  --mount "type=bind,source=$env:ANDROID_HOME/licenses,target=/licenses,readonly" `
  --mount "type=bind,source=$out,target=/out" `
  eclipse-temurin:17-jdk sh /scripts/prepare-android-gradle-tools.sh
python scripts/test-android-gradle.py build/karibako.exe "$out/guest-gradle.tar.gz"
```

The test requires a passing Android instrumentation case in the exported JUnit XML. It retains the report and Gradle log in the temporary fixture directory printed at startup. Copy reports to portable filenames before exporting on Windows because Gradle can include the device address and its colon in filenames.
