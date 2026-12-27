// namespace_linux_test.go pins which mounts of a mount table the runner's mount steps remount read-only.

package farmserve

import (
	"slices"
	"testing"

	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// The lines of the tables below are cut from /proc/mounts, as recorded on 2026-12-01 under Linux 7.0.0-31-generic.
// The lines of the "ACoveringMountHidesAnEarlierOne" and "AMountPointWithAnEscapedSpace" rows are edited:
// a later mount at /boot, and a mount point written with \040.
const (
	rootLine     = "/dev/nvme0n1p2 / ext4 rw,relatime 0 0\n"
	efiLine      = "/dev/nvme0n1p1 /boot/efi vfat rw,relatime,fmask=0022,dmask=0022,codepage=437,iocharset=iso8859-1,shortname=mixed,errors=remount-ro 0 0\n"
	readOnlyLine = "/dev/loop1 /snap/bare/5 squashfs ro,nodev,relatime,errors=continue,threads=single 0 0\n"
	tmpLine      = "tmpfs /tmp tmpfs rw,noatime,inode64 0 0\n"
	binfmtLine   = "systemd-1 /proc/sys/fs/binfmt_misc autofs rw,relatime,fd=36,pgrp=1,timeout=0,minproto=5,maxproto=5,direct,pipe_ino=9444 0 0\n"
	portalLine   = "portal /run/user/1000/doc fuse.portal rw,nosuid,nodev,relatime,user_id=1000,group_id=1000 0 0\n"
)

func TestReadOnlyRemounts(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		table string
		steps MountSteps
		want  []string
	}{
		{"ADiskMountIsRemounted", rootLine + efiLine, MountSteps{}, []string{"/boot/efi"}},
		{"TheRootIsLeftToItsOwnRemount", rootLine, MountSteps{}, nil},
		{"AMountThatIsAlreadyReadOnlyIsLeftAlone", rootLine + readOnlyLine, MountSteps{}, nil},
		{"AMountBelowAMaskIsLeftAlone", rootLine + portalLine, MountSteps{Masks: []string{"/run"}}, nil},
		{"AMountBelowProcIsLeftAlone", rootLine + binfmtLine, MountSteps{ReadOnly: []string{"/proc/sys/fs/binfmt_misc"}}, nil},
		{
			"ACoveringMountHidesAnEarlierOne",
			rootLine + efiLine + "/dev/nvme0n1p4 /boot ext4 rw,relatime 0 0\n", MountSteps{}, []string{"/boot"},
		},
		{"AMemoryMountTheStepsDoNotNameIsLeftWritable", rootLine + tmpLine, MountSteps{}, nil},
		{"AMemoryMountTheStepsNameIsRemounted", rootLine + tmpLine, MountSteps{ReadOnly: []string{"/tmp"}}, []string{"/tmp"}},
		{"AnOwnedCopyIsRemounted", rootLine + tmpLine, MountSteps{OwnedCopies: []string{"/tmp"}}, []string{"/tmp"}},
		{
			"ADiskDirectoryBoundInTheViewStaysWritable",
			rootLine + "/dev/nvme0n1p2 /srv/lf/gocache ext4 rw,relatime 0 0\n",
			MountSteps{View: RunView{Root: "/srv/lf", Binds: []ViewBind{{Name: "gocache"}}}}, nil,
		},
		{
			"ADiskDirectoryTheStepsKeepWritableIsLeftAloneBelowOneRemounted",
			rootLine + "/dev/nvme0n1p2 /srv/lf/run ext4 rw,relatime 0 0\n/dev/nvme0n1p2 /srv/lf/run/tmp/marks ext4 rw,relatime 0 0\n",
			MountSteps{ReadOnly: []string{"/srv/lf/run"}, Writable: []string{"/srv/lf/run/tmp/marks"}}, []string{"/srv/lf/run"},
		},
		{
			"AMountPointWithAnEscapedSpace",
			rootLine + "/dev/sdb1 /mnt/my\\040disk ext4 rw,relatime 0 0\n", MountSteps{}, []string{"/mnt/my disk"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, entry := range readOnlyRemounts(parseMountTable(tt.table), tt.steps) {
				got = append(got, entry.Target)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("readOnlyRemounts(%q) = %q; want %q", tt.table, got, tt.want)
			}
		})
	}
}
