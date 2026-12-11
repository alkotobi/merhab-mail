package mail

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"merhabmail/internal/debug"
)

// ErrSyncPreempted is returned by an interactive sync operation when a newer
// user request (or another foreground action) forced it to stop early. The
// interrupted work is re-queued and will resume afterwards.
var ErrSyncPreempted = errors.New("sync preempted")

type syncClass int

const (
	syncBackground syncClass = iota
	syncInteractive
)

func (c syncClass) String() string {
	if c == syncInteractive {
		return "interactive"
	}
	return "background"
}

type schedTask struct {
	class syncClass
	key   FolderKey
	op    string
	run   func(context.Context) error

	ctx    context.Context
	cancel context.CancelFunc
	done   chan error

	preempted bool
	finished  bool
}

// scheduler runs bounded sync work: at most maxWorkers folders concurrently,
// and at most one folder per account. Interactive (user-initiated) work is a
// priority queue; background work is FIFO. A new interactive request preempts
// running work for the same account; the interrupted task is cancelled and
// re-queued so it resumes after the user's request.
type scheduler struct {
	m *Manager

	mu      sync.Mutex
	ready   bool
	stopped bool

	notify chan struct{}

	inter      []*schedTask // stack: newest request runs first
	bg         []*schedTask // queue: oldest first
	running    map[string]*schedTask
	queued     map[FolderKey]bool
	maxWorkers int

	wg sync.WaitGroup
}

func newScheduler(m *Manager) *scheduler {
	return &scheduler{
		m:          m,
		notify:     make(chan struct{}, 1),
		queued:     make(map[FolderKey]bool),
		running:    make(map[string]*schedTask),
		maxWorkers: 3,
	}
}

func (s *scheduler) start(count ...int) {
	s.mu.Lock()
	if s.ready || s.stopped {
		s.mu.Unlock()
		return
	}
	workers := 3
	if len(count) > 0 && count[0] > 0 {
		workers = count[0]
	}
	if workers > 3 {
		workers = 3
	}
	s.maxWorkers = workers
	s.ready = true
	s.mu.Unlock()
	debug.Info("mail", "sync scheduler started max_workers=%d", workers)
	s.wg.Add(1)
	go s.loop()
	s.wake()
}

func (s *scheduler) stop() {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		s.wg.Wait()
		return
	}
	s.stopped = true
	s.mu.Unlock()
	s.wake()
	s.wg.Wait()
	debug.Info("mail", "sync scheduler stopped")
}

// reset prepares the scheduler to be started again after a Reload.
func (s *scheduler) reset() {
	s.mu.Lock()
	s.ready = false
	s.stopped = false
	s.inter = nil
	s.bg = nil
	s.running = make(map[string]*schedTask)
	s.queued = make(map[FolderKey]bool)
	s.mu.Unlock()
}

func (s *scheduler) wake() {
	select {
	case s.notify <- struct{}{}:
	default:
	}
}

func (s *scheduler) loop() {
	defer s.drainPending()
	defer s.wg.Done()
	for {
		s.mu.Lock()
		if s.stopped {
			s.mu.Unlock()
			return
		}
		task := s.pickLocked()
		if task == nil {
			s.mu.Unlock()
			select {
			case <-s.notify:
			case <-s.m.effective(nil).Done():
				s.mu.Lock()
				s.stopped = true
				s.mu.Unlock()
				return
			}
			continue
		}
		s.running[task.key.AccountID] = task
		s.wg.Add(1)
		s.mu.Unlock()
		go s.runTask(task)
	}
}

func (s *scheduler) pickLocked() *schedTask {
	if len(s.running) >= s.maxWorkers {
		return nil
	}
	for i := len(s.inter) - 1; i >= 0; i-- {
		task := s.inter[i]
		if _, busy := s.running[task.key.AccountID]; busy {
			continue
		}
		s.inter = append(s.inter[:i], s.inter[i+1:]...)
		return task
	}
	// Once foreground work is queued or running, let it finish before starting
	// more background work. Interactive submission also cancels current
	// background tasks so those slots can be reclaimed promptly.
	for _, task := range s.running {
		if task.class == syncInteractive && !task.finished {
			return nil
		}
	}
	if len(s.inter) > 0 {
		return nil
	}
	for i, task := range s.bg {
		if _, busy := s.running[task.key.AccountID]; busy {
			continue
		}
		s.bg = append(s.bg[:i], s.bg[i+1:]...)
		return task
	}
	return nil
}

// preemptBackgroundLocked yields every running background slot to interactive
// work. Interrupted background work is placed at the front of the background
// queue so it can resume after foreground work finishes. Callers hold s.mu.
func (s *scheduler) preemptBackgroundLocked(nextKey FolderKey, nextOp string) {
	for _, cur := range s.running {
		if cur.class != syncBackground || cur.finished || cur.preempted {
			continue
		}
		cur.preempted = true
		superseded := cur.key == nextKey && cur.op == nextOp
		if superseded {
			delete(s.queued, cur.key)
		} else {
			clone := &schedTask{class: cur.class, key: cur.key, op: cur.op, run: cur.run}
			s.bg = append([]*schedTask{clone}, s.bg...)
			s.queued[cur.key] = true
		}
		if cur.cancel != nil {
			cur.cancel()
		}
		debug.Info("mail", "sync preempted class=%s op=%s account=%s mailbox=%s superseded=%t", cur.class, cur.op, cur.key.AccountID, cur.key.Mailbox, superseded)
	}
}

func (s *scheduler) runTask(task *schedTask) {
	defer s.wg.Done()
	s.mu.Lock()
	if task.ctx == nil {
		base := s.m.effective(nil)
		if task.class == syncBackground {
			task.ctx, task.cancel = context.WithTimeout(base, syncTimeout)
		} else {
			task.ctx, task.cancel = context.WithCancel(base)
		}
	}
	s.mu.Unlock()

	debug.Info("mail", "sync run class=%s account=%s mailbox=%s", task.class, task.key.AccountID, task.key.Mailbox)
	err := task.run(task.ctx)
	if task.cancel != nil {
		task.cancel()
	}
	s.finish(task, err)
}

func (s *scheduler) finish(task *schedTask, err error) {
	s.mu.Lock()
	if s.running[task.key.AccountID] == task {
		delete(s.running, task.key.AccountID)
	}
	preempted := task.preempted
	if !preempted && task.class == syncBackground {
		delete(s.queued, task.key)
	}
	task.finished = true
	done := task.done
	s.mu.Unlock()

	if done != nil {
		if preempted {
			err = ErrSyncPreempted
		}
		done <- err
		close(done)
	}
	s.wake()
}

// dropPendingBackgroundLocked removes queued background work for key so an
// interactive request for the same folder is not followed by a redundant run.
// Callers must hold s.mu.
func (s *scheduler) dropPendingBackgroundLocked(key FolderKey) {
	if len(s.bg) == 0 {
		return
	}
	kept := s.bg[:0]
	for _, task := range s.bg {
		if task.key == key {
			task.finished = true
			continue
		}
		kept = append(kept, task)
	}
	s.bg = kept
	delete(s.queued, key)
}

// preemptCurrentLocked cancels the running task so the next one can run. The
// interrupted task is re-queued so it can resume later, unless the next request
// is the same operation on the same folder (in which case it is superseded).
// Callers must hold s.mu.
func (s *scheduler) preemptCurrentLocked(nextKey FolderKey, nextOp string) {
	cur := s.running[nextKey.AccountID]
	if cur == nil || cur.finished || cur.preempted {
		return
	}
	cur.preempted = true
	superseded := cur.key == nextKey && cur.op == nextOp
	if !superseded {
		clone := &schedTask{class: cur.class, key: cur.key, op: cur.op, run: cur.run}
		if cur.class == syncInteractive {
			// Stack semantics: the clone sits below the new request.
			s.inter = append(s.inter, clone)
		} else {
			// Resume the background work as soon as the interactive work is done.
			s.bg = append([]*schedTask{clone}, s.bg...)
			s.queued[cur.key] = true
		}
	} else if cur.class == syncBackground {
		// The new request covers the same folder, so drop the background entry
		// instead of leaving it marked as queued forever.
		delete(s.queued, cur.key)
	}
	if cur.cancel != nil {
		cur.cancel()
	}
	debug.Info("mail", "sync preempted class=%s op=%s account=%s mailbox=%s superseded=%t", cur.class, cur.op, cur.key.AccountID, cur.key.Mailbox, superseded)
}

// submitBackground queues a refresh at background priority. Duplicate folders
// are coalesced.
func (s *scheduler) submitBackground(key FolderKey) error {
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return fmt.Errorf("manager is closed")
	}
	if s.queued[key] {
		s.mu.Unlock()
		debug.Debug("mail", "sync already queued account=%s mailbox=%s", key.AccountID, key.Mailbox)
		return nil
	}
	s.queued[key] = true
	s.bg = append(s.bg, &schedTask{
		class: syncBackground,
		key:   key,
		op:    "refresh",
		run: func(ctx context.Context) error {
			_, err := s.m.refresh(ctx, key)
			return err
		},
	})
	debug.Info("mail", "sync queued account=%s mailbox=%s", key.AccountID, key.Mailbox)
	s.mu.Unlock()
	s.wake()
	return nil
}

// submitInteractiveNoWait gives a folder top priority without blocking.
func (s *scheduler) submitInteractiveNoWait(key FolderKey) error {
	task := &schedTask{
		class: syncInteractive,
		key:   key,
		op:    "refresh",
		run: func(ctx context.Context) error {
			_, err := s.m.refresh(ctx, key)
			return err
		},
	}
	s.mu.Lock()
	if s.stopped {
		s.mu.Unlock()
		return fmt.Errorf("manager is closed")
	}
	if !s.ready {
		// No worker loop yet: fall back to the background queue.
		s.mu.Unlock()
		return s.submitBackground(key)
	}
	for _, pending := range s.inter {
		if pending.key == key {
			s.mu.Unlock()
			return nil
		}
	}
	task.ctx, task.cancel = context.WithCancel(s.m.effective(nil))
	s.dropPendingBackgroundLocked(key)
	s.preemptBackgroundLocked(key, task.op)
	s.preemptCurrentLocked(key, task.op)
	s.inter = append(s.inter, task)
	s.mu.Unlock()
	s.wake()
	return nil
}

// submitInteractive runs run at top priority and waits for the result. If
// another interactive request arrives first, this one is preempted, re-queued
// and ErrSyncPreempted is returned.
func (s *scheduler) submitInteractive(ctx context.Context, key FolderKey, run func(context.Context) error) error {
	return s.submitInteractiveOp(ctx, key, "refresh", run)
}

func (s *scheduler) submitInteractiveOp(ctx context.Context, key FolderKey, op string, run func(context.Context) error) error {
	if ctx == nil {
		ctx = context.Background()
	}
	s.mu.Lock()
	if !s.ready {
		if s.stopped {
			s.mu.Unlock()
			return fmt.Errorf("manager is closed")
		}
		// No worker loop: run inline so callers (tests, CLI) still work. The
		// run is tracked so Close waits for it before releasing resources.
		s.wg.Add(1)
		s.mu.Unlock()
		defer s.wg.Done()
		return run(ctx)
	}
	if s.stopped {
		s.mu.Unlock()
		return fmt.Errorf("manager is closed")
	}
	task := &schedTask{
		class: syncInteractive,
		key:   key,
		op:    op,
		run:   run,
		done:  make(chan error, 1),
	}
	task.ctx, task.cancel = context.WithCancel(s.m.effective(nil))
	s.dropPendingBackgroundLocked(key)
	s.preemptBackgroundLocked(key, op)
	s.preemptCurrentLocked(key, op)
	s.inter = append(s.inter, task)
	s.mu.Unlock()
	s.wake()

	select {
	case err := <-task.done:
		if task.cancel != nil {
			task.cancel()
		}
		return err
	case <-ctx.Done():
		s.abandon(task)
		return ctx.Err()
	}
}

// drainPending fails any queued tasks when the scheduler stops so callers
// waiting on them are never left blocked.
func (s *scheduler) drainPending() {
	s.mu.Lock()
	pending := make([]*schedTask, 0, len(s.inter)+len(s.bg))
	pending = append(pending, s.inter...)
	pending = append(pending, s.bg...)
	s.inter = nil
	s.bg = nil
	for _, task := range pending {
		task.finished = true
	}
	s.mu.Unlock()
	for _, task := range pending {
		if task.done != nil {
			task.done <- fmt.Errorf("manager is closed")
			close(task.done)
		}
	}
}

// abandon removes a task whose caller is no longer waiting.
func (s *scheduler) abandon(task *schedTask) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running[task.key.AccountID] == task {
		task.preempted = true
		if task.cancel != nil {
			task.cancel()
		}
		return
	}
	for i := len(s.inter) - 1; i >= 0; i-- {
		if s.inter[i] == task {
			s.inter = append(s.inter[:i], s.inter[i+1:]...)
			task.finished = true
			if task.cancel != nil {
				task.cancel()
			}
			return
		}
	}
}
