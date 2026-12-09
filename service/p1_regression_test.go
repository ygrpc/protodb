package service

import (
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ygrpc/protodb"
	"github.com/ygrpc/protodb/sqldb"
	"google.golang.org/protobuf/proto"
)

func TestHandleCrudRejectsNilRequestAndUnsupportedResultType(t *testing.T) {
	if _, err := HandleCrud(nil, nil, nil, nil, nil); err == nil {
		t.Fatal("HandleCrud should reject nil request")
	}
	_, _, err := executeCrud(nil, nil, &protodb.CrudReq{
		Code:       protodb.CrudReqCode_INSERT,
		ResultType: protodb.CrudResultType_OldMsgAndNewMsg,
	}, nil, nil)
	if err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Fatalf("executeCrud error = %v, want unsupported result type", err)
	}
}

func TestHandleQueryRejectsNilInputs(t *testing.T) {
	if err := HandleQuery(nil, nil, nil, nil, nil); err == nil {
		t.Fatal("HandleQuery should reject nil request")
	}
	if err := HandleQuery(nil, nil, &protodb.QueryReq{}, nil, nil); err == nil {
		t.Fatal("HandleQuery should reject nil database resolver")
	}
	if err := HandleQuery(nil, nil, &protodb.QueryReq{}, func(http.Header, string, string, bool) (sqldb.DB, error) { return nil, nil }, nil); err == nil {
		t.Fatal("HandleQuery should reject nil response sender")
	}
}

func TestTruncateUTF8BytesDoesNotSplitRune(t *testing.T) {
	got := truncateUTF8Bytes("ab中文cd", 5)
	if got != "ab中" {
		t.Fatalf("truncateUTF8Bytes = %q, want %q", got, "ab中")
	}
	if got := truncateUTF8Bytes("abc", 0); got != "abc" {
		t.Fatalf("maxLen=0 should disable truncation, got %q", got)
	}
}

func TestBroadcastCancelExactlyRemovesOneSameSiteClosure(t *testing.T) {
	broadcaster := newTestBroadcaster()
	var calls atomic.Int64
	cancels := make([]func(), 0, 2)
	for i := 0; i < 2; i++ {
		cancels = append(cancels, broadcaster.RegisterBroadcast("User", func(http.Header, sqldb.DB, *protodb.CrudReq, proto.Message, proto.Message) {
			calls.Add(1)
		}))
	}
	cancels[0]()
	broadcaster.Broadcast(nil, nil, testBroadcastReq("User", protodb.CrudReqCode_INSERT), nil, nil)
	if got := calls.Load(); got != 1 {
		t.Fatalf("calls=%d, want exactly one remaining handler", got)
	}
}

func TestBroadcastConcurrentRegisterUnregister(t *testing.T) {
	broadcaster := newTestBroadcaster()
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				cancel := broadcaster.RegisterBroadcast("User", func(http.Header, sqldb.DB, *protodb.CrudReq, proto.Message, proto.Message) {})
				_ = broadcaster.crudBroadcastHandlers(testBroadcastReq("User", protodb.CrudReqCode_INSERT))
				cancel()
			}
		}()
	}
	wg.Wait()
}

func TestConstructorCopiesPermissionMaps(t *testing.T) {
	crudPerms := map[string]TfnProtodbCrudPermission{}
	queryPerms := map[string]TfnTableQueryPermission{}
	srv := NewTconnectrpcProtoDbSrvHandlerImpl(nil, crudPerms, queryPerms)
	crudPerms["User"] = func(http.Header, string, protodb.CrudReqCode, sqldb.DB, proto.Message) error { return nil }
	queryPerms["User"] = func(http.Header, string, string, sqldb.DB, proto.Message) (string, []any, error) { return "", nil, nil }
	if _, ok := srv.fnCrudPermissionMap["User"]; ok {
		t.Fatal("crud permission map was not copied")
	}
	if _, ok := srv.fnTableQueryPermissionMap["User"]; ok {
		t.Fatal("table query permission map was not copied")
	}
}
