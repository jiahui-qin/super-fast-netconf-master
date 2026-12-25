package datastore

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"lighty-go/internal/api"
	"lighty-go/internal/model"
)

func TestConcurrentSnapshotsAndWrites(t *testing.T) {
	f, s := newTestStore(t)
	ctx := context.Background()
	wantNoErr(t, s.Replace(ctx, model.SystemSession, model.Running, f.seedTree(t, "router-1", 32)))
	baselineKeys := make([]model.KeyValue, 32)
	for i := 0; i < 32; i++ {
		baselineKeys[i] = model.KeyValue{QName: f.ifaceName.QName, Value: f.pv(f.ifaceName, "eth"+itoa(uint64(i)))}
	}
	hostnames := map[string]bool{"router-1": true, "router-2": true, "router-3": true}

	var wg sync.WaitGroup
	errCh := make(chan error, 32)

	// Readers: lock-free snapshots must be internally consistent.
	for r := 0; r < 6; r++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 400; i++ {
				tr, err := s.Snapshot(model.Running)
				if err != nil {
					errCh <- err
					return
				}
				sys := tr.Root.Child(f.system.QName)
				if sys == nil {
					errCh <- fmt.Errorf("snapshot missing system")
					return
				}
				h := sys.Child(f.hostname.QName)
				if h == nil || !hostnames[h.Value.Str] {
					errCh <- fmt.Errorf("unexpected hostname %+v", h)
					return
				}
				ifaces := sys.Child(f.ifaceList.QName)
				if ifaces == nil || len(ifaces.Entries) < 32 {
					errCh <- fmt.Errorf("snapshot lost baseline interfaces: %+v", ifaces)
					return
				}
				for _, kv := range baselineKeys {
					e := ifaces.Entry([]model.KeyValue{kv})
					if e == nil || e.Child(f.mtu.QName) == nil || e.Child(f.mtu.QName).Value.Str != "1500" {
						errCh <- fmt.Errorf("baseline interface %v inconsistent", kv)
						return
					}
				}
				// Validate is also safe concurrently and sees a consistent tree.
				if i%50 == 0 {
					if err := s.Validate(ctx, model.Running); err != nil {
						errCh <- err
						return
					}
				}
			}
		}()
	}

	// Writer: modify hostname and add/remove an extra interface under COW.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 150; i++ {
			name := "router-2"
			switch i % 3 {
			case 1:
				name = "router-3"
			case 2:
				name = "router-1"
			}
			edits := []model.Edit{
				{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.hostname, name)},
				{Path: f.sysPath(f.ifaceStep("extra")), Op: model.OpMerge,
					Node: f.entry(f.ifaceList, f.leafLex(t, f.mtu, "1600"))},
			}
			if err := s.Edit(ctx, model.SessionID("1"), model.Running, edits, api.EditOptions{}); err != nil {
				errCh <- err
				return
			}
			if i%2 == 0 {
				if err := s.Edit(ctx, model.SessionID("1"), model.Running, []model.Edit{
					{Path: f.sysPath(f.ifaceStep("extra")), Op: model.OpRemove},
				}, api.EditOptions{}); err != nil {
					errCh <- err
					return
				}
			}
		}
	}()

	// Second writer: candidate edits, commits and discards.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 40; i++ {
			if err := s.DiscardChanges(ctx, model.SessionID("2")); err != nil {
				errCh <- err
				return
			}
			edits := []model.Edit{{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.hostname, "router-2")}}
			if err := s.Edit(ctx, model.SessionID("2"), model.Candidate, edits, api.EditOptions{}); err != nil {
				errCh <- err
				return
			}
			if err := s.Commit(ctx, model.SessionID("2")); err != nil {
				errCh <- err
				return
			}
		}
	}()

	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent error: %v", err)
	}
	// Final running tree is valid and retains all baseline interfaces.
	wantNoErr(t, s.Validate(ctx, model.Running))
	tr := snap(t, s, model.Running)
	ifaces := tr.Root.Child(f.system.QName).Child(f.ifaceList.QName)
	for _, kv := range baselineKeys {
		if ifaces.Entry([]model.KeyValue{kv}) == nil {
			t.Fatalf("baseline interface missing after concurrent run: %v", kv)
		}
	}
}

func TestConcurrentDistinctEditsSerialisedNoLostUpdate(t *testing.T) {
	f, s := newTestStore(t)
	ctx := context.Background()
	wantNoErr(t, s.Replace(ctx, model.SystemSession, model.Running, f.seedTree(t, "router-1", 0)))

	var wg sync.WaitGroup
	errCh := make(chan error, 16)
	for i := 0; i < 12; i++ {
		wg.Add(1)
		name := "eth" + itoa(uint64(i))
		go func() {
			defer wg.Done()
			edits := []model.Edit{{Path: f.sysPath(f.ifaceStep(name)), Op: model.OpMerge,
				Node: f.entry(f.ifaceList, f.leafLex(t, f.mtu, "1500"))}}
			if err := s.Edit(ctx, model.SessionID("w"), model.Running, edits, api.EditOptions{}); err != nil {
				errCh <- err
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent edit: %v", err)
	}
	tr := snap(t, s, model.Running)
	ifaces := tr.Root.Child(f.system.QName).Child(f.ifaceList.QName)
	if len(ifaces.Entries) != 12 {
		t.Fatalf("entries = %d, want 12 (lost update)", len(ifaces.Entries))
	}
}

func TestConcurrentSubscriptionsAndClose(t *testing.T) {
	f, s := newTestStore(t)
	ctx := context.Background()
	wantNoErr(t, s.Replace(ctx, model.SystemSession, model.Running, f.seedTree(t, "router-1", 2)))

	var wg sync.WaitGroup
	stop := make(chan struct{})
	errCh := make(chan error, 8)

	// Writer.
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			name := "router-1"
			if i%2 == 0 {
				name = "router-2"
			}
			if err := s.Edit(ctx, model.SystemSession, model.Running, []model.Edit{
				{Path: f.sysPath(step(f.hostname.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.hostname, name)},
			}, api.EditOptions{}); err != nil {
				errCh <- err
				return
			}
			if i > 300 {
				close(stop)
				return
			}
		}
	}()

	// Consumers that subscribe, read a bit, and close concurrently with publish.
	for c := 0; c < 4; c++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for k := 0; k < 30; k++ {
				var sub api.Subscription
				if id%2 == 0 {
					sub = s.Subscribe(4)
				} else {
					sub = s.SubscribePath(f.sysPath(step(f.ifaceList.QName)), 4)
				}
				select {
				case <-sub.Events():
				default:
				}
				sub.Close()
			}
		}(c)
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent subscription error: %v", err)
	}
}

func TestConcurrentLocksAndWrites(t *testing.T) {
	f, s := newTestStore(t)
	ctx := context.Background()
	wantNoErr(t, s.Replace(ctx, model.SystemSession, model.Running, f.seedTree(t, "router-1", 2)))

	var wg sync.WaitGroup
	for i := 0; i < 6; i++ {
		wg.Add(1)
		sess := model.SessionID("s" + itoa(uint64(i)))
		go func() {
			defer wg.Done()
			for k := 0; k < 40; k++ {
				if err := s.Lock(sess, model.Running); err != nil {
					// lock-denied is expected under contention.
					if model.AsError(err).Tag != model.TagLockDenied {
						t.Errorf("unexpected lock error: %v", err)
					}
					continue
				}
				_ = s.Edit(ctx, sess, model.Running, []model.Edit{
					{Path: f.sysPath(step(f.ratio.QName)), Op: model.OpMerge, Node: f.leafLex(t, f.ratio, "1.00")},
				}, api.EditOptions{})
				_ = s.Unlock(sess, model.Running)
				s.ReleaseSession(sess)
			}
		}()
	}
	wg.Wait()
	wantNoErr(t, s.Validate(ctx, model.Running))
	// All locks should be released.
	wantNoErr(t, s.Lock(model.SessionID("after"), model.Running))
	wantNoErr(t, s.Unlock(model.SessionID("after"), model.Running))
}
