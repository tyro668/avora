package cliruntime

import (
	"errors"
	"os/exec"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var ntResumeProcess = windows.NewLazySystemDLL("ntdll.dll").NewProc("NtResumeProcess")

type tree struct {
	mu     sync.Mutex
	job    windows.Handle
	leader windows.Handle
	err    error
}

func (t *tree) prepare(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_SUSPENDED
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.err = err
		return
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		t.err = err
		return
	}
	t.job = job
}

// attach puts the suspended process into the job before any of its code
// (and so any child) runs, then resumes it.
func (t *tree) attach(cmd *exec.Cmd) error {
	if t.err != nil {
		return t.err
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE|windows.PROCESS_SUSPEND_RESUME, false, uint32(cmd.Process.Pid))
	if err != nil {
		return err
	}
	t.leader = h
	if err = windows.AssignProcessToJobObject(t.job, h); err != nil {
		return err
	}
	if status, _, _ := ntResumeProcess.Call(uintptr(h)); status != 0 {
		return errors.New("NtResumeProcess failed")
	}
	return nil
}

func (t *tree) kill(*exec.Cmd) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job != 0 {
		_ = windows.TerminateJobObject(t.job, 1)
	}
}

// Use a retained handle, not a PID. Cmd.Wait must not disable job
// cancellation while the process is still running.
func (t *tree) awaitExit(_ *exec.Cmd, grace time.Duration) bool {
	if grace < 0 {
		grace = 0
	}
	if grace > time.Hour {
		grace = time.Hour
	}
	status, err := windows.WaitForSingleObject(t.leader, uint32((grace+time.Millisecond-1)/time.Millisecond))
	if err != nil {
		t.kill(nil)
		return true
	}
	return status == windows.WAIT_OBJECT_0
}

// killDescendants is left to release, which runs after Wait.
func (t *tree) killDescendants(*exec.Cmd) {}

// release ends whatever is left of the tree and closes the job.
func (t *tree) release() {
	if t.leader != 0 {
		_ = windows.CloseHandle(t.leader)
		t.leader = 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.job != 0 {
		_ = windows.TerminateJobObject(t.job, 1)
		_ = windows.CloseHandle(t.job)
		t.job = 0
	}
}
