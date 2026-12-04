package tenant

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const maxSymlinkHops = 40

var safeCompanyRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// ValidateCompanyID checks that id conforms to ^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$
// (matching PG17 company_id VARCHAR(64)) and contains no ".." path traversal segments.
func ValidateCompanyID(id string) error {
	if id == "" || strings.Contains(id, "..") || !safeCompanyRe.MatchString(id) {
		return fmt.Errorf("%w: %q", ErrInvalidCompany, id)
	}
	return nil
}

// Path resolves the tenant-isolated subdirectory under root using the tenant
// attached to ctx. It fails closed with ErrMissingTenant if ctx has no tenant.
func Path(ctx context.Context, root string) (string, error) {
	companyID, err := Require(ctx)
	if err != nil {
		return "", err
	}
	return PathFor(root, companyID)
}

// PathFor resolves the tenant-isolated subdirectory root/<companyID> after
// validating companyID and ensuring the path cannot escape root.
func PathFor(root, companyID string) (string, error) {
	if err := ValidateCompanyID(companyID); err != nil {
		return "", err
	}
	return SafeJoin(root, companyID)
}

// SafeJoin safely joins relParts beneath baseDir, rejecting NUL bytes, absolute
// or drive-qualified relative segments, lexical ".." escapes, and on-disk
// single- or multi-hop symlink escapes (including dangling symlinks).
func SafeJoin(baseDir string, relParts ...string) (string, error) {
	if strings.TrimSpace(baseDir) == "" || strings.ContainsRune(baseDir, '\x00') {
		return "", fmt.Errorf("%w: invalid base dir", ErrPathEscape)
	}
	for _, part := range relParts {
		if strings.ContainsRune(part, '\x00') {
			return "", fmt.Errorf("%w: NUL byte in path segment", ErrPathEscape)
		}
		if filepath.IsAbs(part) || strings.HasPrefix(part, "/") || strings.HasPrefix(part, `\`) || filepath.VolumeName(part) != "" {
			return "", fmt.Errorf("%w: absolute segment %q", ErrPathEscape, part)
		}
	}

	absBase, err := filepath.Abs(filepath.Clean(baseDir))
	if err != nil {
		return "", fmt.Errorf("%w: invalid base dir: %v", ErrPathEscape, err)
	}
	parts := make([]string, 0, len(relParts)+1)
	parts = append(parts, absBase)
	parts = append(parts, relParts...)
	target := filepath.Clean(filepath.Join(parts...))

	if !isWithinBase(absBase, target) {
		return "", fmt.Errorf("%w: %q escapes %q", ErrPathEscape, target, absBase)
	}

	// Verify real filesystem paths when baseDir exists to defeat symlink escapes,
	// checking the nearest existing ancestor when the leaf has not been created yet.
	realBase, err := filepath.EvalSymlinks(absBase)
	if err == nil {
		if err := verifyNoSymlinkEscape(absBase, realBase, target); err != nil {
			return "", err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", fmt.Errorf("%w: cannot resolve base dir %q: %v", ErrPathEscape, absBase, err)
	}
	return target, nil
}

func isWithinBase(base, candidate string) bool {
	rel, err := filepath.Rel(base, candidate)
	if err != nil {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return false
	}
	return true
}

func verifyNoSymlinkEscape(absBase, realBase, target string) error {
	cur := target
	for {
		info, lerr := os.Lstat(cur)
		if lerr == nil {
			realCur, err := filepath.EvalSymlinks(cur)
			if err == nil {
				if !isWithinBase(realBase, realCur) {
					return fmt.Errorf("%w: symlink %q escapes %q", ErrPathEscape, realCur, realBase)
				}
				return nil
			}
			// Handle dangling or looped symlinks iteratively using the symlink-resolved
			// parent directory so multi-hop and parent-symlink escapes cannot bypass containment.
			if info.Mode()&os.ModeSymlink != 0 {
				return verifyDanglingSymlinkChain(realBase, cur, maxSymlinkHops)
			}
			return fmt.Errorf("%w: cannot resolve %q: %v", ErrPathEscape, cur, err)
		}
		if !errors.Is(lerr, os.ErrNotExist) {
			return fmt.Errorf("%w: stat %q failed: %v", ErrPathEscape, cur, lerr)
		}
		if cur == absBase {
			return nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return nil
		}
		cur = parent
	}
}

func verifyDanglingSymlinkChain(realBase, start string, remaining int) error {
	cur := start
	for hop := 0; hop < remaining; hop++ {
		parentReal, err := filepath.EvalSymlinks(filepath.Dir(cur))
		if err != nil || !isWithinBase(realBase, parentReal) {
			return fmt.Errorf("%w: symlink parent %q escapes %q", ErrPathEscape, cur, realBase)
		}
		linkTarget, err := os.Readlink(cur)
		if err != nil {
			return fmt.Errorf("%w: unreadable symlink %q", ErrPathEscape, cur)
		}
		if strings.ContainsRune(linkTarget, '\x00') {
			return fmt.Errorf("%w: NUL byte in symlink %q", ErrPathEscape, cur)
		}
		next := linkTarget
		if !filepath.IsAbs(next) {
			next = filepath.Join(parentReal, next)
		}
		next = filepath.Clean(next)
		if !isWithinBase(realBase, next) {
			return fmt.Errorf("%w: dangling symlink %q escapes %q", ErrPathEscape, next, realBase)
		}
		info, lerr := os.Lstat(next)
		if lerr != nil {
			if errors.Is(lerr, os.ErrNotExist) {
				// Re-verify nearest existing ancestor of next does not itself escape via symlink.
				return verifyExistingAncestorWithin(realBase, filepath.Dir(next), remaining-hop-1)
			}
			return fmt.Errorf("%w: stat symlink target %q: %v", ErrPathEscape, next, lerr)
		}
		if info.Mode()&os.ModeSymlink == 0 {
			realNext, err := filepath.EvalSymlinks(next)
			if err != nil || !isWithinBase(realBase, realNext) {
				return fmt.Errorf("%w: symlink target %q escapes %q", ErrPathEscape, next, realBase)
			}
			return nil
		}
		cur = next
	}
	return fmt.Errorf("%w: symlink loop detected at %q", ErrPathEscape, start)
}

func verifyExistingAncestorWithin(realBase, dir string, remaining int) error {
	cur := dir
	for {
		info, lerr := os.Lstat(cur)
		if lerr == nil {
			realCur, err := filepath.EvalSymlinks(cur)
			if err == nil {
				if !isWithinBase(realBase, realCur) {
					return fmt.Errorf("%w: ancestor %q escapes %q", ErrPathEscape, realCur, realBase)
				}
				return nil
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return verifyDanglingSymlinkChain(realBase, cur, remaining)
			}
			return fmt.Errorf("%w: cannot resolve ancestor %q: %v", ErrPathEscape, cur, err)
		}
		if !errors.Is(lerr, os.ErrNotExist) {
			return fmt.Errorf("%w: stat ancestor %q: %v", ErrPathEscape, cur, lerr)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return fmt.Errorf("%w: ancestor %q escapes %q", ErrPathEscape, cur, realBase)
		}
		cur = parent
	}
}
