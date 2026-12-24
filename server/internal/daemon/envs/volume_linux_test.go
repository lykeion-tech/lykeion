package envs

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestOnlyTheWritableMountIsFakeroot(t *testing.T) {
	dir := t.TempDir()
	log := filepath.Join(dir, "args")
	bin := filepath.Join(dir, "fuse2fs")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\necho \"$@\" >> "+log+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	v := fuse2fs{fuse2fs: bin}
	for _, readOnly := range []bool{false, true} {
		if err := v.attach(context.Background(), "image", "dir", readOnly); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(log)
	if want := "image dir -o rw,fakeroot,nosuid,nodev\nimage dir -o ro,nosuid,nodev\n"; err != nil || string(got) != want {
		t.Fatalf("%q %v", got, err)
	}
}
