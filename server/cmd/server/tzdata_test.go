package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Set in the child test process that runs with no system time zone database,
// as in the Alpine server image.
const noZoneinfoChild = "LYKEION_TEST_NO_ZONEINFO"

var ianaZones = []string{
	"Europe/Rome", "Europe/Copenhagen", "Europe/Berlin", "Europe/London",
	"America/New_York", "Asia/Tokyo", "Etc/UTC",
}

// TestServerLoadsIANATimeZonesWithoutSystemZoneinfo checks that the server
// carries the IANA time zone database itself. Without it, PATCH /api/me rejects
// every zone except UTC with "unknown timezone" on an image without tzdata.
func TestServerLoadsIANATimeZonesWithoutSystemZoneinfo(t *testing.T) {
	if os.Getenv(noZoneinfoChild) == "1" {
		for _, zone := range ianaZones {
			if _, err := time.LoadLocation(zone); err != nil {
				t.Errorf("LoadLocation(%q) without system zoneinfo: %v", zone, err)
			}
		}
		if _, err := time.LoadLocation("Mars/Olympus"); err == nil {
			t.Error("LoadLocation accepted an unknown zone")
		}
		return
	}
	if runtime.GOOS != "linux" {
		t.Skip("hiding the system time zone database uses bubblewrap on Linux")
	}
	bwrap, err := exec.LookPath("bwrap")
	if err != nil {
		t.Skip("bubblewrap is not installed")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"--ro-bind", "/", "/", "--dev", "/dev"}
	for _, dir := range []string{"/usr/share/zoneinfo", "/usr/share/lib/zoneinfo", "/usr/lib/locale/TZ", "/etc/zoneinfo", filepath.Join(runtime.GOROOT(), "lib", "time")} {
		if _, err := os.Stat(dir); err == nil {
			args = append(args, "--tmpfs", dir)
		}
	}
	args = append(args, "--", exe, "-test.run=^TestServerLoadsIANATimeZonesWithoutSystemZoneinfo$", "-test.v")
	cmd := exec.Command(bwrap, args...)
	cmd.Env = append(os.Environ(), noZoneinfoChild+"=1", "ZONEINFO="+filepath.Join(t.TempDir(), "missing"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		if strings.Contains(string(out), "No tests to run") {
			t.Fatalf("child ran no test:\n%s", out)
		}
		if strings.Contains(string(out), "--- FAIL") {
			t.Fatalf("IANA zones did not load without system zoneinfo:\n%s", out)
		}
		t.Skipf("bubblewrap could not hide the system time zone database: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "--- PASS") {
		t.Fatalf("child did not report a pass:\n%s", out)
	}
}
