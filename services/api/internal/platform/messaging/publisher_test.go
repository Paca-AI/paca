package messaging

import (
	"context"
	"strings"
	"testing"
)

func TestPublish_NotInitialized(t *testing.T) {
	p := &Publisher{}

	err := p.Publish(context.Background(), "paca.events", struct{}{})
	if err == nil {
		t.Fatal("expected not-initialized error")
	}
	if !strings.Contains(err.Error(), "messaging: publisher not initialized") {
		t.Fatalf("expected not-initialized error, got %v", err)
	}
}

func TestAppend_NotInitialized(t *testing.T) {
	p := &Publisher{}

	err := p.Append(context.Background(), "paca.analytics", "user.created", struct{}{})
	if err == nil {
		t.Fatal("expected not-initialized error")
	}
	if !strings.Contains(err.Error(), "messaging: publisher not initialized") {
		t.Fatalf("expected not-initialized error, got %v", err)
	}
}

func TestClose_NilSafe(_ *testing.T) {
	var p *Publisher
	p.Close()

	(&Publisher{}).Close()
}

func TestIncrCounter_CountsUpAndRejectsANilPublisher(t *testing.T) {
	client, cleanup := newTestRedisClient(t)
	defer cleanup()
	p := NewPublisher(client, testLogger())
	for want := int64(1); want <= 3; want++ {
		got, err := p.IncrCounter(context.Background(), "k")
		if err != nil || got != want {
			t.Fatalf("IncrCounter = %d, %v; want %d", got, err, want)
		}
	}
	var nilPub *Publisher
	if _, err := nilPub.IncrCounter(context.Background(), "k"); err == nil {
		t.Error("a nil publisher must report an error")
	}
}

func TestNewPublisher_DefaultsToCappedStreams(t *testing.T) {
	client, cleanup := newTestRedisClient(t)
	defer cleanup()
	p := NewPublisher(client, testLogger())
	if p.defaultStreamMaxLen != DefaultStreamMaxLen {
		t.Fatalf("defaultStreamMaxLen = %d, want %d", p.defaultStreamMaxLen, DefaultStreamMaxLen)
	}
}

func TestAppend_CapsStreamLength(t *testing.T) {
	client, cleanup := newTestRedisClient(t)
	defer cleanup()
	p := NewPublisher(client, testLogger(), WithDefaultStreamMaxLen(50))
	ctx := context.Background()

	for i := 0; i < 200; i++ {
		if err := p.Append(ctx, "paca:test:append", "event", map[string]int{"i": i}); err != nil {
			t.Fatalf("Append %d: %v", i, err)
		}
	}

	got, err := client.XLen(ctx, "paca:test:append").Result()
	if err != nil {
		t.Fatalf("XLen: %v", err)
	}
	if got < 50 || got >= 200 {
		t.Fatalf("stream length = %d, want >= 50 and well below 200", got)
	}
}

func TestAppendFlat_CapsStreamLength(t *testing.T) {
	client, cleanup := newTestRedisClient(t)
	defer cleanup()
	p := NewPublisher(client, testLogger(), WithDefaultStreamMaxLen(50))
	ctx := context.Background()

	for i := 0; i < 200; i++ {
		if err := p.AppendFlat(ctx, "paca:test:flat", map[string]any{"i": i}); err != nil {
			t.Fatalf("AppendFlat %d: %v", i, err)
		}
	}

	got, err := client.XLen(ctx, "paca:test:flat").Result()
	if err != nil {
		t.Fatalf("XLen: %v", err)
	}
	if got < 50 || got >= 200 {
		t.Fatalf("stream length = %d, want >= 50 and well below 200", got)
	}
}

func TestAppend_PerStreamMaxLenOverride(t *testing.T) {
	client, cleanup := newTestRedisClient(t)
	defer cleanup()
	p := NewPublisher(
		client,
		testLogger(),
		WithDefaultStreamMaxLen(50),
		WithStreamMaxLen("paca:test:uncapped", 0),
	)
	ctx := context.Background()

	for i := 0; i < 150; i++ {
		if err := p.Append(ctx, "paca:test:capped", "event", i); err != nil {
			t.Fatalf("Append capped %d: %v", i, err)
		}
		if err := p.AppendFlat(ctx, "paca:test:uncapped", map[string]any{"i": i}); err != nil {
			t.Fatalf("AppendFlat uncapped %d: %v", i, err)
		}
	}

	cappedLen, err := client.XLen(ctx, "paca:test:capped").Result()
	if err != nil {
		t.Fatalf("XLen capped: %v", err)
	}
	if cappedLen < 50 || cappedLen >= 150 {
		t.Fatalf("capped stream length = %d, want >= 50 and well below 150", cappedLen)
	}

	uncappedLen, err := client.XLen(ctx, "paca:test:uncapped").Result()
	if err != nil {
		t.Fatalf("XLen uncapped: %v", err)
	}
	if uncappedLen != 150 {
		t.Fatalf("uncapped stream length = %d, want 150", uncappedLen)
	}
}

func TestAppend_ZeroDefaultMaxLenDisablesTrimming(t *testing.T) {
	client, cleanup := newTestRedisClient(t)
	defer cleanup()
	p := NewPublisher(client, testLogger(), WithDefaultStreamMaxLen(0))
	ctx := context.Background()

	for i := 0; i < 150; i++ {
		if err := p.Append(ctx, "paca:test:zero", "event", i); err != nil {
			t.Fatalf("Append %d: %v", i, err)
		}
	}

	got, err := client.XLen(ctx, "paca:test:zero").Result()
	if err != nil {
		t.Fatalf("XLen: %v", err)
	}
	if got != 150 {
		t.Fatalf("stream length = %d, want 150 (trimming disabled)", got)
	}
}
