package agent

import (
	"os"
	"unsafe"

	"golang.org/x/sys/unix"
)

// unlockEntry clears what a run can put on name, in dir, to stop its removal:
// the file flags (immutable) and then the ACL. It follows no link and needs no
// permission on the entry itself, which may be 0000.
func unlockEntry(dir *os.File, name string) {
	path, err := unix.BytePtrFromString(name)
	if err != nil {
		return
	}
	set := func(attr uint32, value []uint32) {
		list := unix.Attrlist{Bitmapcount: unix.ATTR_BIT_MAP_COUNT, Commonattr: attr}
		unix.Syscall6(unix.SYS_SETATTRLISTAT, dir.Fd(), uintptr(unsafe.Pointer(path)), uintptr(unsafe.Pointer(&list)),
			uintptr(unsafe.Pointer(&value[0])), uintptr(len(value)*4), unix.FSOPT_NOFOLLOW)
	}
	set(unix.ATTR_CMN_FLAGS, []uint32{0})
	// An attrreference {offset 8, length 44} to a kauth_filesec with no ACL:
	// magic, owner and group ids (unused), entry count KAUTH_FILESEC_NOACL,
	// flags (sys/kauth.h).
	set(unix.ATTR_CMN_EXTENDED_SECURITY, []uint32{8, 44, 0x012cc16d, 0, 0, 0, 0, 0, 0, 0, 0, 0xffffffff, 0})
}
