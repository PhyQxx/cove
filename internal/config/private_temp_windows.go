package config

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Protect the credential from the instant the temporary file is created.
// os.Chmod on Windows only controls the read-only attribute; it cannot express
// Unix owner-only permissions. Disable inherited ACEs and grant access to the
// current account and SYSTEM explicitly. Never write a secret if this fails.
func createPrivateTemp(dir, pattern string, _ os.FileMode) (*os.File, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("identify credential owner: %w", err)
	}
	sid := user.User.Sid.String()
	sddl := "D:P(A;;FA;;;" + sid + ")"
	if sid != "S-1-5-18" {
		sddl += "(A;;FA;;;SY)"
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return nil, fmt.Errorf("create credential security descriptor: %w", err)
	}
	attrs := windows.SecurityAttributes{
		Length:             uint32(unsafe.Sizeof(windows.SecurityAttributes{})),
		SecurityDescriptor: sd,
	}
	for range 10 {
		var nonce [16]byte
		if _, err := rand.Read(nonce[:]); err != nil {
			return nil, err
		}
		name := filepath.Join(dir, strings.Replace(pattern, "*", hex.EncodeToString(nonce[:]), 1))
		path, err := windows.UTF16PtrFromString(name)
		if err != nil {
			return nil, err
		}
		h, err := windows.CreateFile(path, windows.GENERIC_WRITE|windows.READ_CONTROL, 0, &attrs, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
		if err == windows.ERROR_FILE_EXISTS || err == windows.ERROR_ALREADY_EXISTS {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("create private credential file: %w", err)
		}
		// Some filesystems do not persist Windows ACLs. Check the actual handle
		// before writing any credential bytes; fail closed if protection is absent.
		actual, err := windows.GetSecurityInfo(h, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		if err == nil {
			err = checkCredentialDACL(actual, sid)
		}
		if err != nil {
			_ = windows.CloseHandle(h)
			_ = os.Remove(name)
			return nil, fmt.Errorf("verify private credential file: %w", err)
		}
		f := os.NewFile(uintptr(h), name)
		if f == nil {
			_ = windows.CloseHandle(h)
			_ = os.Remove(name)
			return nil, fmt.Errorf("open private credential file")
		}
		return f, nil
	}
	return nil, fmt.Errorf("could not allocate a unique private credential file")
}

// Verify the effective stored descriptor (including its inheritance protection).
func checkCredentialDACL(sd *windows.SECURITY_DESCRIPTOR, ownerSID string) error {
	control, _, err := sd.Control()
	if err != nil || control&windows.SE_DACL_PROTECTED == 0 {
		return fmt.Errorf("credential DACL is not protected from inheritance")
	}
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		return fmt.Errorf("credential DACL missing")
	}
	want := map[string]bool{ownerSID: true, "S-1-5-18": true}
	if int(acl.AceCount) != len(want) {
		return fmt.Errorf("unexpected credential ACE count")
	}
	const required = windows.FILE_GENERIC_READ | windows.FILE_GENERIC_WRITE | windows.DELETE | windows.WRITE_DAC
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, i, &ace); err != nil {
			return err
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Header.AceFlags != 0 {
			return fmt.Errorf("unexpected or inherited credential ACE")
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)).String()
		if !want[sid] || ace.Mask&required != required {
			return fmt.Errorf("unexpected credential access rights")
		}
		delete(want, sid)
	}
	if len(want) != 0 {
		return fmt.Errorf("missing credential access rights")
	}
	return nil
}
