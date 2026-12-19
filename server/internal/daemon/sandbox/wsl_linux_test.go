//go:build linux

package sandbox

import (
	"errors"
	"os"
	"strings"
	"testing"
)

const offConf = "[interop]\nenabled=false\n[automount]\nenabled = False # no drives\n"

const wslRelease = "5.15.167.4-microsoft-standard-WSL2"

func TestInWSLDetectsMicrosoftKernel(t *testing.T) {
	if !inWSL(wslRelease) || inWSL("6.8.0-49-generic") {
		t.Fatal("wrong detection")
	}
}

func TestCheckWSLTrustsConfNotBinfmt(t *testing.T) {
	// The real mounts of a set-up Lykeion distro: WSLg tmpfs and overlays, no drives.
	mounts := "none /mnt/wsl tmpfs rw 0 0\nnone /mnt/wslg tmpfs rw 0 0\n/dev/sdd /mnt/wslg/distro ext4 ro 0 0\nnone /mnt/wslg/doc overlay rw 0 0\n"
	if err := checkWSL(wslRelease, mounts, offConf); err != nil {
		t.Fatalf("set-up distro: %v", err)
	}
	if err := checkWSL("6.8.0-generic", "C:\\134 /mnt/c 9p rw 0 0", ""); err != nil {
		t.Fatalf("not WSL: %v", err)
	}
}

func TestCheckWSLAutomount(t *testing.T) {
	if err := checkWSL(wslRelease, "C:\\134 /mnt/c 9p rw,dirsync 0 0\n", offConf); !errors.Is(err, ErrWSLAutomount) {
		t.Fatalf("9p: %v", err)
	}
	if err := checkWSL(wslRelease, "drvfs /mnt/d drvfs rw 0 0\n", offConf); !errors.Is(err, ErrWSLAutomount) {
		t.Fatalf("drvfs: %v", err)
	}
	if err := checkWSL(wslRelease, "drivers /usr/lib/wsl/drivers 9p ro 0 0\n/dev/sdc / ext4 rw 0 0\n", offConf); err != nil {
		t.Fatalf("drivers: %v", err)
	}
}

func TestCheckWSLConf(t *testing.T) {
	for _, tt := range []struct {
		name, conf string
		want       error
	}{
		{"missing", "", ErrWSLInterop},
		{"no interop section", "[automount]\nenabled=false\n", ErrWSLInterop},
		{"interop true", "[interop]\nenabled=true\n[automount]\nenabled=false\n", ErrWSLInterop},
		{"automount missing", "[interop]\nenabled=false\n", ErrWSLAutomount},
		{"automount true", "[interop]\nenabled=false\n[automount]\nenabled=true\n", ErrWSLAutomount},
		{"wrong section", "[user]\nenabled=false\n[interop]\n[automount]\n", ErrWSLInterop},
		{"commented out", "[interop]\n# enabled=false\n[automount]\nenabled=false\n", ErrWSLInterop},
		{"spacing and case", "  [Interop]  \n Enabled = FALSE \n[AUTOMOUNT]\n\tenabled=false\n", nil},
	} {
		if err := checkWSL(wslRelease, "", tt.conf); !errors.Is(err, tt.want) || (tt.want == nil) != (err == nil) {
			t.Errorf("%s: got %v want %v", tt.name, err, tt.want)
		}
	}
}

// The release comes from uname(2), so a host that hides /proc/sys is not refused.
func TestKernelReleaseFromUname(t *testing.T) {
	rel := kernelRelease()
	if rel == "" {
		t.Fatal("empty kernel release")
	}
	if b, err := os.ReadFile("/proc/sys/kernel/osrelease"); err == nil && strings.TrimSpace(string(b)) != rel {
		t.Fatalf("uname %q, osrelease %q", rel, b)
	}
}
