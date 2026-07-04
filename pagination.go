package webhook

import "context"

// Iterator is a lazy, forward-only view over a cursor-paginated endpoint (a Scanner-style iterator):
//
//	it := client.Endpoints.List(nil)
//	for it.Next(ctx) {
//		ep := it.Value()
//		// ...
//	}
//	if err := it.Err(); err != nil { /* ... */ }
//
// It fetches one page at a time, following the opaque keyset cursor until it is exhausted.
type Iterator[T any] struct {
	fetch   func(ctx context.Context, cursor string) (items []T, nextCursor *string, err error)
	items   []T
	pos     int
	cursor  string // the cursor to send for the NEXT fetch
	hasMore bool   // whether another fetch is possible
	fetched bool   // whether the first fetch has happened
	err     error
	cur     T
}

func newIterator[T any](fetch func(ctx context.Context, cursor string) ([]T, *string, error)) *Iterator[T] {
	return &Iterator[T]{fetch: fetch, hasMore: true}
}

// Next advances to the next item, fetching another page if needed. It returns false at the end of the
// sequence or on error (check Err).
func (it *Iterator[T]) Next(ctx context.Context) bool {
	if it.err != nil {
		return false
	}
	for it.pos >= len(it.items) {
		if it.fetched && !it.hasMore {
			return false
		}
		sent := it.cursor
		items, next, err := it.fetch(ctx, sent)
		it.fetched = true
		if err != nil {
			it.err = err
			return false
		}
		it.items = items
		it.pos = 0
		if next == nil || *next == "" {
			// null OR an empty-string cursor is terminal (an empty cursor must never be followed —
			// re-fetching with it would loop forever).
			it.hasMore = false
		} else {
			// Defensive: a keyset cursor must strictly advance; a repeated cursor would loop forever.
			if *next == sent {
				it.err = &Error{Message: "pagination cursor did not advance"}
				return false
			}
			it.cursor = *next
			it.hasMore = true
		}
	}
	it.cur = it.items[it.pos]
	it.pos++
	return true
}

// Value returns the item the iterator is currently positioned on (valid after Next returned true).
func (it *Iterator[T]) Value() T { return it.cur }

// Err returns the first error encountered while iterating, if any.
func (it *Iterator[T]) Err() error { return it.err }

// All materialises every remaining item into a slice. Beware unbounded result sets.
func (it *Iterator[T]) All(ctx context.Context) ([]T, error) {
	var out []T
	for it.Next(ctx) {
		out = append(out, it.Value())
	}
	return out, it.Err()
}
