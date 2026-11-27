package model

import (
	"reflect"
	"testing"
	"time"

	"github.com/Karlsk/synapse-os/internal/core/apperror"
	"github.com/shopspring/decimal"
)

func TestTaskModelsAndParseTaskKind(t *testing.T) {
	t.Parallel()

	if ParseTaskKind("CODING") != TaskKindCoding ||
		ParseTaskKind(" complex ") != TaskKindComplex ||
		ParseTaskKind("general") != TaskKindGeneral ||
		ParseTaskKind("unknown") != TaskKindGeneral ||
		ParseTaskKind("") != TaskKindGeneral {
		t.Fatalf("ParseTaskKind mismatch")
	}

	// Verify 8 task states and constants
	if TaskStatusPending != "PENDING" || TaskStatusRunning != "RUNNING" ||
		TaskStatusNeedsConfirmation != "NEEDS_CONFIRMATION" || TaskStatusWaiting != "WAITING" ||
		TaskStatusDone != "DONE" || TaskStatusError != "ERROR" ||
		TaskStatusStopped != "STOPPED" || TaskStatusDeleted != "DELETED" ||
		TaskSourceWebChat != "WEB_CHAT" || TaskSourceTaskForm != "TASK_FORM" ||
		TaskSourceAutomation != "AUTOMATION" || TaskSourceInbox != "INBOX" ||
		TaskPhasePending != "PENDING" || TaskPhaseRunning != "RUNNING" || TaskPhaseDone != "DONE" ||
		AutomationRecurring != "RECURRING" || AutomationOnce != "ONCE" || AutomationAPI != "API" ||
		OverlapSkip != "SKIP" || OverlapParallel != "PARALLEL" {
		t.Fatalf("unexpected task/automation constants")
	}

	// Zero deprecated Tier field on Task and Automation
	for _, ent := range []any{Task{}, Automation{}} {
		rt := reflect.TypeOf(ent)
		if _, found := rt.FieldByName("Tier"); found {
			t.Fatalf("%s MUST NOT contain deprecated Tier field", rt.Name())
		}
	}

	tk := Task{ID: "t-1", Flow: TaskKindCoding, Status: TaskStatusRunning, Spend: decimal.RequireFromString("1.234567")}
	if !tk.Spend.Equal(decimal.RequireFromString("1.234567")) {
		t.Fatalf("Task.Spend precision lost: %s", tk.Spend)
	}
}

func TestAutomationScheduleCronDSTAndLocalTime(t *testing.T) {
	t.Parallel()

	// LoadZone default Asia/Shanghai & invalid error
	defLoc, err := LoadZone("")
	if err != nil || defLoc.String() != "Asia/Shanghai" {
		t.Fatalf("LoadZone('') = (%v, %v), want Asia/Shanghai", defLoc, err)
	}
	if _, err := LoadZone("Mars/Olympus_Mons"); apperror.CodeOf(err) != apperror.CodeInvalidArgument {
		t.Fatalf("LoadZone(invalid) code = %q, want invalid_argument", apperror.CodeOf(err))
	}

	// NormalizeCron accepts 5 fields and collapses spaces; rejects 6 fields or bad syntax
	norm, err := NormalizeCron("  0   9 * * 1-5  ")
	if err != nil || norm != "0 9 * * 1-5" {
		t.Fatalf("NormalizeCron = (%q, %v), want ('0 9 * * 1-5', nil)", norm, err)
	}
	for _, bad := range []string{"", "0 0 9 * * *", "61 9 * * *", "* * *"} {
		if _, err := NormalizeCron(bad); apperror.CodeOf(err) != apperror.CodeInvalidArgument {
			t.Errorf("NormalizeCron(%q) code = %q, want invalid_argument", bad, apperror.CodeOf(err))
		}
	}

	// America/New_York spring-forward DST transition (2026-03-08 02:00 jumps to 03:00; EST -05 -> EDT -04)
	// Daily 09:00 must stay 09:00 local wall clock: 2026-03-07 09:00 EST (14:00Z) -> 2026-03-08 09:00 EDT (13:00Z)
	nyBefore := time.Date(2026, 3, 7, 13, 0, 0, 0, time.UTC) // 08:00 EST
	runs, err := UpcomingCron("0 9 * * *", "America/New_York", nyBefore, 3)
	if err != nil {
		t.Fatalf("UpcomingCron(NY DST) error = %v", err)
	}
	if len(runs) != 3 {
		t.Fatalf("len(runs) = %d, want 3", len(runs))
	}
	want0 := time.Date(2026, 3, 7, 14, 0, 0, 0, time.UTC) // 09:00 EST (-05)
	want1 := time.Date(2026, 3, 8, 13, 0, 0, 0, time.UTC) // 09:00 EDT (-04)
	want2 := time.Date(2026, 3, 9, 13, 0, 0, 0, time.UTC) // 09:00 EDT (-04)
	if !runs[0].Equal(want0) || !runs[1].Equal(want1) || !runs[2].Equal(want2) {
		t.Fatalf("NY DST runs = %v, want [%v %v %v]", runs, want0, want1, want2)
	}
	if !(runs[0].Before(runs[1]) && runs[1].Before(runs[2])) {
		t.Fatalf("UpcomingCron results are not strictly increasing: %v", runs)
	}

	// NextCron in Asia/Shanghai (UTC+8): 09:00 CST = 01:00 UTC
	shAfter := time.Date(2026, 11, 27, 0, 30, 0, 0, time.UTC) // 08:30 CST
	next, err := NextCron("0 9 * * *", "", shAfter)
	if err != nil || next == nil || !next.Equal(time.Date(2026, 11, 27, 1, 0, 0, 0, time.UTC)) {
		t.Fatalf("NextCron(Asia/Shanghai) = (%v, %v), want 2026-11-27T01:00:00Z", next, err)
	}

	// UpcomingCron count <= 0 returns empty slice
	if empty, err := UpcomingCron("0 9 * * *", "", shAfter, 0); err != nil || len(empty) != 0 {
		t.Fatalf("UpcomingCron(count=0) = (%v, %v), want ([], nil)", empty, err)
	}
	if _, err := NextCron("bad", "", shAfter); apperror.CodeOf(err) != apperror.CodeInvalidArgument {
		t.Fatalf("NextCron(bad cron) should fail")
	}
	if _, err := NextCron("0 9 * * *", "Invalid/Zone", shAfter); apperror.CodeOf(err) != apperror.CodeInvalidArgument {
		t.Fatalf("NextCron(bad tz) should fail")
	}
	if _, err := UpcomingCron("bad", "", shAfter, 2); apperror.CodeOf(err) != apperror.CodeInvalidArgument {
		t.Fatalf("UpcomingCron(bad cron) should fail")
	}
	if _, err := UpcomingCron("0 9 * * *", "Invalid/Zone", shAfter, 2); apperror.CodeOf(err) != apperror.CodeInvalidArgument {
		t.Fatalf("UpcomingCron(bad tz) should fail")
	}

	// ParseLocalTime: wall-clock without seconds, with seconds, and RFC3339
	p1, err := ParseLocalTime("2026-11-05T15:00", "Asia/Shanghai")
	if err != nil || !p1.Equal(time.Date(2026, 11, 5, 7, 0, 0, 0, time.UTC)) {
		t.Fatalf("ParseLocalTime(YYYY-MM-DDTHH:MM) = (%v, %v)", p1, err)
	}
	p2, err := ParseLocalTime("2026-11-05T15:00:30", "Asia/Shanghai")
	if err != nil || !p2.Equal(time.Date(2026, 11, 5, 7, 0, 30, 0, time.UTC)) {
		t.Fatalf("ParseLocalTime(with seconds) = (%v, %v)", p2, err)
	}
	p3, err := ParseLocalTime("2026-11-05T15:00:00+08:00", "UTC")
	if err != nil || !p3.Equal(time.Date(2026, 11, 5, 7, 0, 0, 0, time.UTC)) {
		t.Fatalf("ParseLocalTime(RFC3339) = (%v, %v)", p3, err)
	}
	if _, err := ParseLocalTime("not-a-time", "Asia/Shanghai"); apperror.CodeOf(err) != apperror.CodeInvalidArgument {
		t.Fatalf("ParseLocalTime(invalid) code = %q, want invalid_argument", apperror.CodeOf(err))
	}
	if _, err := ParseLocalTime("2026-11-05T15:00", "Invalid/Zone"); apperror.CodeOf(err) != apperror.CodeInvalidArgument {
		t.Fatalf("ParseLocalTime(bad tz) code = %q, want invalid_argument", apperror.CodeOf(err))
	}
}
