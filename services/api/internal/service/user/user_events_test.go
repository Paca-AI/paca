package usersvc_test

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/redis/go-redis/v9"

	userdom "github.com/Paca-AI/api/internal/domain/user"
	"github.com/Paca-AI/api/internal/events"
	"github.com/Paca-AI/api/internal/platform/messaging"
	usersvc "github.com/Paca-AI/api/internal/service/user"
)

// TestCreate_UserCreatedEventCarriesMustChangePassword pins that user.created
// says whether the account is waiting for a password, so a plugin can tell an
// admin invite (set your password) from an SSO-provisioned account, which has
// no password to set (issue #1030).
func TestCreate_UserCreatedEventCarriesMustChangePassword(t *testing.T) {
	for _, want := range []bool{true, false} {
		mr := miniredis.RunT(t)
		client := redis.NewClient(&redis.Options{Addr: mr.Addr()})
		t.Cleanup(func() { _ = client.Close() })
		svc := usersvc.New(&stubRepo{}).WithEventPublishing(messaging.NewPublisher(client, slog.New(slog.DiscardHandler)))

		if _, err := svc.Create(context.Background(), userdom.CreateInput{
			Username: "jane", Password: "correct horse", Email: "jane@corp.example",
			MustChangePassword: want,
		}); err != nil {
			t.Fatalf("Create: %v", err)
		}

		msgs, err := client.XRange(context.Background(), events.StreamPluginEvents, "-", "+").Result()
		if err != nil || len(msgs) != 1 {
			t.Fatalf("stream entries = %v, err = %v; want one", msgs, err)
		}
		if typ := msgs[0].Values["type"]; typ != events.TopicUserCreated {
			t.Fatalf("type = %v, want %s", typ, events.TopicUserCreated)
		}
		var payload map[string]any
		if err := json.Unmarshal([]byte(msgs[0].Values["payload"].(string)), &payload); err != nil {
			t.Fatal(err)
		}
		if got, ok := payload["must_change_password"].(bool); !ok || got != want {
			t.Fatalf("must_change_password = %v (present %v), want %v; payload %v", payload["must_change_password"], ok, want, payload)
		}
	}
}
