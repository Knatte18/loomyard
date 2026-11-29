// owneronly_windows_test.go pins hardenFile's owner-only DACL on Windows.
// The mode bits cannot give that restriction there.

package boardserve

import (
	"os"
	"path/filepath"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestHardenFileGrantsOnlyTheOwner checks a hardened file's DACL holds one entry, which grants the current user.
func TestHardenFileGrantsOnlyTheOwner(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	path := filepath.Join(t.TempDir(), "state.json")
	if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatalf("write the file: %v", err)
	}
	if err := hardenFile(path); err != nil {
		t.Fatalf("hardenFile: %v", err)
	}

	security, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatalf("read the file's security: %v", err)
	}
	dacl, _, err := security.DACL()
	if err != nil {
		t.Fatalf("read the file's DACL: %v", err)
	}
	if dacl.AceCount != 1 {
		t.Fatalf("the DACL holds %d entries; want 1", dacl.AceCount)
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if err := windows.GetAce(dacl, 0, &ace); err != nil {
		t.Fatalf("read the DACL's entry: %v", err)
	}
	tokenUser, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatalf("GetTokenUser: %v", err)
	}
	granted := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
	if !granted.Equals(tokenUser.User.Sid) {
		t.Errorf("the DACL's entry grants %s; want the current user %s", granted.String(), tokenUser.User.Sid.String())
	}
}
