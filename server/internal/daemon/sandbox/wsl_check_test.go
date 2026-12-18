package sandbox

import (
	"context"
	"errors"
	"testing"
)

func TestCheckRefusesWhenWSLCheckFails(t *testing.T) {
	old := wslCheck
	wslCheck = func() error { return ErrWSLInterop }
	defer func() { wslCheck = old }()
	if err := Check(context.Background()); !errors.Is(err, ErrWSLInterop) {
		t.Fatalf("Check: %v", err)
	}
	if err := CheckForDesktop(context.Background()); !errors.Is(err, ErrWSLInterop) {
		t.Fatalf("CheckForDesktop: %v", err)
	}
}
