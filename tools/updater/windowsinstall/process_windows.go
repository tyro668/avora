package windowsinstall

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	updateMutex   = `Global\Avora.Desktop.Update`
	instanceMutex = `Local\Avora.Desktop.SingleInstance`
)

// Keep the update gate separate from Local\...SingleInstance: the latter
// must actually disappear before AppMutex in the installer can succeed.
func takeGate() (windows.Handle, error) {
	var elevated, n uint32
	if windows.GetTokenInformation(windows.GetCurrentProcessToken(), windows.TokenElevation, (*byte)(unsafe.Pointer(&elevated)), 4, &n) != nil || n != 4 || elevated != 0 {
		return 0, errLayout
	}
	h, err := windows.CreateMutex(nil, false, windows.StringToUTF16Ptr(updateMutex))
	if err != nil {
		if h != 0 {
			windows.CloseHandle(h)
		}
		return 0, errBusy
	}
	return h, nil
}

func instanceGone() bool {
	h, err := windows.OpenMutex(windows.SYNCHRONIZE, false, windows.StringToUTF16Ptr(instanceMutex))
	if h != 0 {
		windows.CloseHandle(h)
	}
	return err == windows.ERROR_FILE_NOT_FOUND
}

// Don't infer idle from the current logon session. Refuse even disconnected
// sessions: they can still have mapped code and live kernels.
func oneSession() bool {
	var id, count uint32
	var sessions *windows.WTS_SESSION_INFO
	if windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &id) != nil || id == 0 ||
		windows.WTSEnumerateSessions(0, 0, 1, &sessions, &count) != nil {
		return false
	}
	defer windows.WTSFreeMemory(uintptr(unsafe.Pointer(sessions)))
	active := false
	for _, s := range unsafe.Slice(sessions, count) {
		if s.SessionID == 0 || s.State == windows.WTSListen {
			continue
		}
		if s.SessionID != id || s.State != windows.WTSActive {
			return false
		}
		active = true
	}
	return active
}

// DesktopCreated captures the current process identity for a handoff from
// an authenticated local desktop channel. Never trust an unbound PID file.
func DesktopCreated(pid uint32) (int64, error) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, errBusy
	}
	defer windows.CloseHandle(h)
	var birth, end, kernel, user windows.Filetime
	if windows.GetProcessTimes(h, &birth, &end, &kernel, &user) != nil {
		return 0, errBusy
	}
	return birth.Nanoseconds(), nil
}

// Hold the kernel object, not a PID, across shutdown. Never terminate the
// target, and never proceed if the desktop crashed while shutting down.
func waitDesktop(ctx context.Context, root string, pid uint32, created int64, ready func() error) error {
	if pid == 0 || pid == uint32(os.Getpid()) || created <= 0 {
		return errBusy
	}
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return errBusy
	}
	defer windows.CloseHandle(h)
	var birth, end, kernel, user windows.Filetime
	var name [512]uint16
	n := uint32(len(name))
	var mine, theirs uint32
	if windows.GetProcessTimes(h, &birth, &end, &kernel, &user) != nil || birth.Nanoseconds() != created ||
		windows.ProcessIdToSessionId(windows.GetCurrentProcessId(), &mine) != nil || windows.ProcessIdToSessionId(pid, &theirs) != nil || mine != theirs ||
		windows.QueryFullProcessImageName(h, 0, &name[0], &n) != nil || !strings.EqualFold(windows.UTF16ToString(name[:n]), filepath.Join(root, "Avora.exe")) {
		return errBusy
	}
	status, err := windows.WaitForSingleObject(h, 0)
	if err != nil || status != uint32(windows.WAIT_TIMEOUT) || ctx.Err() != nil || ready() != nil {
		return errBusy
	}
	deadline := time.Now().Add(90 * time.Second)
	for ctx.Err() == nil && time.Now().Before(deadline) {
		status, err := windows.WaitForSingleObject(h, 150)
		if err != nil || (status != windows.WAIT_OBJECT_0 && status != uint32(windows.WAIT_TIMEOUT)) {
			return errBusy
		}
		if status == windows.WAIT_OBJECT_0 {
			var code uint32
			if windows.GetExitCodeProcess(h, &code) != nil || code != 0 {
				return errBusy
			}
			if instanceGone() {
				return nil
			}
			time.Sleep(150 * time.Millisecond)
		}
	}
	return errBusy
}

// Share-mode probes don't see every loaded DLL. Ask Restart Manager about
// the entire verified set as a single batch. Only query; never issue
// RmShutdown or RmRestart. Any nonzero return, including ERROR_MORE_DATA,
// leaves the tree untouched.
func idleFiles(root string, inv inventory) bool {
	if !oneSession() || !instanceGone() || len(inv.files) == 0 {
		return false
	}
	paths := make([]*uint16, 0, len(inv.files))
	for name := range inv.files {
		w, err := windows.UTF16PtrFromString(filepath.Join(root, name))
		if err != nil {
			return false
		}
		paths = append(paths, w)
	}
	dll := windows.NewLazySystemDLL("rstrtmgr.dll")
	start, register, list, end := dll.NewProc("RmStartSession"), dll.NewProc("RmRegisterResources"), dll.NewProc("RmGetList"), dll.NewProc("RmEndSession")
	if start.Find() != nil || register.Find() != nil || list.Find() != nil || end.Find() != nil {
		return false
	}
	var sid, needed, count, reboot uint32
	var key [33]uint16
	status, _, _ := start.Call(uintptr(unsafe.Pointer(&sid)), 0, uintptr(unsafe.Pointer(&key[0])))
	if status != 0 {
		return false
	}
	defer end.Call(uintptr(sid))
	status, _, _ = register.Call(uintptr(sid), uintptr(len(paths)), uintptr(unsafe.Pointer(&paths[0])), 0, 0, 0, 0)
	if status != 0 {
		return false
	}
	status, _, _ = list.Call(uintptr(sid), uintptr(unsafe.Pointer(&needed)), uintptr(unsafe.Pointer(&count)), 0, uintptr(unsafe.Pointer(&reboot)))
	return status == 0 && needed == 0 && count == 0 && reboot == 0
}
