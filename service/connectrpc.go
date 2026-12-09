package service

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"unicode/utf8"

	"connectrpc.com/connect"
	"github.com/ygrpc/protodb"
)

type TconnectrpcProtoDbSrvHandlerImpl struct {
	protodb.UnimplementedProtoDbSrvHandler
	FnGetDb TfnProtodbGetDb

	// proto.message name => fn
	// must set for every protodb message, if no fn for a message, set to nil
	fnCrudPermissionMap map[string]TfnProtodbCrudPermission

	// table name => fn
	// must set for every table, if no fn for a table, set to nil
	fnTableQueryPermissionMap map[string]TfnTableQueryPermission
}

// NewTconnectrpcProtoDbSrvHandlerImpl create new ProtoDbSrvHandler impl in connectrpc
func NewTconnectrpcProtoDbSrvHandlerImpl(fnGetCrudDb TfnProtodbGetDb, fnCrudPermission map[string]TfnProtodbCrudPermission,
	fnTableQueryPermission map[string]TfnTableQueryPermission) *TconnectrpcProtoDbSrvHandlerImpl {
	// set default value
	if fnGetCrudDb == nil {
		fnGetCrudDb = FnProtodbGetDbEmpty
	}
	if fnCrudPermission == nil {
		fnCrudPermission = make(map[string]TfnProtodbCrudPermission)
	}
	if fnTableQueryPermission == nil {
		fnTableQueryPermission = make(map[string]TfnTableQueryPermission)
	}
	return &TconnectrpcProtoDbSrvHandlerImpl{
		FnGetDb:                   fnGetCrudDb,
		fnCrudPermissionMap:       copyCrudPermissionMap(fnCrudPermission),
		fnTableQueryPermissionMap: copyTableQueryPermissionMap(fnTableQueryPermission),
	}
}

func (this *TconnectrpcProtoDbSrvHandlerImpl) Crud(ctx context.Context, req *connect.Request[protodb.CrudReq]) (resp *connect.Response[protodb.CrudResp], err error) {
	if req == nil || req.Msg == nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("crud request is nil"))
	}
	meta := req.Header()
	CrudMsg := req.Msg

	fnCrudPermission := this.fnCrudPermissionMap[CrudMsg.TableName]

	// Secure by Default: deny all operations if no permission function is registered
	if fnCrudPermission == nil {
		errInfo := fmt.Errorf("no crudpermission function registered for table %s, operation %s denied", CrudMsg.TableName, CrudMsg.Code.String())
		connecterr := connect.NewError(
			connect.CodePermissionDenied,
			errInfo,
		)
		connecterr.Meta().Set("Ygrpc-Err", errInfo.Error())

		return nil, connecterr
	}

	respCrud, err := HandleCrud(ctx, meta, CrudMsg, this.FnGetDb, fnCrudPermission)
	if err != nil {
		var connecterr *connect.Error
		if errors.As(err, &connecterr) {
			if connecterr.Meta().Get("Ygrpc-Err") == "" {
				connecterr.Meta().Set("Ygrpc-Err", connecterr.Error())
			}
			return nil, connecterr
		}

		connecterr = connect.NewError(
			connect.CodeUnknown,
			err,
		)
		connecterr.Meta().Set("Ygrpc-Err", err.Error())

		return nil, connecterr
	}

	resp = &connect.Response[protodb.CrudResp]{
		Msg: respCrud,
	}

	return resp, nil

}

func (this *TconnectrpcProtoDbSrvHandlerImpl) TableQuery(ctx context.Context, req *connect.Request[protodb.TableQueryReq], ss *connect.ServerStream[protodb.QueryResp]) error {
	if req == nil || req.Msg == nil {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("table query request is nil"))
	}
	if ss == nil {
		return connect.NewError(connect.CodeInternal, fmt.Errorf("table query response stream is nil"))
	}
	meta := req.Header()

	ygrpcErrHeader, ygrpcerrmaxlen := parseYgrpcErrStreamConfig(meta)

	sendErr := func(err error) error {
		resp := &protodb.QueryResp{
			ResponseNo:  0,
			ErrInfo:     err.Error(),
			MsgBytes:    nil,
			MsgFormat:   0,
			ResponseEnd: true,
		}
		setYgrpcErrStreamMetadata(ss, err.Error(), ygrpcErrHeader, ygrpcerrmaxlen)

		return ss.Send(resp)
	}

	TableQueryReq := req.Msg

	permissionFn, ok := this.fnTableQueryPermissionMap[TableQueryReq.TableName]
	if !ok {
		return sendErr(fmt.Errorf("no permission check function for table %s", TableQueryReq.TableName))
	}

	fnSend := func(resp *protodb.QueryResp) error {
		if len(resp.ErrInfo) > 0 {
			setYgrpcErrStreamMetadata(ss, resp.ErrInfo, ygrpcErrHeader, ygrpcerrmaxlen)
		}
		return ss.Send(resp)
	}
	return HandleTableQuery(ctx, meta, TableQueryReq, this.FnGetDb, permissionFn, fnSend)
}

func (this *TconnectrpcProtoDbSrvHandlerImpl) Query(ctx context.Context, req *connect.Request[protodb.QueryReq], ss *connect.ServerStream[protodb.QueryResp]) error {
	if req == nil || req.Msg == nil {
		return connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("query request is nil"))
	}
	if ss == nil {
		return connect.NewError(connect.CodeInternal, fmt.Errorf("query response stream is nil"))
	}
	meta := req.Header()

	ygrpcErrHeader, ygrpcerrmaxlen := parseYgrpcErrStreamConfig(meta)
	fnSend := func(resp *protodb.QueryResp) error {
		if len(resp.ErrInfo) > 0 {
			setYgrpcErrStreamMetadata(ss, resp.ErrInfo, ygrpcErrHeader, ygrpcerrmaxlen)
		}
		return ss.Send(resp)
	}
	return HandleQuery(ctx, req.Header(), req.Msg, this.FnGetDb, fnSend)

}

func copyCrudPermissionMap(src map[string]TfnProtodbCrudPermission) map[string]TfnProtodbCrudPermission {
	copied := make(map[string]TfnProtodbCrudPermission, len(src))
	for key, value := range src {
		copied[key] = value
	}
	return copied
}

func copyTableQueryPermissionMap(src map[string]TfnTableQueryPermission) map[string]TfnTableQueryPermission {
	copied := make(map[string]TfnTableQueryPermission, len(src))
	for key, value := range src {
		copied[key] = value
	}
	return copied
}

func parseYgrpcErrStreamConfig(meta interface{ Get(string) string }) (bool, int) {
	if meta == nil {
		return false, 0
	}
	enabled := len(meta.Get(YgrpcErrHeader)) > 0
	maxLen := 0
	if enabled {
		if maxValue := meta.Get(YgrpcErrMax); len(maxValue) > 0 {
			maxLen, _ = strconv.Atoi(maxValue)
		}
	}
	return enabled, maxLen
}

func setYgrpcErrStreamMetadata(ss *connect.ServerStream[protodb.QueryResp], errStr string, enabled bool, maxLen int) {
	if !enabled {
		return
	}
	errStr = truncateUTF8Bytes(errStr, maxLen)
	ss.ResponseHeader().Set(YgrpcErr, errStr)
	ss.ResponseTrailer().Set(YgrpcErr, errStr)
}

func truncateUTF8Bytes(s string, maxLen int) string {
	if maxLen <= 0 || len(s) <= maxLen {
		return s
	}
	end := 0
	for end < len(s) {
		_, size := utf8.DecodeRuneInString(s[end:])
		if end+size > maxLen {
			break
		}
		end += size
	}
	return s[:end]
}
