#!/bin/sh
set -eu
tools=$HOME/.local/share/karibako/packs/android-test/1
runtime=$HOME/karibako-android-tools
export LD_LIBRARY_PATH="$runtime/lib"
export PATH="$runtime/bin:$runtime/jdk/bin:$PATH"
serial=127.0.0.1:9555
attempts=0
until [ "$(adb -s "$serial" shell getprop sys.boot_completed 2>/dev/null | tr -d '\r')" = 1 ]; do
    adb connect "$serial" >/dev/null 2>&1 || :
    attempts=$((attempts + 1))
    if [ "$attempts" -ge 150 ]; then
        adb devices -l
        echo "Android boot or ADB authorization timed out" >&2
        exit 1
    fi
    # adb connect can keep an existing offline transport registered.
    if [ "$((attempts % 10))" -eq 0 ] &&
        adb devices | awk -v serial="$serial" '$1 == serial && $2 == "offline" { found = 1 } END { exit !found }'; then
        echo "Reconnecting offline Android transport $serial" >&2
        adb disconnect "$serial" >/dev/null 2>&1 || :
    fi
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
# Give the encoder time to start the MP4 muxer on a busy KVM host.
adb -s "$serial" shell screenrecord --time-limit 5 /data/local/tmp/karibako.mp4 || {
    status=$?
    echo "Android screenrecord failed with exit status $status" >&2
    exit "$status"
}
adb -s "$serial" pull /data/local/tmp/karibako.mp4 /artifacts/test.mp4
printf '%s\n' "$1" > /workspace/result.txt
git -C /workspace add result.txt
git -C /workspace commit -m "Verify Android sandbox $1"
