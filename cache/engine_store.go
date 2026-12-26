package cache

import (
	"context"
	"errors"
	"time"
)

// Open creates and recovers the store for an enabled engine. A storage failure
// is returned so the caller can log LIFE-002 degradation; the store stays nil
// and the engine remains a strict passthrough.
func (e *Engine) lifecycleGateFor() chan struct{} {
	e.lifecycleOnce.Do(func() {
		e.lifecycleGate = make(chan struct{}, 1)
	})
	return e.lifecycleGate
}

func (e *Engine) acquireLifecycle(ctx context.Context) error {
	return acquireGate(ctx, e.lifecycleGateFor())
}

func (e *Engine) releaseLifecycle() {
	releaseGate(e.lifecycleGateFor())
}

func (e *Engine) Open(ctx context.Context) error {
	if e == nil || !e.cfg.Enabled {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := e.acquireLifecycle(ctx); err != nil {
		return err
	}
	defer e.releaseLifecycle()
	if e.currentStore() != nil {
		return nil
	}
	st, err := openStore(ctx, e.cfg, e.now)
	if err != nil {
		// SetupWithSources reports the store_init_failed WARN once with the
		// configuration sources; logging here as well would duplicate it.
		return err
	}
	st.setStateLog(e.logStorageState)
	e.setStore(st)
	e.logStoreReady(st)
	return nil
}

// Close drains and shuts down the store within ctx. It is idempotent and safe
// when no store is attached. Setting the store to nil first makes new requests
// bypass the cache immediately while the drain completes.
func (e *Engine) Close(ctx context.Context) error {
	if e == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if err := e.acquireLifecycle(ctx); err != nil {
		return err
	}
	defer e.releaseLifecycle()
	st := e.currentStore()
	if st != nil {
		e.setStore(nil)
	}
	var samplerErr error
	samplerUsed := e.sampler != nil
	if samplerUsed {
		e.sampler.stop()
		samplerErr = e.sampler.wait(ctx)
	}
	var storeErr error
	if st != nil {
		storeErr = st.shutdown(ctx)
	}
	err := errors.Join(samplerErr, storeErr)
	if st != nil || samplerUsed {
		e.logCloseSummary(samplerUsed, samplerErr, st != nil, storeErr, err)
	}
	// An independent log file (CFG-010) is closed after the close summary so
	// the summary itself still lands in the file; a close failure must never
	// fail engine shutdown.
	if e.logCloser != nil {
		_ = e.logCloser.Close()
	}
	return err
}

// StoreReady reports whether an enabled engine currently has a recovered store.
func (e *Engine) StoreReady() bool {
	if e == nil {
		return false
	}
	st := e.currentStore()
	return st != nil && st.ready()
}

func (e *Engine) currentStore() *store {
	if e == nil {
		return nil
	}
	e.storeMu.RLock()
	defer e.storeMu.RUnlock()
	return e.store
}

func (e *Engine) setStore(st *store) {
	if e == nil {
		return
	}
	e.storeMu.Lock()
	e.store = st
	e.storeMu.Unlock()
}

// openStore builds the D52 layout and limits from config and runs startup
// recovery. Any failure disables storage (passthrough), not the tunnel.
func openStore(ctx context.Context, cfg Config, now func() time.Time) (*store, error) {
	fs := newStoreFS()
	if !fs.valid() {
		return nil, errStoreFSInvalid
	}
	limits := storeLimits{
		MaxSize:       cfg.MaxSize,
		MaxObjectSize: cfg.MaxObjectSize,
		MinFreeBytes:  cfg.MinFreeBytes,
	}
	st := newStoreWithLimits(newObjectLayout(cfg.DiskPath), fs, now, limits)
	if err := st.recover(ctx); err != nil {
		return nil, err
	}
	return st, nil
}
