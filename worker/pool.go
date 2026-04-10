package worker

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"
)

type Task func(context.Context) error

type Options struct {
	Name            string
	Debug           bool
	FailFast        bool
	SubmitWarnAfter time.Duration
}

type Pool struct {
	wg          sync.WaitGroup
	concurrency int
	tasks       chan Task

	errOnce sync.Once
	err     error

	opts      Options
	ctx       context.Context
	cancel    context.CancelFunc
	startOnce sync.Once
	stopOnce  sync.Once

	activeWorkers int32
}

func New(concurrency, queue int) *Pool {
	return NewWithOptions(concurrency, queue, Options{})
}

func NewWithOptions(concurrency, queue int, opts Options) *Pool {
	if concurrency < 1 {
		concurrency = 1
	}
	if queue < 0 {
		queue = 0
	}
	p := &Pool{
		concurrency: concurrency,
		tasks:       make(chan Task, queue),
		opts:        opts,
	}
	return p
}

func (p *Pool) Start(ctx context.Context) {
	p.start(ctx, false)
}

func (p *Pool) StartWithCancel(ctx context.Context) context.CancelFunc {
	p.start(ctx, true)
	return p.cancel
}

func (p *Pool) start(ctx context.Context, wantCancel bool) {
	p.startOnce.Do(func() {
		if wantCancel {
			p.ctx, p.cancel = context.WithCancel(ctx)
		} else {
			p.ctx, p.cancel = context.WithCancel(ctx)
		}
		if p.opts.Debug {
			log.Debug().
				Str("pool", p.opts.Name).
				Int("concurrency", p.concurrency).
				Int("queue", cap(p.tasks)).
				Msg("worker: start")
		}
		for i := 0; i < p.concurrency; i++ {
			p.wg.Add(1)
			go p.workerLoop(i)
		}
	})
}

func (p *Pool) workerLoop(idx int) {
	defer p.wg.Done()
	defer func() {
		if r := recover(); r != nil {
			err := errors.New("panic in worker")
			p.errOnce.Do(func() { p.err = err })
			if p.opts.Debug {
				log.Error().Interface("panic", r).Str("pool", p.opts.Name).Int("worker", idx).Msg("worker: recovered")
			}
			if p.opts.FailFast {
				p.cancel()
			}
		}
	}()

	atomic.AddInt32(&p.activeWorkers, 1)
	if p.opts.Debug {
		log.Debug().Str("pool", p.opts.Name).Int("worker", idx).Msg("worker: started")
	}
	defer func() {
		atomic.AddInt32(&p.activeWorkers, -1)
		if p.opts.Debug {
			log.Debug().Str("pool", p.opts.Name).Int("worker", idx).Msg("worker: stopped")
		}
	}()

	for {
		select {
		case <-p.ctx.Done():
			return
		case t, ok := <-p.tasks:
			if !ok {
				return
			}
			if t == nil {
				continue
			}
			if err := t(p.ctx); err != nil {
				p.errOnce.Do(func() { p.err = err })
				if p.opts.Debug {
					log.Debug().
						Str("pool", p.opts.Name).
						Int("worker", idx).
						Err(err).
						Msg("worker: task error")
				}
				if p.opts.FailFast {
					p.cancel()
					return
				}
			}
		}
	}
}

func (p *Pool) Submit(t Task) {
	if p.opts.SubmitWarnAfter > 0 {
		timer := time.NewTimer(p.opts.SubmitWarnAfter)
		defer timer.Stop()
		select {
		case p.tasks <- t:
			return
		case <-timer.C:
			if p.opts.Debug {
				log.Debug().Str("pool", p.opts.Name).Msg("worker: submit blocked (queue full)")
			}
			p.tasks <- t
			return
		}
	}
	p.tasks <- t
}

func (p *Pool) SubmitCtx(ctx context.Context, t Task) error {
	select {
	case p.tasks <- t:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (p *Pool) Stop() error {
	p.stopOnce.Do(func() {
		close(p.tasks)
	})
	p.wg.Wait()
	p.cancel()
	if p.opts.Debug {
		log.Debug().
			Str("pool", p.opts.Name).
			Int("remaining", len(p.tasks)).
			Msg("worker: stop complete")
	}
	return p.err
}

func (p *Pool) QueueLen() int { return len(p.tasks) }

func (p *Pool) Concurrency() int { return p.concurrency }

func (p *Pool) ActiveWorkers() int { return int(atomic.LoadInt32(&p.activeWorkers)) }
