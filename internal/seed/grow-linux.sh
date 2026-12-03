before=$(df -kP "$root" | awk 'NR == 2 {print $2}')
[ -n "$before" ]
if [ "$selected" != "$disk" ]; then
    number=$(cat "/sys/class/block/$(basename "$selected")/partition")
    [ -x "$root/usr/bin/growpart" ]
    # Run the cloud image's own partition tooling only in the isolated helper.
    mount -o remount,exec,nodev,nosuid "$root"
    for path in dev proc sys; do
        mount -o bind "/$path" "$root/$path"
    done
    status=0
    chroot "$root" /usr/bin/growpart --update off "$disk" "$number" || status=$?
    for path in sys proc dev; do
        umount "$root/$path"
    done
    [ "$status" -le 1 ]
fi
umount "$root"
if [ "$selected" != "$disk" ]; then
    blockdev --rereadpt "$disk"
    sysdev="/sys/class/block/$(basename "$selected")/dev"
    numbers=
    for attempt in $(seq 1 30); do
        numbers=$(cat "$sysdev" 2>/dev/null || true)
        [ -z "$numbers" ] || break
        sleep 1
    done
    [ -n "$numbers" ]
    # mdev may remove and recreate the ordinary node while processing the reread.
    selected="$(mktemp -d)/root"
    mknod "$selected" b "${numbers%:*}" "${numbers#*:}"
fi
status=0
e2fsck -f -p "$selected" || status=$?
[ "$status" -le 1 ]
resize2fs "$selected"
mount -t ext4 -o noatime,nodev,nosuid,noexec "$selected" "$root"
after=$(df -kP "$root" | awk 'NR == 2 {print $2}')
[ "$after" -gt "$before" ]
complete KARIBAKO-GREW-DISK
