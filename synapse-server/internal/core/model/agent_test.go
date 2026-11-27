package model

import (
	"reflect"
	"testing"
	"time"
)

func TestAgentModelsAndNoDeprecatedFields(t *testing.T) {
	t.Parallel()

	now := time.Now().UTC()
	std := Agent{
		ID:        "ag-1",
		Name:      "Code Reviewer",
		Persona:   "Reviews Go pull requests",
		Status:    AgentStatusActive,
		Owner:     "u-1",
		Kind:      AgentKindStandard,
		CreatedAt: now,
		UpdatedAt: now,
	}
	sup := Agent{
		ID:     "ag-super",
		Kind:   AgentKindSuper,
		Status: AgentStatusActive,
	}
	if std.IsSuper() {
		t.Fatalf("standard agent IsSuper() = true, want false")
	}
	if !sup.IsSuper() {
		t.Fatalf("super agent IsSuper() = false, want true")
	}

	if AgentStatusActive != "ACTIVE" || AgentStatusDeleted != "DELETED" ||
		AgentKindStandard != "STANDARD" || AgentKindSuper != "SUPER" ||
		AgentInvitePending != "PENDING" || AgentInviteConfirmed != "CONFIRMED" || AgentInviteCancelled != "CANCELLED" {
		t.Fatalf("unexpected agent enum constants")
	}

	// Ensure deprecated legacy fields were purged from Agent
	rt := reflect.TypeOf(Agent{})
	for _, forbidden := range []string{"Character", "CharacterKey", "Tier"} {
		if _, found := rt.FieldByName(forbidden); found {
			t.Fatalf("Agent MUST NOT contain deprecated field %s", forbidden)
		}
	}

	// Smoke construct remaining agent entities
	_ = AgentMember{AgentID: std.ID, Username: "u-2", AddedBy: "u-1", Active: true, CreatedAt: now, UpdatedAt: now}
	_ = AgentInvite{ID: "inv-1", AgentID: std.ID, Owner: "u-1", Usernames: []string{"u-2"}, Status: AgentInvitePending}
	_ = AgentMemoryState{AgentID: std.ID, Owner: "u-1", SummarizedUntil: &now, LastModel: "claude-sonnet", Memory: "facts"}
	_ = AgentLogEntry{ID: "log-1", AgentID: std.ID, Owner: "u-1", At: now, Level: "info", Category: "turn", Summary: "ok"}
}
