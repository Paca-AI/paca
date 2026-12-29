package messaging

import (
	"testing"

	"github.com/google/uuid"
)

func TestDecodeControl_PermissionAnswer(t *testing.T) {
	convID := uuid.New()
	values := map[string]interface{}{
		"conversation_id": convID.String(), "request_id": "r-1", "option_id": "allow", "answered_by": "m-1",
	}
	got, err := decodeControl(ControlPermissionAnswer, values)
	if err != nil {
		t.Fatal(err)
	}
	want := PermissionAnswer{RequestID: "r-1", OptionID: "allow", AnsweredBy: "m-1"}
	if got.ConversationID != convID || got.Answer != want {
		t.Errorf("decoded %+v, want %s and %+v", got, convID, want)
	}
	for _, missing := range []string{"request_id", "option_id", "conversation_id"} {
		broken := map[string]interface{}{}
		for k, v := range values {
			if k != missing {
				broken[k] = v
			}
		}
		if _, err := decodeControl(ControlPermissionAnswer, broken); err == nil {
			t.Errorf("an answer without %s was accepted", missing)
		}
	}
}
