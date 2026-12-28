//go:build windows

package control

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// PrepareDir is a no-op: Windows control uses the user-restricted named pipe, not the directory.
func PrepareDir(dir string) (string, error) { return dir, nil }

// Address is the named pipe for dataDir: one pipe per data directory.
func Address(dataDir string) string {
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		abs = dataDir
	}
	sid, _ := currentUserSID()
	sum := sha256.Sum256([]byte(sid + "\x00" + strings.ToLower(filepath.Clean(abs))))
	return `\\.\pipe\avora-` + hex.EncodeToString(sum[:8])
}

// PipeSDDL grants full access to the given user SID only (no inherited
// ACEs, so not Everyone, not other users, not anonymous).
func PipeSDDL(sid string) string { return "D:P(A;;GA;;;" + sid + ")" }

func currentUserSID() (string, error) {
	tok := windows.GetCurrentProcessToken()
	u, err := tok.GetTokenUser()
	if err != nil {
		return "", err
	}
	return u.User.Sid.String(), nil
}

// Listen creates the pipe, restricted to the current user. The first
// instance flag makes a second serve (or a squatter) fail instead of
// sharing the name.
func Listen(dataDir string) (net.Listener, error) {
	sid, err := currentUserSID()
	if err != nil {
		return nil, fmt.Errorf("current user: %w", err)
	}
	return winio.ListenPipe(Address(dataDir), &winio.PipeConfig{
		SecurityDescriptor: PipeSDDL(sid),
		InputBufferSize:    64 << 10,
		OutputBufferSize:   64 << 10,
	})
}

func dial(dataDir string, timeout time.Duration) (net.Conn, error) {
	sid, err := currentUserSID()
	if err != nil {
		return nil, err
	}
	c, err := winio.DialPipe(Address(dataDir), &timeout)
	if err != nil {
		return nil, err
	}
	if err := checkPipeOwner(c, sid); err != nil {
		_ = c.Close()
		return nil, err
	}
	return c, nil
}

// A pipe name is not an identity. Verify the local server's token before
// the first request, failing closed when the peer cannot be queried.
func checkPipeOwner(c net.Conn, want string) error {
	f, ok := c.(interface{ Fd() uintptr })
	if !ok {
		return fmt.Errorf("no pipe handle")
	}
	proc := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetNamedPipeServerProcessId")
	if err := proc.Find(); err != nil {
		return err
	}
	var pid uint32
	if r, _, e := proc.Call(f.Fd(), uintptr(unsafe.Pointer(&pid))); r == 0 {
		return fmt.Errorf("pipe server: %w", e)
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return err
	}
	defer windows.CloseHandle(h)
	var token windows.Token
	if err = windows.OpenProcessToken(h, windows.TOKEN_QUERY, &token); err != nil {
		return err
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return err
	}
	if user.User.Sid.String() != want {
		return fmt.Errorf("control server owner mismatch")
	}
	return nil
}
