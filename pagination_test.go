package webhook

import (
	"context"
	"errors"
	"testing"
)

func strptr(s string) *string { return &s }

type fakeSource struct {
	pages   [][]int
	cursors []*string
	i       int
	sent    []string
}

func (f *fakeSource) fetch(ctx context.Context, cursor string) ([]int, *string, error) {
	f.sent = append(f.sent, cursor)
	items, c := f.pages[f.i], f.cursors[f.i]
	f.i++
	return items, c, nil
}

func TestIterator_AcrossPages(t *testing.T) {
	f := &fakeSource{pages: [][]int{{1, 2}, {3, 4}}, cursors: []*string{strptr("c1"), nil}}
	it := newIterator(f.fetch)
	var got []int
	for it.Next(context.Background()) {
		got = append(got, it.Value())
	}
	if err := it.Err(); err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || got[0] != 1 || got[3] != 4 {
		t.Errorf("got %v", got)
	}
	if f.sent[0] != "" || f.sent[1] != "c1" {
		t.Errorf("cursors sent = %v", f.sent)
	}
}

func TestIterator_SinglePage(t *testing.T) {
	f := &fakeSource{pages: [][]int{{7, 8, 9}}, cursors: []*string{nil}}
	got, err := newIterator(f.fetch).All(context.Background())
	if err != nil || len(got) != 3 {
		t.Errorf("got %v err %v", got, err)
	}
}

func TestIterator_Empty(t *testing.T) {
	f := &fakeSource{pages: [][]int{{}}, cursors: []*string{nil}}
	got, err := newIterator(f.fetch).All(context.Background())
	if err != nil || len(got) != 0 {
		t.Errorf("got %v err %v", got, err)
	}
}

func TestIterator_EmptyStringCursorTerminates(t *testing.T) {
	// A server returning a present-but-empty nextCursor must terminate, not loop forever.
	calls := 0
	fetch := func(ctx context.Context, cursor string) ([]int, *string, error) {
		calls++
		empty := ""
		return []int{1}, &empty, nil
	}
	got, err := newIterator(fetch).All(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || calls != 1 {
		t.Errorf("empty-string cursor should terminate: items=%d fetches=%d", len(got), calls)
	}
}

func TestIterator_StuckCursor(t *testing.T) {
	fetch := func(ctx context.Context, cursor string) ([]int, *string, error) {
		return []int{1}, strptr("stuck"), nil
	}
	it := newIterator(fetch)
	it.Next(context.Background()) // yields 1, cursor -> "stuck"
	if it.Next(context.Background()) {
		t.Errorf("should stop on non-advancing cursor")
	}
	var e *Error
	if !errors.As(it.Err(), &e) {
		t.Errorf("want *Error, got %v", it.Err())
	}
}
