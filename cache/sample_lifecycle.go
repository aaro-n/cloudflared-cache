package cache

// Sampler lifecycle: idempotent stop, bounded wait for loop exit, and the
// tick loop that honors stop before writing a snapshot.

import (
	"context"
	"errors"
	"time"
)

const samplerStopWaitMax = 5 * time.Second

var errSamplerStopping = errors.New("cache sampler stopping")

func (s *sampler) start() {
	s.startOnce.Do(func() {
		s.lifeMu.Lock()
		s.stopCh = make(chan struct{})
		s.doneCh = make(chan struct{})
		if s.stopRequested {
			close(s.stopCh)
		}
		stopCh, doneCh := s.stopCh, s.doneCh
		s.lifeMu.Unlock()
		go s.loop(stopCh, doneCh)
	})
}

func (s *sampler) stop() {
	s.stopOnce.Do(func() {
		s.lifeMu.Lock()
		s.stopRequested = true
		if s.stopCh != nil {
			close(s.stopCh)
		}
		s.lifeMu.Unlock()
	})
}

func (s *sampler) stopping() bool {
	if s == nil {
		return true
	}
	s.lifeMu.Lock()
	requested := s.stopRequested
	ch := s.stopCh
	s.lifeMu.Unlock()
	if requested {
		return true
	}
	if ch == nil {
		return false
	}
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

// wait blocks until the sampler loop exits or the close context ends. A
// sampler that never started returns immediately; a bounded context prevents
// waiting forever on an uncooperative filesystem write.
func (s *sampler) wait(ctx context.Context) error {
	if s == nil {
		return nil
	}
	s.lifeMu.Lock()
	done := s.doneCh
	s.lifeMu.Unlock()
	if done == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, samplerStopWaitMax)
		defer cancel()
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *sampler) stopped() bool {
	if s == nil {
		return true
	}
	s.lifeMu.Lock()
	done := s.doneCh
	s.lifeMu.Unlock()
	if done == nil {
		return true
	}
	select {
	case <-done:
		return true
	default:
		return false
	}
}

func (s *sampler) loop(stopCh <-chan struct{}, doneCh chan<- struct{}) {
	defer close(doneCh)
	t := time.NewTicker(s.interval)
	defer t.Stop()
	for {
		select {
		case now := <-t.C:
			if s.stopping() {
				return
			}
			s.tick(now)
		case <-stopCh:
			return
		}
	}
}
