package service

import (
	"context"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ygrpc/protodb"
	"github.com/ygrpc/protodb/sqldb"
	"google.golang.org/protobuf/proto"
)

func TestBroadcastAsyncBoundedConcurrencyAndShutdown(t *testing.T) {
	broadcaster := newTestBroadcaster()
	broadcaster.SetAsyncConcurrency(2)

	var active atomic.Int32
	var maxActive atomic.Int32
	var completed atomic.Int32

	cancel := broadcaster.RegisterBroadcast("User", func(http.Header, sqldb.DB, *protodb.CrudReq, proto.Message, proto.Message) {
		cur := active.Add(1)
		for {
			prev := maxActive.Load()
			if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
				break
			}
		}
		time.Sleep(15 * time.Millisecond)
		active.Add(-1)
		completed.Add(1)
	})
	defer cancel()

	for i := 0; i < 6; i++ {
		broadcaster.BroadcastAsync(nil, nil, testBroadcastReq("User", protodb.CrudReqCode_INSERT), nil, nil)
	}

	ctx, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	if err := broadcaster.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if got := completed.Load(); got != 6 {
		t.Fatalf("completed=%d, want 6", got)
	}
	if got := maxActive.Load(); got > 2 {
		t.Fatalf("maxActive=%d, want <= 2", got)
	}
}

func TestBroadcastShutdownStopsNewAsyncAndNoWaitGroupRace(t *testing.T) {
	broadcaster := newTestBroadcaster()
	broadcaster.SetAsyncConcurrency(4)

	var calls atomic.Int64
	cancel := broadcaster.RegisterBroadcast("User", func(http.Header, sqldb.DB, *protodb.CrudReq, proto.Message, proto.Message) {
		time.Sleep(2 * time.Millisecond)
		calls.Add(1)
	})
	defer cancel()

	var submitWG sync.WaitGroup
	for i := 0; i < 8; i++ {
		submitWG.Add(1)
		go func() {
			defer submitWG.Done()
			for j := 0; j < 25; j++ {
				broadcaster.BroadcastAsync(nil, nil, testBroadcastReq("User", protodb.CrudReqCode_INSERT), nil, nil)
			}
		}()
	}

	time.Sleep(5 * time.Millisecond)
	ctx, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	if err := broadcaster.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	submitWG.Wait()

	afterShutdown := calls.Load()
	broadcaster.BroadcastAsync(nil, nil, testBroadcastReq("User", protodb.CrudReqCode_INSERT), nil, nil)
	time.Sleep(10 * time.Millisecond)
	if got := calls.Load(); got != afterShutdown {
		t.Fatalf("BroadcastAsync after Shutdown ran: got %d, want %d", got, afterShutdown)
	}
}

func TestSetAsyncConcurrencyAfterFirstBroadcastIsIgnored(t *testing.T) {
	broadcaster := newTestBroadcaster()
	broadcaster.SetAsyncConcurrency(1)

	started := make(chan struct{}, 2)
	release := make(chan struct{})
	var active atomic.Int32
	var maxActive atomic.Int32
	cancel := broadcaster.RegisterBroadcast("User", func(http.Header, sqldb.DB, *protodb.CrudReq, proto.Message, proto.Message) {
		cur := active.Add(1)
		for {
			prev := maxActive.Load()
			if cur <= prev || maxActive.CompareAndSwap(prev, cur) {
				break
			}
		}
		started <- struct{}{}
		<-release
		active.Add(-1)
	})
	defer cancel()

	broadcaster.BroadcastAsync(nil, nil, testBroadcastReq("User", protodb.CrudReqCode_INSERT), nil, nil)
	<-started
	broadcaster.SetAsyncConcurrency(2)

	submitted := make(chan struct{})
	go func() {
		broadcaster.BroadcastAsync(nil, nil, testBroadcastReq("User", protodb.CrudReqCode_INSERT), nil, nil)
		close(submitted)
	}()
	select {
	case <-started:
		t.Fatal("broadcast started concurrently after attempted limit change")
	case <-time.After(20 * time.Millisecond):
	}
	if got := maxActive.Load(); got != 1 {
		t.Fatalf("maxActive=%d, want 1", got)
	}

	close(release)
	<-submitted
	ctx, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	if err := broadcaster.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
}

func TestBroadcastAsyncDropWhenFull(t *testing.T) {
	broadcaster := newTestBroadcaster()
	broadcaster.SetAsyncConcurrency(1)
	broadcaster.SetAsyncDropWhenFull(true)

	started := make(chan struct{})
	release := make(chan struct{})
	var calls atomic.Int32
	cancel := broadcaster.RegisterBroadcast("User", func(http.Header, sqldb.DB, *protodb.CrudReq, proto.Message, proto.Message) {
		if calls.Add(1) == 1 {
			close(started)
			<-release
		}
	})
	defer cancel()

	broadcaster.BroadcastAsync(nil, nil, testBroadcastReq("User", protodb.CrudReqCode_INSERT), nil, nil)
	<-started

	done := make(chan struct{})
	go func() {
		broadcaster.BroadcastAsync(nil, nil, testBroadcastReq("User", protodb.CrudReqCode_INSERT), nil, nil)
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("BroadcastAsync blocked when dropWhenFull=true")
	}

	close(release)
	ctx, stop := context.WithTimeout(context.Background(), 2*time.Second)
	defer stop()
	if err := broadcaster.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("calls=%d, want 1 (second event should have been dropped)", got)
	}
}
