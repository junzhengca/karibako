#!/bin/sh
set -eu
tools=$HOME/.local/share/karibako/packs/android-test/1
runtime=$HOME/karibako-android-tools
export LD_LIBRARY_PATH="$runtime/lib"
export PATH="$runtime/bin:$runtime/jdk/bin:$PATH"
serial=127.0.0.1:9555
until [ "$(adb -s "$serial" shell getprop sys.boot_completed 2>/dev/null | tr -d '\r')" = 1 ]; do
    adb connect "$serial" >/dev/null 2>&1 || :
    sleep 2
done
adb -s "$serial" shell "echo $1 > /data/local/tmp/karibako-marker"
mkdir -p /tmp/android-build/classes /tmp/android-build/dex
cd /tmp/android-build
javac --release 8 -cp "$tools/android.jar" -d classes /workspace/Probe.java
java -cp "$tools/d8.jar" com.android.tools.r8.D8 --min-api 23 --lib "$tools/android.jar" \
    --output dex classes/dev/karibako/probe/Probe.class
cp "$tools/stub.apk" probe.apk
jar uf probe.apk -C dex classes.dex
keytool -genkeypair -keystore probe.jks -storepass changeit -keypass changeit \
    -alias probe -keyalg RSA -keysize 2048 -validity 1 -dname CN=Karibako
java -jar "$tools/apksigner.jar" sign --ks probe.jks --ks-pass pass:changeit \
    --key-pass pass:changeit --out /artifacts/probe.apk probe.apk
adb -s "$serial" install -r /artifacts/probe.apk
adb -s "$serial" shell am instrument -w dev.karibako.probe/.Probe > /artifacts/instrumentation.txt
grep 'INSTRUMENTATION_RESULT: karibako=dev.karibako.probe' /artifacts/instrumentation.txt
grep '^INSTRUMENTATION_CODE: -1' /artifacts/instrumentation.txt
adb -s "$serial" logcat -d > /artifacts/logcat.txt
adb -s "$serial" exec-out screencap -p > /artifacts/screen.png
printf '%s\n' "$1" > /workspace/result.txt
git add /workspace/result.txt
git commit -m "Verify Android sandbox $1"
