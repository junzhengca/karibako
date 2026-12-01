//go:build windows

package main

import (
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sync"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
)

const serviceName = "KaribakoGuestBridge"

func defaultServicesConfigPath() string {
	base := os.Getenv("ProgramData")
	if base == "" {
		base = `C:\ProgramData`
	}
	return filepath.Join(base, "Karibako", "services.json")
}

func defaultGuestPaths() guestPaths {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		home = `C:\Users\agent`
	}
	return guestPaths{
		workspace: `C:\workspace`,
		artifacts: `C:\artifacts`,
		home:      home,
	}
}

func runDaemon() {
	if isSvc, err := svc.IsWindowsService(); err == nil && isSvc {
		if err := svc.Run(serviceName, &bridgeService{configPath: defaultServicesConfigPath()}); err != nil {
			log.Fatal(err)
		}
		return
	}
	serveLoop(nil, defaultServicesConfigPath())
}

type bridgeService struct {
	configPath string
}

func (b *bridgeService) Execute(_ []string, r <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	const accepted = svc.AcceptStop | svc.AcceptShutdown
	status <- svc.Status{State: svc.StartPending}
	stop := make(chan struct{})
	done := make(chan struct{})
	go func() {
		defer close(done)
		serveLoop(stop, b.configPath)
	}()
	status <- svc.Status{State: svc.Running, Accepts: accepted}
	for {
		select {
		case c := <-r:
			switch c.Cmd {
			case svc.Interrogate:
				status <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				close(stop)
				<-done
				return false, 0
			}
		case <-done:
			return false, 0
		}
	}
}

func openPort() (io.ReadWriteCloser, error) {
	return openOverlappedDevice(`\\.\Global\` + portName)
}

// overlappedPort wraps a Win32 handle opened with FILE_FLAG_OVERLAPPED so
// yamux can perform concurrent full-duplex Read and Write calls without
// serializing on synchronous file I/O locks.
type overlappedPort struct {
	mu     sync.RWMutex
	active sync.WaitGroup
	handle windows.Handle
	closed bool
}

func openOverlappedDevice(path string) (io.ReadWriteCloser, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(
		p,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		0,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OVERLAPPED,
		0,
	)
	if err != nil {
		return nil, fmt.Errorf("open virtio-serial device %s: %w", path, err)
	}
	return &overlappedPort{handle: h}, nil
}

func (p *overlappedPort) acquire() (windows.Handle, error) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	if p.closed {
		return windows.InvalidHandle, os.ErrClosed
	}
	p.active.Add(1)
	return p.handle, nil
}

func (p *overlappedPort) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	h, err := p.acquire()
	if err != nil {
		return 0, err
	}
	defer p.active.Done()

	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(ev)

	var ov windows.Overlapped
	ov.HEvent = ev
	var n uint32
	err = windows.ReadFile(h, b, &n, &ov)
	if err == nil {
		if n == 0 {
			return 0, io.EOF
		}
		return int(n), nil
	}
	if errors.Is(err, windows.ERROR_IO_PENDING) {
		if _, werr := windows.WaitForSingleObject(ev, windows.INFINITE); werr != nil {
			_ = windows.CancelIoEx(h, &ov)
			return 0, werr
		}
		err = windows.GetOverlappedResult(h, &ov, &n, false)
	}
	if err != nil {
		return int(n), mapWinIOError(err)
	}
	if n == 0 {
		return 0, io.EOF
	}
	return int(n), nil
}

func (p *overlappedPort) Write(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	h, err := p.acquire()
	if err != nil {
		return 0, err
	}
	defer p.active.Done()

	ev, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(ev)

	var ov windows.Overlapped
	ov.HEvent = ev
	var n uint32
	err = windows.WriteFile(h, b, &n, &ov)
	if errors.Is(err, windows.ERROR_IO_PENDING) {
		if _, werr := windows.WaitForSingleObject(ev, windows.INFINITE); werr != nil {
			_ = windows.CancelIoEx(h, &ov)
			return 0, werr
		}
		err = windows.GetOverlappedResult(h, &ov, &n, false)
	}
	if err != nil {
		return int(n), mapWinIOError(err)
	}
	return int(n), nil
}

func (p *overlappedPort) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	h := p.handle
	p.mu.Unlock()

	_ = windows.CancelIoEx(h, nil)
	p.active.Wait()
	return windows.CloseHandle(h)
}

func mapWinIOError(err error) error {
	switch {
	case errors.Is(err, windows.ERROR_BROKEN_PIPE), errors.Is(err, windows.ERROR_HANDLE_EOF):
		return io.EOF
	case errors.Is(err, windows.ERROR_OPERATION_ABORTED):
		return os.ErrClosed
	default:
		return err
	}
}
