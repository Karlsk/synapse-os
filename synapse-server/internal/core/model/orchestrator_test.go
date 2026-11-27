package model

import (
	"reflect"
	"testing"
)

func TestEventSourceLinkedToAndPurgedLegacyFields(t *testing.T) {
	t.Parallel()

	src := EventSource{
		Owner:           "u-1",
		Type:            EventSourceFeishu,
		AppID:           "cli_abc123",
		Enabled:         true,
		OwnerExternalID: "ou_xyz789",
	}
	if !src.LinkedTo("cli_abc123") {
		t.Fatalf("expected LinkedTo(matching app) == true")
	}
	if src.LinkedTo("cli_other") {
		t.Fatalf("expected LinkedTo(different app) == false")
	}
	if src.LinkedTo("") {
		t.Fatalf("expected LinkedTo('') == false")
	}
	unlinked := src
	unlinked.OwnerExternalID = ""
	if unlinked.LinkedTo("cli_abc123") {
		t.Fatalf("expected LinkedTo with empty OwnerExternalID == false")
	}

	if PlanStatusProposed != "proposed" || PlanStatusApproved != "approved" ||
		WorkStatusRunning != "running" || WorkStatusNeedsConfirmation != "needs_confirmation" ||
		WorkStatusDone != "done" || WorkStatusError != "error" ||
		WorkStatusStopped != "stopped" || WorkStatusDeleted != "deleted" ||
		PriorityP0 != "P0" || PriorityP1 != "P1" || PriorityP2 != "P2" || PriorityIgnore != "IGNORE" ||
		EventSourceFeishu != "feishu" || EventSourceDingTalk != "dingtalk" ||
		TodoOpen != "OPEN" || TodoTasked != "TASKED" || TodoDone != "DONE" || TodoDismissed != "DISMISSED" {
		t.Fatalf("unexpected orchestrator/inbox constants")
	}

	// Verify purged deprecated fields do not exist on SuperAgentState or EventSource
	if _, found := reflect.TypeOf(SuperAgentState{}).FieldByName("TrackedJSON"); found {
		t.Fatalf("SuperAgentState MUST NOT contain deprecated TrackedJSON field")
	}
	esType := reflect.TypeOf(EventSource{})
	for _, legacy := range []string{"AppSecretCipher", "EncryptKeyCipher", "VerificationToken", "BotID", "SecretaryAgentID"} {
		if _, found := esType.FieldByName(legacy); found {
			t.Fatalf("EventSource MUST NOT contain deprecated field %s", legacy)
		}
	}
}
