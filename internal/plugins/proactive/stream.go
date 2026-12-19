package proactive

import (
	"context"
	"sync"
	"time"

	"github.com/xleotranx/wada-kit/kernel"
)

// streamInterval is how often streamed text reaches the screen (~60fps).
// Providers send hundreds of pieces a second, and each update lays the whole text out again.
const streamInterval = 16 * time.Millisecond

// streamTo returns a function that takes the text streamed so far, on a worker
// of scope, and calls show with the latest on the UI thread: immediately for the
// first chunk, then at most once per streamInterval. The last call may come after
// the stream ends.
func streamTo(scope *kernel.Scope, show func(text string)) func(text string) {
	var (
		mu        sync.Mutex
		latest    string
		pending   bool
		dirty     bool
		sentFirst bool
	)
	return func(text string) {
		mu.Lock()
		latest = text
		if !sentFirst {
			sentFirst = true
			dirty = false
			scope.Post(func() { show(text) })
			// Start a cooldown window so rapid bursts coalesce into ~60fps updates.
			pending = scope.Spawn(func(ctx context.Context) {
				select {
				case <-ctx.Done():
					return
				case <-time.After(streamInterval):
				}
				mu.Lock()
				if !dirty {
					pending = false
					mu.Unlock()
					return
				}
				next := latest
				dirty = false
				pending = false
				mu.Unlock()
				scope.Post(func() { show(next) })
			})
			mu.Unlock()
			return
		}
		dirty = true
		if pending {
			mu.Unlock()
			return
		}
		pending = scope.Spawn(func(ctx context.Context) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(streamInterval):
			}
			mu.Lock()
			next := latest
			dirty = false
			pending = false
			mu.Unlock()
			scope.Post(func() { show(next) })
		})
		mu.Unlock()
	}
}
