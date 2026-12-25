package winshell

import (
	"regexp"
	"testing"

	"golang.org/x/sys/windows"
)

func TestIntegrityBands(t *testing.T) {
	for rid, want := range map[uint32]string{
		0: "low", 0x1000: "low", 0x2000: "medium", 0x2010: "medium",
		0x2100: "medium", 0x3000: "high", 0x4000: "system",
	} {
		if got := integrityName(rid); got != want {
			t.Errorf("integrity %#x: %q, want %q", rid, got, want)
		}
	}
}

func TestFileIntegrityLabels(t *testing.T) {
	// Synthetic descriptors only. Do not change ACLs or labels on disk.
	for sddl, want := range map[string]string{
		"O:BAG:BU":        "unlabeled",
		"S:(ML;;NW;;;LW)": "low",
		"S:(ML;;NW;;;ME)": "medium",
		"S:(ML;;NW;;;HI)": "high",
	} {
		sd, err := windows.SecurityDescriptorFromString(sddl)
		if err != nil {
			t.Fatal(err)
		}
		if got := descriptorLabel(sd); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}

func TestDesktopIdentityPrivacy(t *testing.T) {
	report := DesktopIdentity()
	t.Logf("identity=%v", report)
	if report["integrity"] == "unknown" || len(report) != 11 || LowIntegrity() != (report["integrity"] == "low") {
		t.Fatal("incomplete desktop identity report")
	}
	status := regexp.MustCompile(`^(ok|absent|unknown|win32_[0-9]+)$`)
	for key, value := range report {
		switch key {
		case "integrity", "shell_integrity", "exe_label", "dir_label":
			switch value {
			case "low", "medium", "high", "system", "unknown", "unlabeled":
			default:
				t.Fatal("unexpected integrity label")
			}
		case "shell_token", "hkcu_run_set_value":
			if s, ok := value.(string); !ok || !status.MatchString(s) {
				t.Fatal("unexpected access status")
			}
		case "filtered", "restricted", "app_container", "shell_present", "same_user":
			if _, ok := value.(bool); !ok && value != nil {
				t.Fatal("unexpected non-boolean field")
			}
		default:
			t.Fatal("unreviewed identity field")
		}
	}
}
