//go:build ((windows || linux) && amd64) || (darwin && (amd64 || arm64))

package vm

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type androidEmulator struct {
	address string
	done    chan struct{}
	stop    func()
}

func (e *androidEmulator) connect() (net.Conn, error) {
	select {
	case <-e.done:
		return nil, errors.New("Android emulator exited")
	default:
		return net.DialTimeout("tcp4", e.address, 3*time.Second)
	}
}

// androidPortConflict marks the supervisor error that start classifies as port_conflict.
const androidPortConflict = "Android ADB device port is held by another process"

// checkAndroidPort waits until the emulator listens on its device port and
// fails if any listener on that port belongs to a process outside the
// emulator, so the guest's ADB traffic never reaches a process that took the
// port after Karibako released its reservation.
func checkAndroidPort(port int, owned func(pid int) bool) error {
	deadline := time.Now().Add(10 * time.Second)
	for {
		pids, err := androidPortOwners(port)
		if err != nil {
			return fmt.Errorf("check Android ADB device port %d: %w", port, err)
		}
		for _, pid := range pids {
			if pid <= 0 || !owned(pid) {
				return fmt.Errorf("%s (port %d, PID %d)", androidPortConflict, port, pid)
			}
		}
		if len(pids) > 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("Android emulator is not listening on its ADB device port %d", port)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func androidListener() (*net.TCPListener, error) {
	return net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
}

func wrapAndroidProcess(cmd *exec.Cmd) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd.Args = append([]string{exe, "_guard", strconv.Itoa(os.Getpid()), "--", cmd.Path}, cmd.Args[1:]...)
	cmd.Path = exe
	return nil
}

// androidHostEnv keeps only the host variables the emulator needs, so host
// secrets never reach a process that the guest drives over ADB.
func androidHostEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		upper := strings.ToUpper(name) // Windows names are case-insensitive.
		switch upper {
		case "PATH", "HOME", "USER", "LOGNAME", "TMPDIR", "TMP", "TEMP", "LANG", "LANGUAGE", "TZ",
			"DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "XDG_RUNTIME_DIR",
			"SYSTEMROOT", "WINDIR", "SYSTEMDRIVE", "COMSPEC", "PATHEXT", "USERNAME", "USERPROFILE",
			"HOMEDRIVE", "HOMEPATH", "APPDATA", "LOCALAPPDATA", "PROGRAMDATA", "PROGRAMFILES",
			"PROGRAMFILES(X86)", "NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE", "OS":
			env = append(env, kv)
		default:
			if strings.HasPrefix(upper, "LC_") {
				env = append(env, kv)
			}
		}
	}
	return env
}

func prepareAndroidKey(dir string) ([]byte, error) {
	sdk := os.Getenv("ANDROID_HOME")
	adb := filepath.Join(sdk, "platform-tools", "adb"+executableSuffix)
	if !filepath.IsAbs(sdk) || !isRegularFile(adb) {
		return nil, errors.New("set ANDROID_HOME to the standalone Android SDK with platform-tools installed")
	}
	home := filepath.Join(dir, "android")
	if err := os.Mkdir(home, 0700); err != nil {
		return nil, err
	}
	key := filepath.Join(home, "adbkey")
	if output, err := exec.Command(adb, "keygen", key).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("generate Android device key: %w: %s", err, output)
	}
	return os.ReadFile(key)
}

func startAndroid(dir, image string) (*androidEmulator, error) {
	sdk := os.Getenv("ANDROID_HOME")
	if !filepath.IsAbs(sdk) {
		return nil, errors.New("set ANDROID_HOME to the absolute path of the standalone Android SDK")
	}
	parts := strings.Split(image, ";") // Project service validation checks the SDK package ID.
	sysdir := filepath.Join(parts...)
	exe := filepath.Join(sdk, "emulator", "emulator"+executableSuffix)
	if !isRegularFile(exe) || !isRegularFile(filepath.Join(sdk, sysdir, "system.img")) {
		return nil, fmt.Errorf("Android SDK at %s needs the emulator and %s packages", sdk, image)
	}
	home := filepath.Join(dir, "android")
	avd := filepath.Join(home, "device.avd")
	if strings.ContainsAny(avd, "\r\n") {
		return nil, errors.New("Android AVD path cannot contain newlines")
	}
	if err := os.MkdirAll(avd, 0700); err != nil {
		return nil, err
	}
	if err := writeAtomic(filepath.Join(home, "device.ini"), []byte("avd.ini.encoding=UTF-8\npath="+avd+"\n")); err != nil {
		return nil, err
	}
	config := fmt.Sprintf("AvdId=device\nabi.type=x86_64\nhw.cpu.arch=x86_64\nhw.cpu.ncore=2\nhw.ramSize=2048\nhw.lcd.width=720\nhw.lcd.height=1280\nhw.lcd.density=320\nimage.sysdir.1=%s/\ntag.id=%s\ndisk.dataPartition.size=4G\n", filepath.ToSlash(sysdir), parts[2])
	if err := writeAtomic(filepath.Join(avd, "config.ini"), []byte(config)); err != nil {
		return nil, err
	}

	console, err := androidListener()
	if err != nil {
		return nil, err
	}
	defer console.Close()
	device, err := androidListener()
	if err != nil {
		return nil, err
	}
	defer device.Close()
	report, err := androidListener()
	if err != nil {
		return nil, err
	}
	defer report.Close()
	// Reserve an unused notification endpoint so the emulator never registers
	// this device with the host user's ADB server.
	notifications, err := androidListener()
	if err != nil {
		return nil, err
	}
	go func() {
		for {
			conn, err := notifications.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	log, err := openCappedLog(filepath.Join(dir, "android.log"))
	if err != nil {
		notifications.Close()
		return nil, err
	}

	consolePort := console.Addr().(*net.TCPAddr).Port
	devicePort := device.Addr().(*net.TCPAddr).Port
	reportPort := report.Addr().(*net.TCPAddr).Port
	cmd := exec.Command(exe, "-avd", "device", "-ports", fmt.Sprintf("%d,%d", consolePort, devicePort),
		"-report-console", fmt.Sprintf("tcp:%d,max=15", reportPort), "-no-window", "-no-audio",
		"-no-snapshot", "-no-boot-anim", "-no-metrics", "-accel", "on", "-gpu", "swiftshader",
		"-feature", "-WiFiPacketStream", "-feature", "-Wifi", "-feature", "-VirtioWifi",
		"-feature", "-BluetoothEmulation", "-feature", "-Uwb", "-feature", "-UwbPacketStream", "-feature", "-NfcPacketStream",
		"-feature", "-ModemSimulator", "-feature", "-GnssGrpcV1",
		"-network-user-mode-options", "restrict=on,ipv6=off",
		"-wifi-user-mode-options", "restrict=on,ipv6=off")
	cmd.Dir, cmd.Stdout, cmd.Stderr = home, log, log
	// Emulator helpers can outlive the launcher with the output pipe open.
	cmd.WaitDelay = time.Second
	notificationPort := strconv.Itoa(notifications.Addr().(*net.TCPAddr).Port)
	cmd.Env = append(androidHostEnv(), "ANDROID_HOME="+sdk, "ANDROID_SDK_ROOT="+sdk,
		"ANDROID_USER_HOME="+home, "ANDROID_AVD_HOME="+home, "ANDROID_EMULATOR_HOME="+home,
		"ANDROID_EMULATOR_FEATURES=", "ADB_SERVER_SOCKET=tcp:127.0.0.1:"+notificationPort,
		"ADB_VENDOR_KEYS=", "ANDROID_ADB_SERVER_ADDRESS=127.0.0.1", "ANDROID_ADB_SERVER_PORT="+notificationPort)
	console.Close()
	device.Close()
	kill, owned, err := startAndroidProcess(cmd)
	if err != nil {
		notifications.Close()
		log.Close()
		return nil, fmt.Errorf("start Android emulator: %w", err)
	}
	emulator := &androidEmulator{address: net.JoinHostPort("127.0.0.1", strconv.Itoa(devicePort)), done: make(chan struct{})}
	emulator.stop = func() {
		kill()
		<-emulator.done
	}
	go func() {
		_ = cmd.Wait()
		log.Close()
		notifications.Close()
		close(emulator.done)
		report.Close()
	}()
	if err := report.SetDeadline(time.Now().Add(time.Minute)); err != nil {
		emulator.stop()
		return nil, err
	}
	ready, err := report.AcceptTCP()
	if err == nil {
		defer ready.Close()
		_ = ready.SetReadDeadline(time.Now().Add(3 * time.Second))
		data, readErr := io.ReadAll(io.LimitReader(ready, 16))
		if readErr == nil && strings.TrimSpace(string(data)) == strconv.Itoa(consolePort) {
			if err = checkAndroidPort(devicePort, owned); err == nil {
				fmt.Fprintf(log, "Karibako ADB device port: %d\n", devicePort)
				return emulator, nil
			}
		} else {
			err = errors.New("emulator did not report its reserved console port")
		}
	}
	emulator.stop()
	return nil, fmt.Errorf("Android emulator failed to start: %w; see %s", err, filepath.Join(dir, "android.log"))
}
