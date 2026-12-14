package initiativesvc

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	initiativedom "github.com/Paca-AI/api/internal/domain/initiative"
)

// fakeRepo stores one initiative; methods the tests do not reach are nil.
type fakeRepo struct {
	initiativedom.Repository
	item     initiativedom.Initiative
	accounts map[uuid.UUID]bool
	writes   int
}

func (f *fakeRepo) FindByID(context.Context, uuid.UUID) (*initiativedom.Initiative, error) {
	out := f.item
	return &out, nil
}

func (f *fakeRepo) Update(_ context.Context, _ uuid.UUID, apply func(*initiativedom.Initiative) error) error {
	next := f.item
	if err := apply(&next); err != nil {
		return err
	}
	f.item = next
	f.writes++
	return nil
}

func (f *fakeRepo) Create(_ context.Context, in *initiativedom.Initiative) error {
	f.item = *in
	f.writes++
	return nil
}

func (f *fakeRepo) OwnerExists(_ context.Context, id uuid.UUID) (bool, error) {
	return f.accounts[id], nil
}

func newFake() *fakeRepo {
	return &fakeRepo{
		item:     initiativedom.Initiative{Title: "t", Status: initiativedom.StatusActive},
		accounts: map[uuid.UUID]bool{},
	}
}

func set[T any](v T) **T {
	p := &v
	return &p
}

func TestUpdateOwner(t *testing.T) {
	gone, live, unknown := uuid.New(), uuid.New(), uuid.New()
	repo := newFake()
	repo.accounts[live] = true
	repo.item.Owner = &initiativedom.Owner{ID: gone}
	svc := New(repo)
	update := func(in initiativedom.UpdateInput) error {
		_, err := svc.Update(t.Context(), uuid.New(), in)
		return err
	}

	// A deactivated owner sent unchanged does not block the edit.
	title := "renamed"
	if err := update(initiativedom.UpdateInput{Title: &title, OwnerID: set(gone)}); err != nil {
		t.Fatalf("unchanged owner: %v", err)
	}
	if err := update(initiativedom.UpdateInput{OwnerID: set(unknown)}); !errors.Is(err, initiativedom.ErrOwnerInvalid) {
		t.Fatalf("unknown owner: %v", err)
	}
	if repo.writes != 1 || repo.item.Owner.ID != gone {
		t.Fatalf("a refused owner was stored: %d %v", repo.writes, repo.item.Owner)
	}
	if err := update(initiativedom.UpdateInput{OwnerID: set(live)}); err != nil || repo.item.Owner.ID != live {
		t.Fatalf("new owner: %v %v", err, repo.item.Owner)
	}
	var none *uuid.UUID
	if err := update(initiativedom.UpdateInput{OwnerID: &none}); err != nil || repo.item.Owner != nil {
		t.Fatalf("cleared owner: %v %v", err, repo.item.Owner)
	}

	if _, err := svc.Create(t.Context(), initiativedom.CreateInput{Title: "x", OwnerID: &unknown}); !errors.Is(err, initiativedom.ErrOwnerInvalid) {
		t.Fatalf("create with unknown owner: %v", err)
	}
}

func TestUpdateMetricAndDates(t *testing.T) {
	repo := newFake()
	svc := New(repo)
	update := func(in initiativedom.UpdateInput) error {
		_, err := svc.Update(t.Context(), uuid.New(), in)
		return err
	}
	name, value := "Reply rate", 11.0

	if err := update(initiativedom.UpdateInput{Metric: initiativedom.MetricPatch{Name: set(name), Current: set(value)}}); err != nil {
		t.Fatal(err)
	}
	m := repo.item.Metric
	if *m.Name != name || *m.Current != value || m.UpdatedAt == nil {
		t.Fatalf("set: %+v", m)
	}

	// A patch of one part leaves the others, and the time of the reading.
	target := 15.0
	if err := update(initiativedom.UpdateInput{Metric: initiativedom.MetricPatch{Target: set(target)}}); err != nil {
		t.Fatal(err)
	}
	if got := repo.item.Metric; *got.Name != name || *got.Target != target || !got.UpdatedAt.Equal(*m.UpdatedAt) {
		t.Fatalf("partial patch: %+v", got)
	}

	var cleared *float64
	if err := update(initiativedom.UpdateInput{Metric: initiativedom.MetricPatch{Current: &cleared}}); err != nil {
		t.Fatal(err)
	}
	if got := repo.item.Metric; got.Current != nil || got.UpdatedAt != nil {
		t.Fatalf("cleared reading: %+v", got)
	}
	if err := update(initiativedom.UpdateInput{ClearMetric: true}); err != nil || !repo.item.Metric.IsZero() {
		t.Fatalf("cleared metric: %v %+v", err, repo.item.Metric)
	}

	writes := repo.writes
	start := time.Date(2027, 2, 1, 0, 0, 0, 0, time.UTC)
	end := start.AddDate(0, -1, 0)
	err := update(initiativedom.UpdateInput{StartDate: set(start), TargetDate: set(end)})
	if !errors.Is(err, initiativedom.ErrDatesInvalid) || repo.writes != writes {
		t.Fatalf("reversed dates: %v, writes %d", err, repo.writes-writes)
	}
}
