package vm

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"sync"
	"time"
	"unsafe"

	"github.com/hashicorp/yamux"
	"golang.org/x/sys/windows"
)

func machineArgs(sp Spec, address string) []string {
	_, port, _ := net.SplitHostPort(address)
	return []string{"-name", "karibako-" + sp.Name, "-no-user-config", "-nodefaults", "-machine", "q35", "-accel", "whpx",
		"-smp", strconv.Itoa(sp.CPUs), "-m", strconv.Itoa(sp.MemoryMiB), "-display", "none", "-nic", "none", "-no-reboot",
		"-serial", "file:console.log", "-qmp", "stdio", "-boot", "order=c",
		"-drive", "file=disk.qcow2,format=qcow2,if=virtio", "-cdrom", "seed.iso",
		"-device", "virtio-serial-pci", "-chardev", "socket,id=control,host=127.0.0.1,port=" + port,
		"-device", "virtserialport,chardev=control,name=org.karibako.control"}
}

func controlHandler(token, id string, shutdown func(bool)) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+token)) != 1 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		switch {
		case r.Method == "GET" && r.URL.Path == "/status":
			fmt.Fprint(w, id)
		case r.Method == "POST" && (r.URL.Path == "/stop" || r.URL.Path == "/force"):
			shutdown(r.URL.Path == "/force")
			w.WriteHeader(http.StatusAccepted)
		default:
			http.NotFound(w, r)
		}
	})
}

// All children inherit this job. Windows destroys the VMM if its supervisor exits.
func containSupervisor() (windows.Handle, error) {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	if err == nil {
		err = windows.AssignProcessToJobObject(h, windows.CurrentProcess())
	}
	if err != nil {
		windows.CloseHandle(h)
		return 0, err
	}
	return h, nil
}

// Supervise runs as a dedicated background process and exclusively owns QMP.
func (s Store) Supervise(name string) error {
	sp, err := s.Read(name)
	if err != nil {
		return err
	}
	dir, _ := s.Dir(name)
	job, err := containSupervisor()
	if err != nil {
		return fmt.Errorf("supervisor job: %w", err)
	}
	// Closing the job terminates this process too. Keep it until the OS closes it at exit.
	_ = job
	lock, err := acquire(filepath.Join(dir, "running.lock"))
	if err != nil {
		return err
	}
	defer lock.Close()
	transport, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer transport.Close()
	proxy, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer proxy.Close()
	management, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer management.Close()
	q, err := tool("qemu-system-x86_64")
	if err != nil {
		return err
	}
	cmd := exec.Command(q, machineArgs(sp, transport.Addr().String())...)
	cmd.Dir = dir
	cmd.Stderr = os.Stderr
	input, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return err
	}
	defer cmd.Process.Kill()
	var writer sync.Mutex
	send := func(op string) {
		writer.Lock()
		defer writer.Unlock()
		_ = json.NewEncoder(input).Encode(map[string]string{"execute": op})
	}
	go func() {
		dec := json.NewDecoder(output)
		for {
			var msg map[string]json.RawMessage
			if dec.Decode(&msg) != nil {
				return
			}
			if msg["QMP"] != nil {
				send("qmp_capabilities")
			}
		}
	}()
	server := &http.Server{ReadHeaderTimeout: 3 * time.Second, IdleTimeout: 5 * time.Second, MaxHeaderBytes: 4096}
	state := runtimeInfo{Control: management.Addr().String(), SSH: proxy.Addr().String(), Token: newID() + newID(), Instance: sp.ID}
	server.Handler = controlHandler(state.Token, sp.ID, func(force bool) {
		if force {
			_ = cmd.Process.Kill()
		} else {
			send("system_powerdown")
		}
	})
	go server.Serve(management)
	defer server.Close()
	path := filepath.Join(dir, "runtime.json")
	if err = writeJSON(path, state); err != nil {
		return err
	}
	defer os.Remove(path)
	bridgeErr := make(chan error, 1)
	go func() {
		conn, err := transport.Accept()
		if err != nil {
			bridgeErr <- err
			return
		}
		transport.Close()
		cfg := yamux.DefaultConfig()
		cfg.LogOutput = io.Discard
		mux, err := yamux.Client(conn, cfg)
		if err != nil {
			conn.Close()
			bridgeErr <- err
			return
		}
		defer mux.Close()
		go s.serveServices(mux, sp, dir)
		for {
			local, err := proxy.Accept()
			if err != nil {
				return
			}
			go func() {
				defer local.Close()
				stream, err := mux.Open()
				if err != nil {
					return
				}
				defer stream.Close()
				done := make(chan struct{})
				go func() { _, _ = io.Copy(stream, local); stream.Close(); close(done) }()
				_, _ = io.Copy(local, stream)
				local.Close()
				<-done
			}()
		}
	}()
	dead := make(chan error, 1)
	go func() { dead <- cmd.Wait() }()
	select {
	case err := <-dead:
		return err
	case err := <-bridgeErr:
		cmd.Process.Kill()
		<-dead
		return err
	}
}

var localHTTP = &http.Client{Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true}, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func callControl(info runtimeInfo, method, path string) error {
	host, _, err := net.SplitHostPort(info.Control)
	if err != nil || host != "127.0.0.1" {
		return errors.New("invalid supervisor endpoint")
	}
	req, err := http.NewRequestWithContext(context.Background(), method, "http://"+info.Control+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+info.Token)
	resp, err := localHTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("supervisor %s: %s", path, resp.Status)
	}
	if path == "/status" {
		v, err := io.ReadAll(io.LimitReader(resp.Body, 128))
		if err != nil || string(v) != info.Instance {
			return errors.New("supervisor identity mismatch")
		}
	}
	return nil
}
func (s Store) runtime(sp Spec) (runtimeInfo, error) {
	dir, _ := s.Dir(sp.Name)
	var run runtimeInfo
	if err := readJSON(filepath.Join(dir, "runtime.json"), &run); err != nil {
		return run, err
	}
	if run.Instance != sp.ID {
		return run, errors.New("stale supervisor record")
	}
	return run, callControl(run, "GET", "/status")
}
func (s Store) Running(sp Spec) bool { _, err := s.runtime(sp); return err == nil }
