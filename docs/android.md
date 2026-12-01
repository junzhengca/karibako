# Android emulator sandboxes

Karibako can run one headless Android device per sandbox on x64 Windows (WHPX) or x64 Linux (KVM). The host runs the emulator and the sandbox runs Gradle, tests, and its own ADB server. Two sandboxes can use the same sandbox-local ADB port. Each has a separate device, writable AVD directory, and copy of the workspace.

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
