package mail

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"merhabmail/internal/filter"
)

func newSchedulerTestManager(t *testing.T) *Manager {
	t.Helper()
	m := NewManager(context.Background(), nil, filter.New(), nil, 10, 64)
	m.sched.start()
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func TestSchedulerInteractivePreemptsBackground(t *testing.T) {
	m := newSchedulerTestManager(t)

	var bgRuns int32
	started := make(chan struct{}, 8)
	m.sched.mu.Lock()
	m.sched.bg = append(m.sched.bg, &schedTask{
		class: syncBackground,
		key:   FolderKey{AccountID: "a", Mailbox: "INBOX"},
		run: func(ctx context.Context) error {
			atomic.AddInt32(&bgRuns, 1)
			started <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		},
	})
	m.sched.mu.Unlock()
	m.sched.wake()

	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("background task did not start")
	}

	var interRuns int32
	err := m.sched.submitInteractive(context.Background(), FolderKey{AccountID: "a", Mailbox: "Archive"}, func(context.Context) error {
		atomic.AddInt32(&interRuns, 1)
		return nil
	})
	if err != nil {
		t.Fatalf("interactive returned %v", err)
	}
	if got := atomic.LoadInt32(&interRuns); got != 1 {
		t.Fatalf("interactive runs = %d, want 1", got)
	}

	// The interrupted background task is re-queued and resumes afterwards.
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("background task did not resume after interactive work")
	}
	if got := atomic.LoadInt32(&bgRuns); got < 2 {
		t.Fatalf("background runs = %d, want >= 2", got)
	}
}

func TestSchedulerInteractivePreemptsAllAccountsAndPausesBackground(t *testing.T) {
	m := newSchedulerTestManager(t)
	started := make(chan string, 16)
	resume := make(chan struct{})
	backgroundCancelled := make(chan string, 4)
	m.sched.mu.Lock()
	for _, accountID := range []string{"a", "b", "c"} {
		accountID := accountID
		m.sched.bg = append(m.sched.bg, &schedTask{
			class: syncBackground,
			key:   FolderKey{AccountID: accountID, Mailbox: "INBOX"},
			run: func(ctx context.Context) error {
				started <- accountID
				<-ctx.Done()
				backgroundCancelled <- accountID
				return ctx.Err()
			},
		})
	}
	m.sched.mu.Unlock()
	m.sched.wake()

	seen := map[string]bool{}
	for len(seen) < 3 {
		select {
		case accountID := <-started:
			seen[accountID] = true
		case <-time.After(2 * time.Second):
			t.Fatal("background tasks did not occupy all scheduler slots")
		}
	}

	interactiveStarted := make(chan struct{})
	interactiveDone := make(chan error, 1)
	go func() {
		interactiveDone <- m.sched.submitInteractive(context.Background(), FolderKey{AccountID: "d", Mailbox: "INBOX"}, func(context.Context) error {
			close(interactiveStarted)
			<-resume
			return nil
		})
	}()

	select {
	case <-interactiveStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("interactive task did not preempt background tasks on other accounts")
	}
	cancelled := map[string]bool{}
	for len(cancelled) < 3 {
		select {
		case accountID := <-backgroundCancelled:
			cancelled[accountID] = true
		case <-time.After(2 * time.Second):
			t.Fatal("background tasks were not cancelled")
		}
	}
	select {
	case accountID := <-started:
		t.Fatalf("background task for account %s started while interactive work was running", accountID)
	case <-time.After(100 * time.Millisecond):
	}

	close(resume)
	if err := <-interactiveDone; err != nil {
		t.Fatalf("interactive task returned %v", err)
	}
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("background work did not resume after interactive work completed")
	}
}

func TestSchedulerNewInteractivePreemptsPrevious(t *testing.T) {
	m := newSchedulerTestManager(t)

	firstStarted := make(chan struct{}, 8)
	firstDone := make(chan error, 1)
	go func() {
		firstDone <- m.sched.submitInteractive(context.Background(), FolderKey{AccountID: "a", Mailbox: "INBOX"}, func(ctx context.Context) error {
			firstStarted <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		})
	}()

	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("first interactive task did not start")
	}

	var secondRuns int32
	if err := m.sched.submitInteractive(context.Background(), FolderKey{AccountID: "a", Mailbox: "Archive"}, func(context.Context) error {
		atomic.AddInt32(&secondRuns, 1)
		return nil
	}); err != nil {
		t.Fatalf("second interactive returned %v", err)
	}
	if got := atomic.LoadInt32(&secondRuns); got != 1 {
		t.Fatalf("second interactive runs = %d, want 1", got)
	}

	select {
	case err := <-firstDone:
		if !errors.Is(err, ErrSyncPreempted) {
			t.Fatalf("first interactive error = %v, want ErrSyncPreempted", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first interactive did not return after preemption")
	}

	// The preempted request is re-queued and runs again afterwards.
	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("preempted interactive task did not resume")
	}
}

func TestSchedulerSameFolderRequestSupersedes(t *testing.T) {
	m := newSchedulerTestManager(t)

	var firstRuns int32
	firstStarted := make(chan struct{}, 8)
	firstDone := make(chan error, 1)
	go func() {
		firstDone <- m.sched.submitInteractive(context.Background(), FolderKey{AccountID: "a", Mailbox: "INBOX"}, func(ctx context.Context) error {
			atomic.AddInt32(&firstRuns, 1)
			firstStarted <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		})
	}()

	select {
	case <-firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("first interactive task did not start")
	}

	if err := m.sched.submitInteractive(context.Background(), FolderKey{AccountID: "a", Mailbox: "INBOX"}, func(context.Context) error {
		return nil
	}); err != nil {
		t.Fatalf("same-folder interactive returned %v", err)
	}

	select {
	case err := <-firstDone:
		if !errors.Is(err, ErrSyncPreempted) {
			t.Fatalf("first interactive error = %v, want ErrSyncPreempted", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first interactive did not return after preemption")
	}

	// A same-folder request supersedes the old one instead of re-running it.
	select {
	case <-firstStarted:
		t.Fatal("superseded same-folder task should not resume")
	case <-time.After(150 * time.Millisecond):
	}
	if got := atomic.LoadInt32(&firstRuns); got != 1 {
		t.Fatalf("first interactive runs = %d, want 1", got)
	}
}

func TestSchedulerDifferentOpSameFolderResumes(t *testing.T) {
	m := newSchedulerTestManager(t)

	key := FolderKey{AccountID: "a", Mailbox: "INBOX"}
	var fetchRuns int32
	fetchStarted := make(chan struct{}, 8)
	fetchDone := make(chan error, 1)
	go func() {
		fetchDone <- m.sched.submitInteractiveOp(context.Background(), key, "fetch_all", func(ctx context.Context) error {
			atomic.AddInt32(&fetchRuns, 1)
			fetchStarted <- struct{}{}
			<-ctx.Done()
			return ctx.Err()
		})
	}()

	select {
	case <-fetchStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("fetch_all task did not start")
	}

	if err := m.sched.submitInteractiveOp(context.Background(), key, "refresh", func(context.Context) error {
		return nil
	}); err != nil {
		t.Fatalf("refresh interactive returned %v", err)
	}

	select {
	case err := <-fetchDone:
		if !errors.Is(err, ErrSyncPreempted) {
			t.Fatalf("fetch_all error = %v, want ErrSyncPreempted", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("fetch_all did not return after preemption")
	}

	// A different operation on the same folder must resume, not be dropped.
	select {
	case <-fetchStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("preempted fetch_all did not resume")
	}
	if got := atomic.LoadInt32(&fetchRuns); got < 2 {
		t.Fatalf("fetch_all runs = %d, want >= 2", got)
	}
}

func TestSchedulerInteractiveDropsMatchingQueuedBackground(t *testing.T) {
	m := newSchedulerTestManager(t)

	blockingStarted := make(chan struct{}, 4)
	var queuedRuns int32
	m.sched.mu.Lock()
	m.sched.bg = append(m.sched.bg,
		&schedTask{
			class: syncBackground,
			key:   FolderKey{AccountID: "a", Mailbox: "INBOX"},
			run: func(ctx context.Context) error {
				blockingStarted <- struct{}{}
				<-ctx.Done()
				return ctx.Err()
			},
		},
		&schedTask{
			class: syncBackground,
			key:   FolderKey{AccountID: "a", Mailbox: "Archive"},
			run: func(context.Context) error {
				atomic.AddInt32(&queuedRuns, 1)
				return nil
			},
		},
	)
	m.sched.mu.Unlock()
	m.sched.wake()

	select {
	case <-blockingStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("blocking background task did not start")
	}

	if err := m.sched.submitInteractive(context.Background(), FolderKey{AccountID: "a", Mailbox: "Archive"}, func(context.Context) error {
		return nil
	}); err != nil {
		t.Fatalf("interactive returned %v", err)
	}
	if got := atomic.LoadInt32(&queuedRuns); got != 0 {
		t.Fatalf("queued background runs = %d, want 0 (dropped)", got)
	}
}

func TestSchedulerRunsDifferentAccountsConcurrently(t *testing.T) {
	m := newSchedulerTestManager(t)
	started := make(chan string, 2)
	m.sched.mu.Lock()
	for _, key := range []FolderKey{
		{AccountID: "a", Mailbox: "INBOX"},
		{AccountID: "b", Mailbox: "INBOX"},
	} {
		key := key
		m.sched.bg = append(m.sched.bg, &schedTask{
			class: syncBackground,
			key:   key,
			run: func(ctx context.Context) error {
				started <- key.AccountID
				<-ctx.Done()
				return ctx.Err()
			},
		})
	}
	m.sched.mu.Unlock()
	m.sched.wake()

	seen := map[string]bool{}
	for len(seen) < 2 {
		select {
		case account := <-started:
			seen[account] = true
		case <-time.After(2 * time.Second):
			t.Fatalf("accounts did not run concurrently: %v", seen)
		}
	}
}
