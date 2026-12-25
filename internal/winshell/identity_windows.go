package winshell

import (
	"os"
	"path/filepath"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// Only a confirmed low or untrusted process token warrants a UI warning.
// A file's label alone cannot establish the running process's integrity.
func LowIntegrity() bool {
	return tokenIntegrity(windows.GetCurrentProcessToken()) == "low"
}

func integrityName(rid uint32) string {
	// Use ranges so medium-plus and UIAccess tokens stay in the medium band.
	switch {
	case rid < 0x2000:
		return "low"
	case rid < 0x3000:
		return "medium"
	case rid < 0x4000:
		return "high"
	default:
		return "system"
	}
}

func tokenIntegrity(token windows.Token) string {
	// TOKEN_MANDATORY_LABEL and its inline SID (SECURITY_MAX_SID_SIZE).
	var info struct {
		label windows.SIDAndAttributes
		sid   [68]byte
	}
	var n uint32
	err := windows.GetTokenInformation(token, windows.TokenIntegrityLevel,
		(*byte)(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)), &n)
	if err != nil {
		return "unknown"
	}
	return labelIntegrity(info.label.Sid)
}

func labelIntegrity(sid *windows.SID) string {
	if sid == nil || !sid.IsValid() || sid.IdentifierAuthority() != windows.SECURITY_MANDATORY_LABEL_AUTHORITY || sid.SubAuthorityCount() == 0 {
		return "unknown"
	}
	return integrityName(sid.SubAuthority(uint32(sid.SubAuthorityCount()) - 1))
}

func fileLabel(path string) string {
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.LABEL_SECURITY_INFORMATION)
	if err != nil {
		return "unknown"
	}
	return descriptorLabel(sd)
}

func descriptorLabel(sd *windows.SECURITY_DESCRIPTOR) string {
	if sd == nil {
		return "unlabeled"
	}
	acl, _, err := sd.SACL()
	if err == windows.ERROR_OBJECT_NOT_FOUND || (err == nil && acl == nil) {
		return "unlabeled"
	}
	if err != nil {
		return "unknown"
	}
	const mandatoryLabelACE = 0x11
	for i := uint32(0); i < uint32(acl.AceCount); i++ {
		// SYSTEM_MANDATORY_LABEL_ACE shares this header, mask and SID layout.
		var ace *windows.ACCESS_ALLOWED_ACE
		if windows.GetAce(acl, i, &ace) != nil {
			return "unknown"
		}
		if ace.Header.AceType == mandatoryLabelACE && ace.Header.AceFlags&windows.INHERIT_ONLY_ACE == 0 {
			return labelIntegrity((*windows.SID)(unsafe.Pointer(&ace.SidStart)))
		}
	}
	return "unlabeled"
}

func tokenFlag(token windows.Token, class uint32) any {
	var value, n uint32
	err := windows.GetTokenInformation(token, class, (*byte)(unsafe.Pointer(&value)), 4, &n)
	if err != nil || (n != 1 && n != 4) {
		return nil
	}
	return value != 0
}

func desktopShellToken(hwnd windows.HWND) (windows.Token, error) {
	var pid uint32
	if _, err := windows.GetWindowThreadProcessId(hwnd, &pid); err != nil {
		return 0, err
	}
	proc, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0, err
	}
	defer windows.CloseHandle(proc)
	var token windows.Token
	err = windows.OpenProcessToken(proc, windows.TOKEN_QUERY, &token)
	return token, err
}

func DesktopIdentity() map[string]any {
	// Only request permission to set a value on the existing key. Never
	// create the key, enumerate entries, or write a probe value.
	key, runErr := registry.OpenKey(registry.CURRENT_USER, runKey, registry.SET_VALUE)
	if runErr == nil {
		key.Close()
	}
	const tokenIsAppContainer = 29 // TOKEN_INFORMATION_CLASS, absent in x/sys.
	current := windows.GetCurrentProcessToken()
	hwnd := windows.GetShellWindow()
	report := map[string]any{
		"integrity":          tokenIntegrity(current),
		"exe_label":          "unknown",
		"dir_label":          "unknown",
		"restricted":         nil,
		"filtered":           tokenFlag(current, windows.TokenHasRestrictions),
		"app_container":      tokenFlag(current, tokenIsAppContainer),
		"hkcu_run_set_value": accessStatus(runErr),
		"shell_present":      hwnd != 0,
		"shell_token":        "absent",
		"shell_integrity":    "unknown",
		"same_user":          nil,
	}
	if exe, err := os.Executable(); err == nil {
		report["exe_label"] = fileLabel(exe)
		report["dir_label"] = fileLabel(filepath.Dir(exe))
	}
	if restricted, err := current.IsRestricted(); err == nil {
		report["restricted"] = restricted
	}
	if hwnd == 0 {
		return report
	}
	shell, err := desktopShellToken(hwnd)
	report["shell_token"] = accessStatus(err)
	if err != nil {
		return report
	}
	defer shell.Close()
	report["shell_integrity"] = tokenIntegrity(shell)
	me, meErr := current.GetTokenUser()
	owner, ownerErr := shell.GetTokenUser()
	if meErr == nil && ownerErr == nil {
		report["same_user"] = me.User.Sid.Equals(owner.User.Sid)
	}
	return report
}
