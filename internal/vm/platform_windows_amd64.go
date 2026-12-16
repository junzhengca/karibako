package vm

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var privateStoreDirs = []string{"instances", "locks"}

func hostIsVirtualMachine() bool { return false }

func privateDir(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString("D:P(A;OICI;FA;;;SY)(A;OICI;FA;;;" + user.User.Sid.String() + ")")
	if err != nil {
		return err
	}
	acl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
}

func checkPrivateDir(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s must be an ordinary directory", path)
	}
	return nil
}

func lockFile(f *os.File, exclusive bool) error {
	flags := uint32(windows.LOCKFILE_FAIL_IMMEDIATELY)
	if exclusive {
		flags |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	return windows.LockFileEx(windows.Handle(f.Fd()), flags, 0, 1, 0, &windows.Overlapped{})
}

func lockBusy(err error) bool { return errors.Is(err, windows.ERROR_LOCK_VIOLATION) }

func detachedProcess() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NEW_PROCESS_GROUP | 0x00000008}
}

func killOnCloseJob() (windows.Handle, error) {
	h, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0, err
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	if err != nil {
		windows.CloseHandle(h)
		return 0, err
	}
	return h, nil
}

// All children inherit this job. Windows destroys the VMM if its supervisor exits.
func containSupervisor() (windows.Handle, error) {
	h, err := killOnCloseJob()
	if err != nil {
		return 0, err
	}
	if err := windows.AssignProcessToJobObject(h, windows.CurrentProcess()); err != nil {
		windows.CloseHandle(h)
		return 0, err
	}
	return h, nil
}

func startVMM(cmd *exec.Cmd) (func(), error) {
	// The job handle stays open until supervisor exit. Closing it would kill this process too.
	if _, err := containSupervisor(); err != nil {
		return nil, err
	}
	return func() {}, cmd.Start()
}

func killVMM(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
}

func GuardVMM(parent int, argv []string) error {
	if parent <= 1 || len(argv) == 0 || os.Getppid() != parent {
		return errors.New("invalid Android emulator guard")
	}
	// Wait until the supervisor has added this process to the Android job.
	var signal [1]byte
	if _, err := io.ReadFull(os.Stdin, signal[:]); err != nil {
		return err
	}
	child := exec.Command(argv[0], argv[1:]...)
	child.Stdout, child.Stderr = os.Stdout, os.Stderr
	child.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return child.Run()
}

func startAndroidProcess(cmd *exec.Cmd) (func(), func(int) bool, error) {
	if err := wrapAndroidProcess(cmd); err != nil {
		return nil, nil, err
	}
	gate, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	defer gate.Close()
	job, err := killOnCloseJob()
	if err != nil {
		return nil, nil, err
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := cmd.Start(); err != nil {
		windows.CloseHandle(job)
		return nil, nil, err
	}
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(cmd.Process.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, process)
		windows.CloseHandle(process)
	}
	if err == nil {
		_, err = gate.Write([]byte{1})
	}
	if err != nil {
		windows.CloseHandle(job)
		killVMM(cmd)
		_ = cmd.Wait()
		return nil, nil, err
	}
	// The emulator and its helpers inherit the guard's job.
	owned := func(pid int) bool {
		process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
		if err != nil {
			return false
		}
		defer windows.CloseHandle(process)
		var member int32
		ok, _, _ := isProcessInJob.Call(uintptr(process), uintptr(job), uintptr(unsafe.Pointer(&member)))
		return ok != 0 && member != 0
	}
	kill := func() {
		defer windows.CloseHandle(job)
		_ = windows.TerminateJobObject(job, 1)
		// Windows releases the AVD's file handles asynchronously on job termination.
		// Keep the sandbox's supervisor lock until the Android job has drained.
		var accounting struct {
			times           [4]int64
			pageFaults      uint32
			totalProcesses  uint32
			activeProcesses uint32
			terminatedProcs uint32
		}
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			err := windows.QueryInformationJobObject(job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&accounting)), uint32(unsafe.Sizeof(accounting)), nil)
			if err != nil || accounting.activeProcesses == 0 {
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	return kill, owned, nil
}

var isProcessInJob = windows.NewLazySystemDLL("kernel32.dll").NewProc("IsProcessInJob")

// androidPortOwners returns the PIDs of the IPv4 and IPv6 TCP listeners on port.
func androidPortOwners(port int) ([]int, error) {
	var pids []int
	// MIB_TCPROW_OWNER_PID and MIB_TCP6ROW_OWNER_PID: row size, local port offset, PID offset.
	for _, family := range []struct {
		af                  uintptr
		size, portAt, pidAt int
	}{{windows.AF_INET, 24, 8, 20}, {windows.AF_INET6, 56, 20, 52}} {
		const tcpTableOwnerPIDListener = 3
		table, err := tcpOwnerTable(family.af, tcpTableOwnerPIDListener)
		if err != nil {
			return nil, fmt.Errorf("list TCP listeners: %w", err)
		}
		rows := table[4:]
		for n := binary.LittleEndian.Uint32(table); n > 0 && len(rows) >= family.size; n-- {
			row := rows[:family.size]
			rows = rows[family.size:]
			// The port is in network byte order.
			if int(binary.BigEndian.Uint16(row[family.portAt:])) == port {
				pids = append(pids, int(binary.LittleEndian.Uint32(row[family.pidAt:])))
			}
		}
	}
	return pids, nil
}
