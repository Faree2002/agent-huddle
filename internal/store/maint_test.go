package store

import (
	"os"
	"testing"
)

// Doctor: QuickCheck reports "ok" on a healthy database opened read-only, without writing it.
func TestQuickCheckReadOnly(t *testing.T) {
	p := newStoreWithData(t)
	before, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	s, err := OpenReadOnly(p)
	if err != nil {
		t.Fatal(err)
	}
	got, err := s.QuickCheck()
	s.Close()
	if err != nil || got != "ok" {
		t.Fatalf("QuickCheck = %q, %v; want ok", got, err)
	}
	after, _ := os.ReadFile(p)
	if string(before) != string(after) {
		t.Error("QuickCheck must not modify the database")
	}
}
