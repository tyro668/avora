package windowsinstall

import (
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Only direct, local fixed NTFS paths. In particular, a drive letter by itself
// doesn't rule out mapped drives, SUBST, mount points, or ancestor junctions.
func localPath(name string) bool {
	vol := filepath.VolumeName(name)
	if len(vol) != 2 || vol[1] != ':' || len(name) <= 3 || len(name) >= 260 || !filepath.IsAbs(name) || filepath.Clean(name) != name || strings.ContainsAny(name[2:], ":\x00") {
		return false
	}
	root, err := windows.UTF16PtrFromString(vol + `\`)
	if err != nil || windows.GetDriveType(root) != windows.DRIVE_FIXED {
		return false
	}
	var fsName [32]uint16
	var flags uint32
	const readOnlyVolume = 0x00080000
	if windows.GetVolumeInformation(root, nil, 0, nil, nil, &flags, &fsName[0], uint32(len(fsName))) != nil || flags&readOnlyVolume != 0 || windows.UTF16ToString(fsName[:]) != "NTFS" {
		return false
	}
	for p := name; len(p) > 3; p = filepath.Dir(p) {
		w, err := windows.UTF16PtrFromString(p)
		if err != nil || strings.TrimRight(p, " .") != p {
			return false
		}
		attr, err := windows.GetFileAttributes(w)
		if err != nil || attr&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
			return false
		}
	}
	return true
}

func canonical(h windows.Handle, name string) bool {
	var b [512]uint16
	n, err := windows.GetFinalPathNameByHandle(h, &b[0], uint32(len(b)), 0)
	return err == nil && n > 0 && n < uint32(len(b)) && strings.EqualFold(windows.UTF16ToString(b[:n]), `\\?\`+name)
}

// TrustedInstaller is the default owner of Program Files. No ordinary user,
// including the one requesting elevation, may modify an all-users tree.
func trustedACL(h windows.Handle, machine bool) bool {
	sd, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil || !sd.IsValid() {
		return false
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false
	}
	trusted := func(sid *windows.SID) bool {
		const installer = "S-1-5-80-956008885-3418522649-1831038044-1853292631-2271478464"
		return sid != nil && sid.IsValid() && (sid.IsWellKnown(windows.WinLocalSystemSid) || sid.IsWellKnown(windows.WinBuiltinAdministratorsSid) || sid.String() == installer || (!machine && sid.Equals(user.User.Sid)))
	}
	owner, _, err := sd.Owner()
	if err != nil || !trusted(owner) {
		return false
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		return false
	}
	const write = windows.GENERIC_ALL | windows.GENERIC_WRITE | windows.DELETE | windows.WRITE_DAC | windows.WRITE_OWNER | windows.FILE_WRITE_DATA | windows.FILE_APPEND_DATA | windows.FILE_WRITE_EA | windows.FILE_WRITE_ATTRIBUTES | 0x40 // FILE_DELETE_CHILD
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(acl, i, &ace) != nil {
			return false
		}
		if ace.Header.AceType == windows.ACCESS_DENIED_ACE_TYPE {
			continue
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			return false
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if ace.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 && sid.IsWellKnown(windows.WinCreatorOwnerSid) {
			continue
		}
		if ace.Mask&write != 0 && !trusted(sid) {
			return false
		}
	}
	return true
}

func openChecked(name string, dir, machine bool, access, share uint32) (*os.File, error) {
	w, err := windows.UTF16PtrFromString(name)
	if err != nil || len(name) >= 260 {
		return nil, errLayout
	}
	h, err := windows.CreateFile(w, access|windows.READ_CONTROL|windows.FILE_READ_ATTRIBUTES, share, nil, windows.OPEN_EXISTING, windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return nil, err
	}
	var info windows.ByHandleFileInformation
	if windows.GetFileInformationByHandle(h, &info) != nil || !canonical(h, name) || !trustedACL(h, machine) ||
		info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || (info.FileAttributes&windows.FILE_ATTRIBUTE_DIRECTORY != 0) != dir ||
		(!dir && (info.NumberOfLinks != 1 || info.FileAttributes&windows.FILE_ATTRIBUTE_READONLY != 0)) {
		windows.CloseHandle(h)
		return nil, errLayout
	}
	return os.NewFile(uintptr(h), name), nil
}

func protectDir(name string, machine bool) (*os.File, error) {
	if !localPath(name) {
		return nil, errLayout
	}
	return openChecked(name, true, machine, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE)
}

func freeSpace(dir string, needed int64) bool {
	var available uint64
	w, err := windows.UTF16PtrFromString(dir + `\`)
	return err == nil && needed >= 0 && windows.GetDiskFreeSpaceEx(w, &available, nil, nil) == nil && available >= uint64(needed)+(64<<20)
}

// os.Rename on Windows can replace an existing destination. Never do that
// during a switch or recovery, even if another process created it just now.
func moveNew(from, to string) error {
	src, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	dst, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	return windows.MoveFileEx(src, dst, windows.MOVEFILE_WRITE_THROUGH)
}

// Use no sharing for the last preflight. In user scope require the access
// necessary to actually replace these files without seeking elevation.
func managedOpen(machine, exclusive bool) openEntry {
	return func(path string, dir bool) (*os.File, error) {
		if dir {
			return protectDir(path, machine)
		}
		access, share := uint32(windows.GENERIC_READ), uint32(windows.FILE_SHARE_READ)
		if exclusive {
			share = 0
			if !machine {
				access |= windows.DELETE
			}
		}
		return openChecked(path, false, machine, access, share)
	}
}

// Check both sides of a rename before shutting down. In particular, a
// writable stage alone doesn't prove the original name can be restored.
func canRename(dir string, remove bool) bool {
	access := uint32(windows.FILE_APPEND_DATA) // FILE_ADD_SUBDIRECTORY on directories
	if remove {
		access = windows.DELETE
	}
	h, err := openChecked(dir, true, false, access, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE)
	if err != nil {
		return false
	}
	return h.Close() == nil
}

func (r Request) canSwitch(exited bool) bool {
	return freeSpace(r.WorkDir, 0) && canRename(filepath.Dir(r.Root), false) && canRename(r.WorkDir, false) &&
		canRename(r.stage(), true) && (!exited || canRename(r.Root, true))
}
