//go:build !windows

package tenant

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSafeJoinDefeatsMultiHopDanglingSymlinkParentSymlinkAndNulByte(t *testing.T) {
	t.Parallel()

	base := t.TempDir()
	outside := t.TempDir()

	// 1. Multi-hop dangling symlink: base/hop1 -> hop2, base/hop2 -> outside/pwn
	if err := os.Symlink(filepath.Join(outside, "pwn"), filepath.Join(base, "hop2")); err != nil {
		t.Fatalf("symlink hop2: %v", err)
	}
	if err := os.Symlink("hop2", filepath.Join(base, "hop1")); err != nil {
		t.Fatalf("symlink hop1: %v", err)
	}
	if _, err := SafeJoin(base, "hop1"); !errors.Is(err, ErrPathEscape) {
		t.Fatalf("multi-hop dangling symlink err = %v, want ErrPathEscape", err)
	}
	if _, err := SafeJoin(base, "hop1", "child"); !errors.Is(err, ErrPathEscape) {
		t.Fatalf("multi-hop dangling symlink child err = %v, want ErrPathEscape", err)
	}

	// 2. Relative dangling symlink via in-base parent symlink:
	//    base/a/b/root -> ../.. (resolves to base), base/escape -> ../pwn
	if err := os.MkdirAll(filepath.Join(base, "a", "b"), 0o750); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if err := os.Symlink("../..", filepath.Join(base, "a", "b", "root")); err != nil {
		t.Fatalf("symlink root: %v", err)
	}
	if err := os.Symlink("../pwn", filepath.Join(base, "escape")); err != nil {
		t.Fatalf("symlink escape: %v", err)
	}
	if _, err := SafeJoin(base, "a", "b", "root", "escape"); !errors.Is(err, ErrPathEscape) {
		t.Fatalf("parent-symlink relative escape err = %v, want ErrPathEscape", err)
	}

	// 3. Intermediate dangling symlink ancestor:
	//    base/dang -> outside/nonexistent, base/hop_dang -> dang/pwn
	if err := os.Symlink(filepath.Join(outside, "nonexistent"), filepath.Join(base, "dang")); err != nil {
		t.Fatalf("symlink dang: %v", err)
	}
	if err := os.Symlink("dang/pwn", filepath.Join(base, "hop_dang")); err != nil {
		t.Fatalf("symlink hop_dang: %v", err)
	}
	if _, err := SafeJoin(base, "hop_dang"); !errors.Is(err, ErrPathEscape) {
		t.Fatalf("intermediate dangling symlink err = %v, want ErrPathEscape", err)
	}

	// 4. Symlink loop rejected.
	if err := os.Symlink("loop", filepath.Join(base, "loop")); err != nil {
		t.Fatalf("symlink loop: %v", err)
	}
	if _, err := SafeJoin(base, "loop"); !errors.Is(err, ErrPathEscape) {
		t.Fatalf("symlink loop err = %v, want ErrPathEscape", err)
	}

	// 4. NUL byte rejected.
	if _, err := SafeJoin(base, "file\x00.txt"); !errors.Is(err, ErrPathEscape) {
		t.Fatalf("NUL byte err = %v, want ErrPathEscape", err)
	}

	// 5. Reserved sentinel slug "superagent" rejected and >64 char company ID rejected.
	if _, err := ValidateOrgSlug("superagent"); err == nil {
		t.Fatalf("expected reserved slug superagent rejected")
	}
	if err := ValidateCompanyID(strings.Repeat("a", 65)); !errors.Is(err, ErrInvalidCompany) {
		t.Fatalf("65-char company ID err = %v, want ErrInvalidCompany", err)
	}
	if err := ValidateCompanyID(strings.Repeat("a", 64)); err != nil {
		t.Fatalf("64-char company ID err = %v, want nil", err)
	}
}
