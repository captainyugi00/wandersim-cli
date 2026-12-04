//go:build windows

package keystore

import (
	"fmt"
	"os"

	"golang.org/x/sys/windows"
)

// ownerOnly is an SDDL access list that grants the named SID full
// control and inherits nothing from the parent directory.
const ownerOnly = "D:P(A;;FA;;;%s)"

// restrict replaces path's access list with one that lets only the
// current user in. Mode bits mean little on Windows, so this is what
// keeps other accounts out.
func restrict(_ *os.File, path string) error {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return err
	}
	sd, err := windows.SecurityDescriptorFromString(fmt.Sprintf(ownerOnly, user.User.Sid.String()))
	if err != nil {
		return err
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		return err
	}
	return windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
}
