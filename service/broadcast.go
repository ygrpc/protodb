package service

import (
	"context"
	"log"
	"net/http"
	"reflect"
	"runtime/debug"
	"sync"
	"sync/atomic"

	"github.com/puzpuzpuz/xsync/v4"
	"github.com/ygrpc/protodb"
	"github.com/ygrpc/protodb/sqldb"
	"google.golang.org/protobuf/proto"
)

// TfnCrudBroadcastHandler handles CRUD broadcasts.
// Async broadcasts pass cloned request/response messages, but db is the
// original executor kept for API compatibility and may be transaction-bound.
type TfnCrudBroadcastHandler func(meta http.Header, db sqldb.DB, req *protodb.CrudReq, reqMsg proto.Message, respMsg proto.Message)

type crudBroadcastRegistration struct {
	id uint64
	fn TfnCrudBroadcastHandler
}

const defaultBroadcastAsyncConcurrency = 128

type TcrudBroadcaster struct {
	// msgName => registrations
	fnCrudBroadcastMap *xsync.Map[string, []crudBroadcastRegistration]
	// crudCode => {msgName => registrations}
	fnCrudBroadcastByCodeMap *xsync.Map[protodb.CrudReqCode, *xsync.Map[string, []crudBroadcastRegistration]]

	asyncMu           sync.RWMutex
	asyncConfigured   bool
	asyncDropWhenFull bool
	asyncClosed       bool
	asyncClosedCh     chan struct{}
	asyncSem          chan struct{}
	asyncWG           sync.WaitGroup
}

type crudBroadcastEvent struct {
	meta    http.Header
	db      sqldb.DB
	req     *protodb.CrudReq
	reqMsg  proto.Message
	respMsg proto.Message
	// handlers is captured when the CRUD succeeds, before Commit can delay delivery.
	handlers []TfnCrudBroadcastHandler
}

var GlobalCrudBroadcaster *TcrudBroadcaster = &TcrudBroadcaster{
	fnCrudBroadcastMap:       xsync.NewMap[string, []crudBroadcastRegistration](),
	fnCrudBroadcastByCodeMap: xsync.NewMap[protodb.CrudReqCode, *xsync.Map[string, []crudBroadcastRegistration]](),
}

var nextCrudBroadcastRegistrationID atomic.Uint64

// RegisterBroadcastByCode registers a handler for one table and CRUD code.
// 返回的取消函数按注册 ID 精确注销，可安全区分同一代码位置创建的不同闭包。
func (this *TcrudBroadcaster) RegisterBroadcastByCode(msgName string, crudCode protodb.CrudReqCode, fnCrudBroadcastHandler TfnCrudBroadcastHandler) func() {
	if fnCrudBroadcastHandler == nil {
		return func() {}
	}

	msgFnMaps, _ := this.fnCrudBroadcastByCodeMap.LoadOrStore(crudCode, xsync.NewMap[string, []crudBroadcastRegistration]())
	registration := crudBroadcastRegistration{
		id: nextCrudBroadcastRegistrationID.Add(1),
		fn: fnCrudBroadcastHandler,
	}
	msgFnMaps.Compute(msgName, func(oldValue []crudBroadcastRegistration, loaded bool) ([]crudBroadcastRegistration, xsync.ComputeOp) {
		return appendCrudBroadcastRegistration(oldValue, registration), xsync.UpdateOp
	})

	return func() {
		this.unregisterBroadcastByCodeID(msgName, crudCode, registration.id)
	}
}

// UnregisterBroadcastByCode removes one handler registered for a table and CRUD code.
// Deprecated: use the cancel function returned by RegisterBroadcastByCode for exact removal.
// Function-pointer comparison cannot distinguish distinct closures created at the same code site.
func (this *TcrudBroadcaster) UnregisterBroadcastByCode(msgName string, crudCode protodb.CrudReqCode, fnCrudBroadcastHandler TfnCrudBroadcastHandler) {
	msgFnMaps, ok := this.fnCrudBroadcastByCodeMap.Load(crudCode)
	if !ok {
		return
	}
	msgFnMaps.Compute(msgName, func(oldValue []crudBroadcastRegistration, loaded bool) ([]crudBroadcastRegistration, xsync.ComputeOp) {
		if !loaded {
			return oldValue, xsync.CancelOp
		}
		for i, registration := range oldValue {
			if sameCrudBroadcastHandler(registration.fn, fnCrudBroadcastHandler) {
				return deleteCrudBroadcastRegistration(oldValue, i)
			}
		}
		return oldValue, xsync.CancelOp
	})
}

func (this *TcrudBroadcaster) unregisterBroadcastByCodeID(msgName string, crudCode protodb.CrudReqCode, id uint64) {
	msgFnMaps, ok := this.fnCrudBroadcastByCodeMap.Load(crudCode)
	if !ok {
		return
	}
	msgFnMaps.Compute(msgName, func(oldValue []crudBroadcastRegistration, loaded bool) ([]crudBroadcastRegistration, xsync.ComputeOp) {
		if !loaded {
			return oldValue, xsync.CancelOp
		}
		for i, registration := range oldValue {
			if registration.id == id {
				return deleteCrudBroadcastRegistration(oldValue, i)
			}
		}
		return oldValue, xsync.CancelOp
	})
}

// RegisterBroadcast registers a handler for all CRUD codes on one table.
// 返回的取消函数按注册 ID 精确注销，可安全区分同一代码位置创建的不同闭包。
func (this *TcrudBroadcaster) RegisterBroadcast(msgName string, fnCrudBroadcastHandler TfnCrudBroadcastHandler) func() {
	if fnCrudBroadcastHandler == nil {
		return func() {}
	}

	registration := crudBroadcastRegistration{
		id: nextCrudBroadcastRegistrationID.Add(1),
		fn: fnCrudBroadcastHandler,
	}
	this.fnCrudBroadcastMap.Compute(msgName, func(oldValue []crudBroadcastRegistration, loaded bool) ([]crudBroadcastRegistration, xsync.ComputeOp) {
		return appendCrudBroadcastRegistration(oldValue, registration), xsync.UpdateOp
	})

	return func() {
		this.unregisterBroadcastID(msgName, registration.id)
	}
}

// UnregisterBroadcast removes one handler registered for all CRUD codes on a table.
// Deprecated: use the cancel function returned by RegisterBroadcast for exact removal.
// Function-pointer comparison cannot distinguish distinct closures created at the same code site.
func (this *TcrudBroadcaster) UnregisterBroadcast(msgName string, fnCrudBroadcastHandler TfnCrudBroadcastHandler) {
	this.fnCrudBroadcastMap.Compute(msgName, func(oldValue []crudBroadcastRegistration, loaded bool) ([]crudBroadcastRegistration, xsync.ComputeOp) {
		if !loaded {
			return oldValue, xsync.CancelOp
		}
		for i, registration := range oldValue {
			if sameCrudBroadcastHandler(registration.fn, fnCrudBroadcastHandler) {
				return deleteCrudBroadcastRegistration(oldValue, i)
			}
		}
		return oldValue, xsync.CancelOp
	})
}

func (this *TcrudBroadcaster) unregisterBroadcastID(msgName string, id uint64) {
	this.fnCrudBroadcastMap.Compute(msgName, func(oldValue []crudBroadcastRegistration, loaded bool) ([]crudBroadcastRegistration, xsync.ComputeOp) {
		if !loaded {
			return oldValue, xsync.CancelOp
		}
		for i, registration := range oldValue {
			if registration.id == id {
				return deleteCrudBroadcastRegistration(oldValue, i)
			}
		}
		return oldValue, xsync.CancelOp
	})
}

// Broadcast runs matching handlers synchronously and isolates handler panics.
func (this *TcrudBroadcaster) Broadcast(meta http.Header, db sqldb.DB, req *protodb.CrudReq, reqMsg proto.Message, respMsg proto.Message) {
	fns := this.crudBroadcastHandlers(req)
	broadcastCrudReq(fns, meta, db, req, reqMsg, respMsg)
}

// BroadcastAsync snapshots mutable event data before invoking handlers in a goroutine.
func (this *TcrudBroadcaster) BroadcastAsync(meta http.Header, db sqldb.DB, req *protodb.CrudReq, reqMsg proto.Message, respMsg proto.Message) {
	if this.isAsyncClosed() {
		return
	}
	fns := this.crudBroadcastHandlers(req)
	if len(fns) == 0 {
		return
	}
	event := snapshotCrudBroadcastEvent(meta, db, req, reqMsg, respMsg)
	event.handlers = fns
	this.broadcastEventsAsync([]crudBroadcastEvent{event})
}

// SetAsyncConcurrency configures the maximum number of concurrent async broadcast goroutines.
// Configure it before the first async broadcast; later calls are ignored. A limit <= 0
// disables concurrency bounding; the default is 128.
func (this *TcrudBroadcaster) SetAsyncConcurrency(limit int) {
	this.asyncMu.Lock()
	defer this.asyncMu.Unlock()
	if this.asyncClosedCh != nil {
		log.Printf("cannot change CRUD broadcast async concurrency after broadcasts have started")
		return
	}
	this.asyncConfigured = true
	if limit <= 0 {
		this.asyncSem = nil
		return
	}
	this.asyncSem = make(chan struct{}, limit)
}

// SetAsyncDropWhenFull controls overflow behavior when async concurrency is saturated.
// When false (default), callers wait for a slot (unblocked immediately on Shutdown).
// When true, new async broadcasts are dropped immediately with a log warning instead of blocking.
func (this *TcrudBroadcaster) SetAsyncDropWhenFull(drop bool) {
	this.asyncMu.Lock()
	this.asyncDropWhenFull = drop
	this.asyncMu.Unlock()
}

func (this *TcrudBroadcaster) isAsyncClosed() bool {
	this.asyncMu.RLock()
	closed := this.asyncClosed
	this.asyncMu.RUnlock()
	return closed
}

func (this *TcrudBroadcaster) acquireAsyncSubmit() (sem chan struct{}, closedCh <-chan struct{}, dropWhenFull bool, ok bool) {
	this.asyncMu.RLock()
	if this.asyncClosed {
		this.asyncMu.RUnlock()
		return nil, nil, false, false
	}
	if this.asyncConfigured && this.asyncClosedCh != nil {
		sem = this.asyncSem
		closedCh = this.asyncClosedCh
		dropWhenFull = this.asyncDropWhenFull
		this.asyncWG.Add(1)
		this.asyncMu.RUnlock()
		return sem, closedCh, dropWhenFull, true
	}
	this.asyncMu.RUnlock()

	this.asyncMu.Lock()
	if this.asyncClosed {
		this.asyncMu.Unlock()
		return nil, nil, false, false
	}
	if !this.asyncConfigured {
		this.asyncConfigured = true
		this.asyncSem = make(chan struct{}, defaultBroadcastAsyncConcurrency)
	}
	if this.asyncClosedCh == nil {
		this.asyncClosedCh = make(chan struct{})
	}
	sem = this.asyncSem
	closedCh = this.asyncClosedCh
	dropWhenFull = this.asyncDropWhenFull
	this.asyncWG.Add(1)
	this.asyncMu.Unlock()
	return sem, closedCh, dropWhenFull, true
}

// Wait blocks until all currently tracked async broadcasts complete.
// Callers must not invoke BroadcastAsync concurrently with Wait; use Shutdown for graceful draining.
func (this *TcrudBroadcaster) Wait() {
	this.asyncWG.Wait()
}

// Shutdown stops accepting new async broadcasts, unblocks any callers waiting on the
// concurrency semaphore, and waits for in-flight async broadcasts to drain or returns ctx.Err().
func (this *TcrudBroadcaster) Shutdown(ctx context.Context) error {
	this.asyncMu.Lock()
	if !this.asyncClosed {
		this.asyncClosed = true
		if this.asyncClosedCh == nil {
			this.asyncClosedCh = make(chan struct{})
		}
		close(this.asyncClosedCh)
	}
	this.asyncMu.Unlock()

	if ctx == nil {
		this.asyncWG.Wait()
		return nil
	}
	done := make(chan struct{})
	go func() {
		this.asyncWG.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// broadcastEventsAsync invokes snapshotted events in order in one bounded goroutine.
func (this *TcrudBroadcaster) broadcastEventsAsync(events []crudBroadcastEvent) {
	if len(events) == 0 {
		return
	}

	sem, closedCh, dropWhenFull, ok := this.acquireAsyncSubmit()
	if !ok {
		return
	}
	if sem != nil {
		if dropWhenFull {
			select {
			case sem <- struct{}{}:
			default:
				this.asyncWG.Done()
				log.Printf("crud broadcast async concurrency full, dropping %d event(s)", len(events))
				return
			}
		} else {
			select {
			case sem <- struct{}{}:
			case <-closedCh:
				this.asyncWG.Done()
				return
			}
		}
	}
	go func() {
		defer this.asyncWG.Done()
		if sem != nil {
			defer func() { <-sem }()
		}
		for _, event := range events {
			broadcastCrudReq(event.handlers, event.meta, event.db, event.req, event.reqMsg, event.respMsg)
		}
	}()
}

// crudBroadcastHandlers returns a stable handler list for the request table and code.
func (this *TcrudBroadcaster) crudBroadcastHandlers(req *protodb.CrudReq) []TfnCrudBroadcastHandler {
	if req == nil {
		return nil
	}

	fns := make([]TfnCrudBroadcastHandler, 0)
	if registrations, ok := this.fnCrudBroadcastMap.Load(req.TableName); ok {
		for _, registration := range registrations {
			fns = append(fns, registration.fn)
		}
	}
	msgMaps, ok := this.fnCrudBroadcastByCodeMap.Load(req.Code)
	if !ok {
		return fns
	}
	registrations, ok := msgMaps.Load(req.TableName)
	if !ok {
		return fns
	}
	for _, registration := range registrations {
		fns = append(fns, registration.fn)
	}
	return fns
}

// broadcastCrudReq invokes handlers one by one so one panic cannot stop later handlers.
func broadcastCrudReq(fns []TfnCrudBroadcastHandler, meta http.Header, db sqldb.DB, req *protodb.CrudReq, reqMsg proto.Message, respMsg proto.Message) {
	for _, fn := range fns {
		callCrudBroadcastHandler(fn, meta, db, req, reqMsg, respMsg)
	}
}

// callCrudBroadcastHandler isolates handler panics and continues later handlers.
func callCrudBroadcastHandler(fn TfnCrudBroadcastHandler, meta http.Header, db sqldb.DB, req *protodb.CrudReq, reqMsg proto.Message, respMsg proto.Message) {
	if fn == nil {
		return
	}
	defer func() {
		if recovered := recover(); recovered != nil {
			log.Printf("protodb: crud broadcast handler panic: %v\n%s", recovered, debug.Stack())
		}
	}()

	fn(meta, db, req, reqMsg, respMsg)
}

// snapshotCrudBroadcastEvent deep-copies mutable event data before async delivery.
func snapshotCrudBroadcastEvent(meta http.Header, db sqldb.DB, req *protodb.CrudReq, reqMsg proto.Message, respMsg proto.Message) crudBroadcastEvent {
	return crudBroadcastEvent{
		meta:    cloneHTTPHeader(meta),
		db:      db,
		req:     cloneCrudReq(req),
		reqMsg:  cloneProtoMessage(reqMsg),
		respMsg: cloneProtoMessage(respMsg),
	}
}

// cloneHTTPHeader copies the header map and value slices for async handlers.
func cloneHTTPHeader(meta http.Header) http.Header {
	if meta == nil {
		return nil
	}
	return meta.Clone()
}

// cloneCrudReq deep-copies the CRUD request, including byte slices and repeated fields.
func cloneCrudReq(req *protodb.CrudReq) *protodb.CrudReq {
	if req == nil {
		return nil
	}
	return proto.Clone(req).(*protodb.CrudReq)
}

// cloneProtoMessage deep-copies arbitrary protobuf messages when present.
func cloneProtoMessage(msg proto.Message) proto.Message {
	if msg == nil {
		return nil
	}
	return proto.Clone(msg)
}

func appendCrudBroadcastRegistration(registrations []crudBroadcastRegistration, registration crudBroadcastRegistration) []crudBroadcastRegistration {
	next := make([]crudBroadcastRegistration, 0, len(registrations)+1)
	next = append(next, registrations...)
	next = append(next, registration)
	return next
}

func deleteCrudBroadcastRegistration(registrations []crudBroadcastRegistration, idx int) ([]crudBroadcastRegistration, xsync.ComputeOp) {
	next := make([]crudBroadcastRegistration, 0, len(registrations)-1)
	next = append(next, registrations[:idx]...)
	next = append(next, registrations[idx+1:]...)
	if len(next) == 0 {
		return nil, xsync.DeleteOp
	}
	return next, xsync.UpdateOp
}

// sameCrudBroadcastHandler compares function identity because functions are not comparable.
func sameCrudBroadcastHandler(left, right TfnCrudBroadcastHandler) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return reflect.ValueOf(left).Pointer() == reflect.ValueOf(right).Pointer()
}
