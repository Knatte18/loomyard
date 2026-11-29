//go:build windows

// owneronly_windows_test.go checks the owner-only DACL that hardenFile installs on Windows.
// Mode bits cannot show the hardening there, so the check reads the file's security descriptor directly.

package boardserve

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestHardenFileGrantsOnlyTheOwner checks that the hardened file's DACL holds one entry, for the file's owner.
func TestHardenFileGrantsOnlyTheOwner(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	path := filepath.Join(t.TempDir(), stateFileName)
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
	if err := hardenFile(path); err != nil {
		t.Fatalf("hardenFile(%s): %v", path, err)
	}

	descriptor, err := windows.GetNamedSecurityInfo(
		path,
		windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.OWNER_SECURITY_INFORMATION,
	)
	if err != nil {
		t.Fatalf("GetNamedSecurityInfo(%s): %v", path, err)
	}
	dacl, _, err := descriptor.DACL()
	if err != nil {
		t.Fatalf("descriptor.DACL(): %v", err)
	}
	owner, _, err := descriptor.Owner()
	if err != nil {
		t.Fatalf("descriptor.Owner(): %v", err)
	}
	if dacl.AceCount != 1 {
		t.Fatalf("DACL has %d ACEs; want exactly 1, the owner's", dacl.AceCount)
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(dacl, 0, &ace); err != nil {
		t.Fatalf("GetAce(dacl, 0): %v", err)
	}
	// The ACE's SID is stored inline immediately after its fixed fields.
	aceSid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
	if !owner.Equals(aceSid) {
		t.Errorf("the DACL's sole ACE grants access to a SID other than the file's owner")
	}
}
