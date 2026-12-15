// Package dashboard serves the embedded web dashboard and its JSON API on loopback.
package dashboard

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os/exec"
	"runtime"
	"strconv"
	"time"
)

//go:embed web
var files embed.FS

// Handler serves the embedded app at / and passes /api/v1/ to api.
func Handler(api http.Handler) http.Handler {
	app, err := fs.Sub(files, "web")
	if err != nil {
		panic(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/api/v1/", api)
	mux.Handle("/", http.FileServerFS(app))
	return mux
}

// Listen binds host:port and refuses an address that is not loopback unless allowRemote is set.
func Listen(host string, port int, allowRemote bool) (net.Listener, error) {
	addr, err := net.ResolveTCPAddr("tcp", net.JoinHostPort(host, strconv.Itoa(port)))
	if err != nil {
		return nil, err
	}
	if !addr.IP.IsLoopback() && !allowRemote {
		return nil, fmt.Errorf("%s is not a loopback address; pass --unsafe-allow-remote to serve the dashboard to other hosts", host)
	}
	return net.ListenTCP("tcp", addr)
}

// Serve answers requests on ln until ctx ends, then waits briefly for open requests.
func Serve(ctx context.Context, ln net.Listener, h http.Handler) error {
	// Requests inherit ctx so log streams end on Ctrl-C instead of holding up Shutdown.
	server := &http.Server{Handler: h, ReadHeaderTimeout: 10 * time.Second, BaseContext: func(net.Listener) context.Context { return ctx }}
	done := make(chan error, 1)
	go func() { done <- server.Serve(ln) }()
	select {
	case err := <-done:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdown); err != nil {
		return server.Close()
	}
	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// OpenBrowser asks the host to open url in the default browser.
func OpenBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}
