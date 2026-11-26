package model

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
)

func TestTeamPathsNormalizeAncestorsAndWithin(t *testing.T) {
	t.Parallel()

	validCases := []struct {
		raw  string
		want string
	}{
		{raw: " /研发//平台部/ ", want: "研发/平台部"},
		{raw: "engineering", want: "engineering"},
		{raw: "a/b/c/d/e/f/g/h", want: "a/b/c/d/e/f/g/h"}, // exact MaxTeamDepth (8)
		{raw: strings.Repeat("研", MaxTeamSegmentLen), want: strings.Repeat("研", MaxTeamSegmentLen)},
	}
	for _, tc := range validCases {
		got, err := NormalizeTeamPath(tc.raw)
		if err != nil {
			t.Fatalf("NormalizeTeamPath(%q) unexpected error = %v", tc.raw, err)
		}
		if got != tc.want {
			t.Fatalf("NormalizeTeamPath(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}

	invalidCases := []struct {
		name string
		raw  string
	}{
		{name: "empty", raw: ""},
		{name: "blank", raw: "   \t  "},
		{name: "slashes_only", raw: "///"},
		{name: "depth_9", raw: "a/b/c/d/e/f/g/h/i"},
		{name: "segment_65_ascii", raw: strings.Repeat("a", MaxTeamSegmentLen+1)},
		{name: "segment_65_chinese", raw: strings.Repeat("研", MaxTeamSegmentLen+1)},
		{name: "leading_dot", raw: ".secret"},
		{name: "nested_leading_dot", raw: "eng/.hidden"},
		{name: "guillemet", raw: "a›b"},
		{name: "backslash", raw: `a\b`},
		{name: "null_byte", raw: "a\x00b"},
		{name: "newline", raw: "a\nb"},
		{name: "del_char", raw: "a\x7fb"},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := NormalizeTeamPath(tc.raw)
			if apperror.CodeOf(err) != apperror.CodeInvalidArgument {
				t.Fatalf("NormalizeTeamPath(%q) code = %q (err=%v), want %q",
					tc.raw, apperror.CodeOf(err), err, apperror.CodeInvalidArgument)
			}
		})
	}

	// TeamAncestors
	if got := TeamAncestors("a/b/c"); !slices.Equal(got, []string{"a/b/c", "a/b", "a"}) {
		t.Fatalf("TeamAncestors(a/b/c) = %v, want [a/b/c a/b a]", got)
	}
	if got := TeamAncestors("root"); !slices.Equal(got, []string{"root"}) {
		t.Fatalf("TeamAncestors(root) = %v, want [root]", got)
	}
	if got := TeamAncestors(""); len(got) != 0 {
		t.Fatalf("TeamAncestors('') = %v, want empty", got)
	}

	// TeamWithin
	if !TeamWithin("a/b", "a") || !TeamWithin("a", "a") || !TeamWithin("a/b/c", "a/b") {
		t.Fatalf("TeamWithin failed for valid descendant/self paths")
	}
	if TeamWithin("ab", "a") || TeamWithin("a", "a/b") {
		t.Fatalf("TeamWithin unexpectedly matched non-descendant prefix")
	}
}

func TestUserIsAdminAndPlatformEnums(t *testing.T) {
	t.Parallel()

	adminUser := User{
		ID:       "u-1",
		Username: "alice",
		Roles:    []string{"USER", "ADMIN"},
		Enabled:  true,
		Source:   UserSourceLocal,
	}
	if !adminUser.IsAdmin() {
		t.Fatalf("expected user with ADMIN role to be admin")
	}

	normalUser := User{
		ID:       "u-2",
		Username: "bob",
		Roles:    []string{"USER"},
		Enabled:  true,
		Source:   UserSourceSSO,
	}
	if normalUser.IsAdmin() {
		t.Fatalf("expected user without ADMIN role not to be admin")
	}
	if (User{}).IsAdmin() {
		t.Fatalf("expected zero User not to be admin")
	}

	// Verify enum values match PG17 DDL string contracts verbatim
	if UserSourceLocal != "LOCAL" || UserSourcePhone != "PHONE" || UserSourceSSO != "SSO" || UserSourceWeChat != "WECHAT" {
		t.Fatalf("unexpected UserSource constants")
	}
	if NoticeKindConfirm != "CONFIRM" || NoticeKindAction != "ACTION" || NoticeKindDone != "DONE" || NoticeKindNotice != "NOTICE" || NoticeKindTrack != "TRACK" {
		t.Fatalf("unexpected NoticeKind constants")
	}
	if NoticeStateOpen != "OPEN" || NoticeStateDone != "DONE" || NoticeStateIgnored != "IGNORED" {
		t.Fatalf("unexpected NoticeState constants")
	}

	maxUsers := 50
	monthly := int64(1_000_000)
	now := time.Now().UTC()
	co := Company{
		ID:            "acme",
		Name:          "Acme Corp",
		Enabled:       true,
		MaxUsers:      &maxUsers,
		MonthlyTokens: &monthly,
		CreatedAt:     now,
		UpdatedAt:     now,
	}
	q := QuotaOverrides{MaxUsers: co.MaxUsers, MonthlyTokens: co.MonthlyTokens}
	sess := UserSession{
		ID:         strings.Repeat("a", 64),
		CompanyID:  co.ID,
		UserID:     adminUser.ID,
		PasswordOK: true,
		ExpiresAt:  now.Add(time.Hour),
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	notice := Notice{
		ID:        "n-1",
		Owner:     adminUser.ID,
		Kind:      NoticeKindConfirm,
		State:     NoticeStateOpen,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if *q.MaxUsers != 50 || sess.CompanyID != "acme" || notice.Kind != NoticeKindConfirm {
		t.Fatalf("unexpected platform entity initialization")
	}
}
