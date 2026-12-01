#!/bin/sh
# Run in an x86-64 eclipse-temurin:17-jdk container with /scripts, /licenses and /out mounted.
set -eu
export DEBIAN_FRONTEND=noninteractive
apt-get update -qq
apt-get install -y --no-install-recommends curl unzip ca-certificates patchelf file

stage=/home/agent/android-gradle
fixture=$(dirname "$0")/android-gradle-test
mkdir -p "$stage/sdk/cmdline-tools" "$stage/cache" /project
cp -R "$fixture/." /project/
cp -R /licenses "$stage/sdk/licenses"
cp -a "$JAVA_HOME" "$stage/jdk"
export JAVA_HOME="$stage/jdk"
export ANDROID_HOME="$stage/sdk" ANDROID_SDK_ROOT="$stage/sdk" GRADLE_USER_HOME="$stage/cache"
curl -fLsS --retry 2 https://dl.google.com/android/repository/commandlinetools-linux-15859902_latest.zip -o /tmp/cmdline.zip
(cd /tmp && printf '%s  cmdline.zip\n' 4e4c464f145a7512b57d088ac6c278c03c9eea610886b35a5e0804e74eedf583 | sha256sum -c)
unzip -q /tmp/cmdline.zip -d "$ANDROID_HOME/cmdline-tools"
mv "$ANDROID_HOME/cmdline-tools/cmdline-tools" "$ANDROID_HOME/cmdline-tools/latest"
"$ANDROID_HOME/cmdline-tools/latest/bin/sdkmanager" --sdk_root="$ANDROID_HOME" \
    'platform-tools' 'platforms;android-35' 'build-tools;34.0.0'
curl -fLsS --retry 2 https://downloads.gradle.org/distributions/gradle-8.9-bin.zip -o /tmp/gradle.zip
curl -fLsS --retry 2 https://downloads.gradle.org/distributions/gradle-8.9-bin.zip.sha256 -o /tmp/gradle.sha256
(cd /tmp && printf '%s  gradle.zip\n' "$(cat gradle.sha256)" | sha256sum -c)
unzip -q /tmp/gradle.zip -d "$stage"

# AGP only creates several test-platform configurations when the device task is realized.
cat >/tmp/prime.gradle <<'EOF'
gradle.projectsEvaluated {
    def app = rootProject.project(':app')
    app.tasks.register('primeDeviceTest') {
        doLast {
            def connected = app.tasks.named('connectedDebugAndroidTest').get()
            println("Resolved " + connected.inputs.files.files.size() + " connected-test inputs")
        }
    }
}
EOF
cd /project
"$stage/gradle-8.9/bin/gradle" --no-daemon --console=plain \
    -Pandroid.aapt2FromMavenOverride="$ANDROID_HOME/build-tools/34.0.0/aapt2" \
    --init-script /tmp/prime.gradle :app:assembleDebug :app:assembleDebugAndroidTest :app:primeDeviceTest

# Keep the glibc JDK and SDK executable on Alpine without changing its system loader.
mkdir "$stage/glibc"
for lib in /usr/lib/x86_64-linux-gnu/*.so*; do
    if [ -f "$lib" ]; then cp -L "$lib" "$stage/glibc/"; fi
done
cp -L /lib64/ld-linux-x86-64.so.2 "$stage/glibc/"
for path in "$stage"/jdk/bin/* "$stage"/jdk/lib/jspawnhelper "$ANDROID_HOME"/build-tools/34.0.0/* "$ANDROID_HOME"/platform-tools/adb; do
    if [ -f "$path" ] && file -b "$path" | grep -q '^ELF.*interpreter'; then
        patchelf --set-interpreter "$stage/glibc/ld-linux-x86-64.so.2" "$path"
    fi
done
rm -rf "$ANDROID_HOME/cmdline-tools"
tar -czf /out/guest-gradle.tar.gz.tmp -C /home/agent android-gradle
mv /out/guest-gradle.tar.gz.tmp /out/guest-gradle.tar.gz
(cd /out && sha256sum guest-gradle.tar.gz > guest-gradle.tar.gz.sha256.tmp &&
    mv guest-gradle.tar.gz.sha256.tmp guest-gradle.tar.gz.sha256)
