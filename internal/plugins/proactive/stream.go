package proactive

import (
	"context"
	"sync"
	"time"

	"github.com/xleotranx/wada-kit/kernel"
)

// streamInterval is how often streamed text reaches the screen. Providers send
// hundreds of pieces a second, and each update lays the whole text out again.
const streamInterval = 50 * time.Millisecond

// streamTo returns a function that takes the text streamed so far, on a worker
// of scope, and calls show with the latest on the UI thread, at most once per
// streamInterval. The last call may come after the stream ends.
func streamTo(scope *kernel.Scope, show func(text string)) func(text string) {
	var (
		mu      sync.Mutex
		latest  string
		pending bool
	)
	return func(text string) {
		mu.Lock()
		defer mu.Unlock()
		latest = text
		if pending {
			return
		}
		pending = scope.Spawn(func(ctx context.Context) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(streamInterval):
			}
			mu.Lock()
			text := latest
			pending = false
			mu.Unlock()
			scope.Post(func() { show(text) })
		})
	}
}
