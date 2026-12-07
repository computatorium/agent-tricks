package login

import (
	"errors"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// junction makes path a directory junction to target. Unlike a symbolic
// link it needs no Developer Mode or administrator rights.
func junction(target, path string) error {
	target, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	if err := os.Mkdir(path, 0o700); err != nil {
		return err
	}
	if err := setMountPoint(target, path); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

// setMountPoint writes a junction's reparse data onto the empty directory
// at path.
func setMountPoint(target, path string) error {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING,
		windows.FILE_FLAG_OPEN_REPARSE_POINT|windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return err
	}
	defer func() { _ = windows.CloseHandle(handle) }() // the reparse data is written or not by now
	buffer := mountPointBuffer(target)
	var returned uint32
	return windows.DeviceIoControl(handle, windows.FSCTL_SET_REPARSE_POINT, &buffer[0], uint32(len(buffer)), nil, 0, &returned, nil)
}

func matchesLinkKind(l Link) bool {
	name, err := windows.UTF16PtrFromString(l.Path)
	if err != nil {
		return false
	}
	var data windows.Win32finddata
	h, err := windows.FindFirstFile(name, &data)
	if err != nil {
		return false
	}
	defer windows.FindClose(h)
	return l.Kind == LinkSymlink && data.Reserved0 == windows.IO_REPARSE_TAG_SYMLINK || l.Kind == LinkJunction && data.Reserved0 == windows.IO_REPARSE_TAG_MOUNT_POINT
}
