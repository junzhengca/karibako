from pathlib import Path
import hashlib
import json
import os
import subprocess
import sys
import tempfile

binary = Path(sys.argv[1]).resolve(strict=True)

with tempfile.TemporaryDirectory(prefix='kb-restore-whpx-') as temp:
    root = Path(temp)
    home = root / 'state'
    env = {**os.environ, 'KARIBAKO_HOME': str(home)}

    def kb(*args, status=0):
        proc = subprocess.run([binary, *args], env=env, cwd=root, capture_output=True, timeout=400)
        if proc.returncode != status:
            raise RuntimeError((args, proc.returncode, proc.stdout, proc.stderr))
        return proc.stdout.strip()

    cached = Path(os.fsdecode(kb('image', 'pull')))
    profile = root / 'profile.toml'
    profile.write_text("""[guest]
bootstrap = '''
#!/bin/sh
cat > /etc/local.d/restore-model.start <<'SCRIPT'
#!/bin/sh
set -eu
mnt=$(mktemp -d)
mount -t iso9660 -o ro LABEL=CIDATA "$mnt" || exit 0
trap 'umount "$mnt"; rmdir "$mnt"' EXIT
if [ -f "$mnt/restore" ]; then
    cp "$mnt/authorized" /home/agent/.ssh/authorized_keys
    chmod 600 /home/agent/.ssh/authorized_keys
    chown agent:agent /home/agent/.ssh/authorized_keys
    cp "$mnt/hostkey" /etc/ssh/karibako_host_key
    chmod 600 /etc/ssh/karibako_host_key
    cp "$mnt/services" /etc/karibako-services.json
    rc-service sshd restart
fi
SCRIPT
chmod 755 /etc/local.d/restore-model.start
rc-update add local default
'''
""")
    instances = home / 'instances'

    def ssh_to(new, credentials):
        state = json.loads((instances / new / 'runtime.json').read_text())
        host, port = state['SSH'].split(':')
        return subprocess.run([
            'ssh', '-F', 'none', '-o', 'BatchMode=yes', '-o', 'IdentitiesOnly=yes', '-o', 'HostKeyAlias=karibako',
            '-o', 'StrictHostKeyChecking=yes', '-o', f'UserKnownHostsFile={instances / new / "known_hosts"}',
            '-i', instances / credentials / 'identity', '-p', port, f'agent@{host}', 'cat /artifacts/proof.txt',
        ], env=env, cwd=root, capture_output=True, timeout=30)

    kb('create', 'source', '--offline', '--config', profile, '--memory', '512', '--disk', '2')
    try:
        assert json.loads(kb('doctor', '--json'))['whpx']
        kb('exec', 'source', '--', 'sh', '-ec', 'echo whpx-proof > /artifacts/proof.txt')
        kb('stop', 'source')
        kb('checkpoint', 'source', 'linux-disk')
        linux = json.loads(kb('restore', 'linux-disk', 'linux-clone'))
        assert not json.loads(kb('inspect', 'linux-clone'))['running']
        kb('start', 'linux-clone')
        assert kb('exec', 'linux-clone', '--', 'cat', '/artifacts/proof.txt') == b'whpx-proof'
        assert ssh_to('linux-clone', 'source').returncode == 255
        kb('destroy', 'linux-clone', '--discard')
        print('Native WHPX Linux restoration preserved guest data and rejected the original SSH key.', flush=True)

        # Model the Windows provisioner's seed contract inside a disposable known guest.
        # The Karibako host follows the exact Windows archive, key gate and shutdown path.
        record = instances / 'source' / 'instance.json'
        alpha = json.loads(record.read_text())
        record.write_text(json.dumps({**alpha, 'guest_os': 'windows', 'firmware': 'bios'}))
        with cached.open('rb') as stream:
            (record.parent / 'windows-base.sha256').write_text(hashlib.file_digest(stream, 'sha256').hexdigest() + '\n')
        kb('checkpoint', 'source', 'windows-model')
        clone = json.loads(kb('restore', 'windows-model', 'windows-clone'))
        assert clone['guest_os'] == 'windows' and clone['id'] != alpha['id'] and clone['id'] != linux['id']
        assert not json.loads(kb('inspect', 'windows-clone'))['running']
        kb('start', 'windows-clone')
        assert ssh_to('windows-clone', 'windows-clone').stdout.strip() == b'whpx-proof'
        rejected = ssh_to('windows-clone', 'source')
        assert rejected.returncode == 255 and b'Permission denied (publickey)' in rejected.stderr, rejected.stderr
        kb('destroy', 'windows-clone', '--discard')
        record.write_text(json.dumps(alpha))
        kb('start', 'source')
        assert ssh_to('source', 'source').stdout.strip() == b'whpx-proof'
        print('Native WHPX Windows host rekey path passed with a synthetic guest provisioner; original key stayed valid only on the source.', flush=True)
    finally:
        for name in ('linux-clone', 'windows-clone', 'source'):
            subprocess.run([binary,'destroy',name,'--discard'],env=env,cwd=root,capture_output=True,timeout=150)
