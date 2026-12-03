ssh="$root/etc/ssh"
[ ! -L "$ssh/sshd_config" ]
rm -f "$ssh/karibako_host_key" "$ssh/karibako_authorized_keys" "$root/etc/karibako-services.json"
cp "$seed/hostkey" "$ssh/karibako_host_key"
cp "$seed/authorized" "$ssh/karibako_authorized_keys"
chmod 644 "$ssh/karibako_authorized_keys"
printf '{}\n' > "$root/etc/karibako-services.json"
config=$(mktemp "$ssh/.karibako-restore-XXXXXX")
{
    printf 'HostKey /etc/ssh/karibako_host_key\nAuthorizedKeysFile /etc/ssh/karibako_authorized_keys\n'
    awk 'tolower($1) !~ /^(hostkey|hostcertificate|authorizedkeysfile|authorizedkeyscommand|authorizedkeyscommanduser)$/' "$ssh/sshd_config"
} > "$config"
mv -f "$config" "$ssh/sshd_config"
complete KARIBAKO-RESTORED-KEYS
