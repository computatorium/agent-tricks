package secret

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// System returns the Windows Credential Manager. Windows needs no command,
// so the Runner is unused.
func System(Runner) (Store, error) {
	return credentialManager{calls: windowsCalls()}, nil
}

// windowsCalls binds advapi32. The DLL loads on the first call, not here.
func windowsCalls() credentialCalls {
	advapi32 := windows.NewLazySystemDLL("advapi32.dll")
	write, read := advapi32.NewProc("CredWriteW"), advapi32.NewProc("CredReadW")
	free, remove := advapi32.NewProc("CredFree"), advapi32.NewProc("CredDeleteW")
	return credentialCalls{
		write: func(c *credential) error {
			if ok, _, err := write.Call(uintptr(unsafe.Pointer(c)), 0); ok == 0 {
				return err
			}
			return nil
		},
		read: func(target *uint16) (*credential, error) {
			var c *credential
			if ok, _, err := read.Call(uintptr(unsafe.Pointer(target)), credentialGeneric, 0, uintptr(unsafe.Pointer(&c))); ok == 0 {
				return nil, err
			}
			return c, nil
		},
		free: func(c *credential) {
			_, _, _ = free.Call(uintptr(unsafe.Pointer(c))) // CredFree returns nothing to report
		},
		delete: func(target *uint16) error {
			if ok, _, err := remove.Call(uintptr(unsafe.Pointer(target)), credentialGeneric, 0); ok == 0 {
				return err
			}
			return nil
		},
	}
}
