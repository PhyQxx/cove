package config

import (
	"testing"

	"golang.org/x/sys/windows"
)

// Verify the actual NTFS DACL, not Go's synthetic 0666 mode bits on Windows.
func assertPrivateKeyFile(t *testing.T, path string) {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	ownerSID := user.User.Sid.String()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkCredentialDACL(sd, ownerSID); err != nil {
		t.Fatal(err)
	}
}

func TestCredentialDACLRejectsBroadAccess(t *testing.T) {
	const owner = "S-1-5-21-123-456-789-1001"
	for _, sddl := range []string{
		"D:(A;;FA;;;" + owner + ")(A;;FA;;;SY)",              // not protected against inheritance
		"D:P(A;;FA;;;" + owner + ")(A;;FA;;;SY)(A;;FR;;;WD)", // Everyone can read
		"D:P(A;;FA;;;" + owner + ")(A;;FR;;;SY)",             // insufficient SYSTEM access
		"D:P(A;;FA;;;WD)",                                    // Everyone rather than the owner
	} {
		sd, err := windows.SecurityDescriptorFromString(sddl)
		if err != nil {
			t.Fatal(err)
		}
		if err := checkCredentialDACL(sd, owner); err == nil {
			t.Fatalf("accepted unsafe security descriptor %s", sddl)
		}
	}
}
