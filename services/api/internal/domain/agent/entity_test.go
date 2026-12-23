package agentdom

import (
	"strings"
	"testing"
)

func TestValidateContextItems_Valid(t *testing.T) {
	items := []ContextItemRef{
		{Type: ContextItemTask, ID: "t1", Title: "Fix login bug"},
		{Type: ContextItemDoc, ID: "d1", Title: "Runbook"},
		{Type: ContextItemConversation, ID: "c1", Title: "Earlier thread"},
		{Type: ContextItemAutomation, ID: "a1", Title: "Nightly sync"},
	}
	if err := ValidateContextItems(items); err != nil {
		t.Errorf("expected valid items to pass, got: %v", err)
	}
}

func TestValidateContextItems_Empty(t *testing.T) {
	if err := ValidateContextItems(nil); err != nil {
		t.Errorf("expected nil/empty items to pass, got: %v", err)
	}
}

func TestValidateContextItems_TooMany(t *testing.T) {
	items := make([]ContextItemRef, MaxContextItems+1)
	for i := range items {
		items[i] = ContextItemRef{Type: ContextItemTask, ID: "t", Title: "x"}
	}
	if err := ValidateContextItems(items); err == nil {
		t.Error("expected an error for more than MaxContextItems items")
	}
}

func TestValidateContextItems_AtLimit(t *testing.T) {
	items := make([]ContextItemRef, MaxContextItems)
	for i := range items {
		items[i] = ContextItemRef{Type: ContextItemTask, ID: "t", Title: "x"}
	}
	if err := ValidateContextItems(items); err != nil {
		t.Errorf("expected exactly MaxContextItems items to pass, got: %v", err)
	}
}

func TestValidateContextItems_UnknownType(t *testing.T) {
	items := []ContextItemRef{{Type: "not-a-real-type", ID: "x1", Title: "x"}}
	if err := ValidateContextItems(items); err == nil {
		t.Error("expected an error for an unrecognized Type")
	}
}

func TestValidateContextItems_EmptyID(t *testing.T) {
	items := []ContextItemRef{{Type: ContextItemTask, ID: "", Title: "x"}}
	if err := ValidateContextItems(items); err == nil {
		t.Error("expected an error for a blank ID")
	}
}

func TestValidateContextItems_TitleTooLong(t *testing.T) {
	title := make([]byte, MaxContextItemTitleLength+1)
	for i := range title {
		title[i] = 'a'
	}
	items := []ContextItemRef{{Type: ContextItemTask, ID: "t1", Title: string(title)}}
	if err := ValidateContextItems(items); err == nil {
		t.Error("expected an error for a title exceeding MaxContextItemTitleLength")
	}
}

func TestValidateContextItems_TitleAtLimit(t *testing.T) {
	title := make([]byte, MaxContextItemTitleLength)
	for i := range title {
		title[i] = 'a'
	}
	items := []ContextItemRef{{Type: ContextItemTask, ID: "t1", Title: string(title)}}
	if err := ValidateContextItems(items); err != nil {
		t.Errorf("expected a title at exactly MaxContextItemTitleLength to pass, got: %v", err)
	}
}

func TestValidateContextItems_TitleLimitCountsCharacters(t *testing.T) {
	// 500 characters but 1000 bytes: within the 500-character limit.
	atLimit := []ContextItemRef{{Type: ContextItemTask, ID: "t1", Title: strings.Repeat("é", MaxContextItemTitleLength)}}
	if err := ValidateContextItems(atLimit); err != nil {
		t.Errorf("expected a %d-character title to pass, got: %v", MaxContextItemTitleLength, err)
	}

	overLimit := []ContextItemRef{{Type: ContextItemTask, ID: "t1", Title: strings.Repeat("é", MaxContextItemTitleLength+1)}}
	if err := ValidateContextItems(overLimit); err == nil {
		t.Errorf("expected an error for a %d-character title", MaxContextItemTitleLength+1)
	}
}

func TestAllowsTrigger_NoPolicyAllowsEverything(t *testing.T) {
	a := &Agent{}
	for _, trigger := range AllTriggerTypes {
		if !a.AllowsTrigger(trigger) {
			t.Errorf("expected %q to be allowed with no policy", trigger)
		}
	}
}

func TestAllowsTrigger_EmptyPolicyAllowsNothing(t *testing.T) {
	none := []string{}
	a := &Agent{AllowedTriggerTypes: &none}
	for _, trigger := range AllTriggerTypes {
		if a.AllowsTrigger(trigger) {
			t.Errorf("expected %q to be disabled by an empty policy", trigger)
		}
	}
}

func TestAllowsTrigger_Allowlist(t *testing.T) {
	only := []string{TriggerTaskAssigned, TriggerChatMessage}
	a := &Agent{AllowedTriggerTypes: &only}
	if !a.AllowsTrigger(TriggerTaskAssigned) || !a.AllowsTrigger(TriggerChatMessage) {
		t.Error("expected listed trigger types to be allowed")
	}
	if a.AllowsTrigger(TriggerCommentMention) {
		t.Error("expected an unlisted trigger type to be disabled")
	}
}

func TestValidateTriggerTypes(t *testing.T) {
	if err := ValidateTriggerTypes(nil); err != nil {
		t.Errorf("nil policy should be valid, got %v", err)
	}
	if err := ValidateTriggerTypes([]string{}); err != nil {
		t.Errorf("empty policy should be valid, got %v", err)
	}
	if err := ValidateTriggerTypes(AllTriggerTypes); err != nil {
		t.Errorf("all known trigger types should be valid, got %v", err)
	}
	if err := ValidateTriggerTypes([]string{"not-a-trigger"}); err == nil {
		t.Error("expected an unknown trigger type to be rejected")
	}
}
