#!/bin/sh
# Run in an Alpine 3.23 x86-64 container to stage musl-native guest tools.
set -eu
apk add --no-cache android-tools openjdk17-jdk
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
mkdir "$stage/bin" "$stage/lib"
cp /usr/bin/adb "$stage/bin/"
cp -a /usr/lib/jvm/java-17-openjdk "$stage/jdk"
rm -rf "$stage/jdk/jmods"
for exe in /usr/bin/adb "$stage/jdk/bin/java" "$stage/jdk/lib/server/libjvm.so"; do
    ldd "$exe" | awk '$2 == "=>" && $3 ~ "^/usr/lib/" {print $3}'
done | sort -u | while IFS= read -r library; do
    cp -L "$library" "$stage/lib/"
done
tar -czf "${1:?output archive}" -C "$stage" bin lib jdk
