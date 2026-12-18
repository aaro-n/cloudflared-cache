package cache

// F1-C: cooperative close-path boundedness for the orchestrator.

import (
	"context"
	"time"
)

// ContextCloser is the minimal context-aware shutdown surface. It is distinct
// from io.Closer because Close must honor the context deadline.
type ContextCloser interface {
	Close(context.Context) error
}

// CloseBounded runs closer.Close with a bounded context and returns Close's
// error unchanged. It is cooperative: the closer must honor ctx, which the
// production Engine/Store already does via Store.shutdown's ctx.Done() check.
// It never starts a goroutine, so it cannot force-terminate a Close that
// ignores ctx. A nil closer is a no-op.
func CloseBounded(ctx context.Context, closer ContextCloser, timeout time.Duration) error {
	if closer == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return closer.Close(cctx)
}
