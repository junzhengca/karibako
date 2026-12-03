//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

func (s Store) WriteSSHConfig(sp Spec, out io.Writer) error {
	if id, err := hex.DecodeString(sp.ID); err != nil || len(id) != 16 {
		return errors.New("invalid sandbox instance ID")
	}
	dir, err := s.Dir(sp.Name)
	if err != nil {
		return err
	}
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	if strings.ContainsAny(executable+dir, "\r\n") || strings.Contains(dir, "${") {
		return errors.New("installation or data path cannot be represented in an OpenSSH profile")
	}

	proxy := "'" + strings.ReplaceAll(executable, "'", "'\\''") + "'"
	if runtime.GOOS == "windows" {
		proxy = "\"" + executable + "\""
	}
	encodedHome := base64.RawURLEncoding.EncodeToString([]byte(s.Home))
	proxy += " _ssh-proxy " + encodedHome + " " + sp.Name + " " + sp.ID
	escapeTokens := func(text string) string { return strings.ReplaceAll(text, "%", "%%") }
	_, err = fmt.Fprintf(out, `Host karibako-%s-%s
    HostName 127.0.0.1
    User agent
    IdentityFile %s
    IdentitiesOnly yes
    IdentityAgent none
    UserKnownHostsFile %s
    GlobalKnownHostsFile none
    HostKeyAlias karibako
    StrictHostKeyChecking yes
    BatchMode yes
    ForwardAgent no
    ControlPath none
    ProxyCommand %s
`, sp.Name, sp.ID,
		escapeTokens(strconvQuotePath(filepath.Join(dir, "identity"))),
		escapeTokens(strconvQuotePath(filepath.Join(dir, "known_hosts"))),
		escapeTokens(proxy))
	return err
}

// ProxyEditorSSH streams OpenSSH traffic to the authenticated sandbox runtime.
func (s Store) ProxyEditorSSH(ctx context.Context, name, id string, in io.Reader, out io.Writer) error {
	release, err := s.SessionOperation(name, "shell")
	if err != nil {
		return err
	}
	defer release()
	sp, err := s.Read(name)
	if err != nil {
		return err
	}
	if sp.ID != id {
		return fmt.Errorf("sandbox %q no longer has instance ID %s", name, id)
	}
	info, err := s.runtime(sp)
	if err != nil {
		return err
	}
	host, _, err := net.SplitHostPort(info.SSH)
	if err != nil || host != "127.0.0.1" {
		return errors.New("invalid guest proxy endpoint")
	}
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp4", info.SSH)
	if err != nil {
		return err
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	go func() {
		_, _ = io.Copy(conn, in)
		_ = conn.(*net.TCPConn).CloseWrite()
	}()
	_, err = io.Copy(out, conn)
	return err
}
