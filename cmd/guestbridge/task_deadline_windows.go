package main

import (
	"errors"
	"io"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func startTaskTree(cmd *exec.Cmd) (*exec.Cmd, func() error, func(), error) {
	if cmd.Err != nil {
		return nil, nil, nil, cmd.Err
	}
	self, err := os.Executable()
	if err != nil {
		return nil, nil, nil, err
	}
	gate, ready, err := os.Pipe()
	if err != nil {
		return nil, nil, nil, err
	}
	defer gate.Close()
	defer ready.Close()
	handle := windows.Handle(gate.Fd())
	if err := windows.SetHandleInformation(handle, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
		return nil, nil, nil, err
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return nil, nil, nil, err
	}
	release := func() { windows.CloseHandle(job) }
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits))); err != nil {
		release()
		return nil, nil, nil, err
	}

	// The guard waits on a separate inherited handle before spawning, so all
	// descendants enter the job before execution without consuming task stdin.
	argv := append([]string{"exec-task-guard", strconv.FormatUint(uint64(handle), 10), cmd.Path}, cmd.Args...)
	guard := exec.Command(self, argv...)
	guard.Dir, guard.Env = cmd.Dir, cmd.Env
	guard.Stdin, guard.Stdout, guard.Stderr = cmd.Stdin, cmd.Stdout, cmd.Stderr
	guard.SysProcAttr = &syscall.SysProcAttr{AdditionalInheritedHandles: []syscall.Handle{syscall.Handle(handle)}}
	if err := guard.Start(); err != nil {
		release()
		return nil, nil, nil, err
	}
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(guard.Process.Pid))
	if err == nil {
		err = windows.AssignProcessToJobObject(job, process)
		windows.CloseHandle(process)
	}
	if err == nil {
		_, err = ready.Write([]byte{1})
	}
	if err != nil {
		release()
		guard.Process.Kill()
		guard.Wait()
		return nil, nil, nil, err
	}
	return guard, func() error { return stopTaskJob(job) }, release, nil
}

func stopTaskJob(job windows.Handle) error {
	if err := windows.TerminateJobObject(job, 1); err != nil {
		return err
	}
	var accounting struct {
		times          [4]int64
		pageFaults     uint32
		totalProcesses uint32
		active         uint32
		terminated     uint32
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		err := windows.QueryInformationJobObject(job, windows.JobObjectBasicAccountingInformation, uintptr(unsafe.Pointer(&accounting)), uint32(unsafe.Sizeof(accounting)), nil)
		if err != nil || accounting.active == 0 {
			return err
		}
		if time.Now().After(deadline) {
			return errors.New("task job did not stop promptly")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func helperTaskGuard(args []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if len(args) < 3 {
		return 1, errors.New("invalid task guard command")
	}
	handle, err := strconv.ParseUint(args[0], 10, 64)
	if err != nil || handle == 0 || uintptr(handle) == ^uintptr(0) {
		return 1, errors.New("invalid task guard handle")
	}
	gate := os.NewFile(uintptr(handle), "task guard")
	var signal [1]byte
	_, err = io.ReadFull(gate, signal[:])
	gate.Close()
	if err != nil || signal[0] != 1 {
		return 1, errors.New("task guard was not admitted to its job")
	}
	cmd := exec.Command(args[1])
	cmd.Args = args[2:]
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	var exit *exec.ExitError
	if err := cmd.Run(); errors.As(err, &exit) {
		return exit.ExitCode(), nil
	} else if err != nil {
		return 127, err
	}
	return 0, nil
}
