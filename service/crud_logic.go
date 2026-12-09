package service

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"connectrpc.com/connect"
	"github.com/ygrpc/protodb"
	"github.com/ygrpc/protodb/crud"
	"github.com/ygrpc/protodb/msgstore"
	"github.com/ygrpc/protodb/pdbutil"
	"github.com/ygrpc/protodb/querystore"
	"github.com/ygrpc/protodb/sqldb"
	"google.golang.org/protobuf/proto"
)

func buildCrudResp(rowsAffected int64, oldMsg, newMsg proto.Message, msgFormat int32) (*protodb.CrudResp, error) {
	resp := &protodb.CrudResp{
		RowsAffected: rowsAffected,
		MsgFormat:    msgFormat,
	}

	if oldMsg != nil {
		oldMsgBytes, err := crud.MsgMarshal(oldMsg, msgFormat)
		if err != nil {
			return nil, err
		}
		resp.OldMsgBytes = oldMsgBytes
	}

	if newMsg != nil {
		newMsgBytes, err := crud.MsgMarshal(newMsg, msgFormat)
		if err != nil {
			return nil, err
		}
		resp.NewMsgBytes = newMsgBytes
	}

	return resp, nil
}

func executeCrud(ctx context.Context, meta http.Header, req *protodb.CrudReq, db sqldb.DB, permission TfnProtodbCrudPermission) (*protodb.CrudResp, proto.Message, error) {
	_ = ctx
	if req == nil {
		return nil, nil, fmt.Errorf("crud request is nil")
	}
	if err := validateCrudResultTypeSupported(req); err != nil {
		return nil, nil, err
	}

	dbmsg, ok := msgstore.GetMsg(req.TableName, true)
	if !ok {
		return nil, nil, fmt.Errorf("can not get proto msg %s err", req.TableName)
	}

	err := crud.MsgUnmarshal(dbmsg, req.MsgBytes, req.MsgFormat)
	if err != nil {
		return nil, nil, fmt.Errorf("unmarshal msg %s err: %w", req.TableName, err)
	}

	if permission != nil {
		err = permission(meta, req.SchemeName, req.Code, db, dbmsg)
		if err != nil {
			return nil, nil, connect.NewError(connect.CodePermissionDenied, err)
		}
	}

	var resp *protodb.CrudResp
	switch req.Code {
	case protodb.CrudReqCode_INSERT:
		switch req.ResultType {
		case protodb.CrudResultType_DMLResult:
			resp, err = crud.DbInsert(db, dbmsg, req.MsgLastFieldNo, req.SchemeName)
			if err != nil {
				return nil, nil, fmt.Errorf("insert msg %s err: %w", req.TableName, err)
			}
		case protodb.CrudResultType_NewMsg:
			newMsg, err := crud.DbInsertReturn(db, dbmsg, req.MsgLastFieldNo, req.SchemeName)
			if err != nil {
				return nil, nil, fmt.Errorf("insert msg %s err: %w", req.TableName, err)
			}
			resp, err = buildCrudResp(1, nil, newMsg, req.MsgFormat)
			if err != nil {
				return nil, nil, fmt.Errorf("marshal msg %s err: %w", req.TableName, err)
			}
		}
	case protodb.CrudReqCode_UPDATE:
		switch req.ResultType {
		case protodb.CrudResultType_DMLResult:
			resp, err = crud.DbUpdate(db, dbmsg, req.MsgLastFieldNo, req.SchemeName)
			if err != nil {
				return nil, nil, fmt.Errorf("update msg %s err: %w", req.TableName, err)
			}
		case protodb.CrudResultType_NewMsg:
			newMsg, err := crud.DbUpdateReturnNew(db, dbmsg, req.MsgLastFieldNo, req.SchemeName)
			if err != nil {
				return nil, nil, fmt.Errorf("update msg %s err: %w", req.TableName, err)
			}
			resp, err = buildCrudResp(1, nil, newMsg, req.MsgFormat)
			if err != nil {
				return nil, nil, fmt.Errorf("marshal new msg %s err: %w", req.TableName, err)
			}
		case protodb.CrudResultType_OldMsgAndNewMsg:
			oldMsg, newMsg, err := crud.DbUpdateReturnOldAndNew(db, dbmsg, req.MsgLastFieldNo, req.SchemeName)
			if err != nil {
				return nil, nil, fmt.Errorf("update msg %s err: %w", req.TableName, err)
			}
			resp, err = buildCrudResp(1, oldMsg, newMsg, req.MsgFormat)
			if err != nil {
				return nil, nil, fmt.Errorf("marshal msg %s err: %w", req.TableName, err)
			}
		}
	case protodb.CrudReqCode_PARTIALUPDATE:
		switch req.ResultType {
		case protodb.CrudResultType_DMLResult:
			resp, err = crud.DbUpdatePartial(db, dbmsg, req.PartialUpdateFields, req.SchemeName)
			if err != nil {
				return nil, nil, fmt.Errorf("partialupdate msg %s err: %w", req.TableName, err)
			}
		case protodb.CrudResultType_NewMsg:
			newMsg, err := crud.DbUpdatePartialReturnNew(db, dbmsg, req.PartialUpdateFields, req.SchemeName)
			if err != nil {
				return nil, nil, fmt.Errorf("partialupdate msg %s err: %w", req.TableName, err)
			}
			resp, err = buildCrudResp(1, nil, newMsg, req.MsgFormat)
			if err != nil {
				return nil, nil, fmt.Errorf("marshal new msg %s err: %w", req.TableName, err)
			}
		case protodb.CrudResultType_OldMsgAndNewMsg:
			oldMsg, newMsg, err := crud.DbUpdatePartialReturnOldAndNew(db, dbmsg, req.PartialUpdateFields, req.SchemeName)
			if err != nil {
				return nil, nil, fmt.Errorf("partialupdate msg %s err: %w", req.TableName, err)
			}
			resp, err = buildCrudResp(1, oldMsg, newMsg, req.MsgFormat)
			if err != nil {
				return nil, nil, fmt.Errorf("marshal msg %s err: %w", req.TableName, err)
			}
		}
	case protodb.CrudReqCode_DELETE:
		switch req.ResultType {
		case protodb.CrudResultType_DMLResult:
			resp, err = crud.DbDelete(db, dbmsg, req.SchemeName)
			if err != nil {
				return nil, nil, fmt.Errorf("delete msg %s err: %w", req.TableName, err)
			}
		case protodb.CrudResultType_NewMsg:
			newMsg, err := crud.DbDeleteReturn(db, dbmsg, req.SchemeName)
			if err != nil {
				return nil, nil, fmt.Errorf("delete msg %s err: %w", req.TableName, err)
			}
			resp, err = buildCrudResp(1, nil, newMsg, req.MsgFormat)
			if err != nil {
				return nil, nil, fmt.Errorf("marshal new msg %s err: %w", req.TableName, err)
			}
		}
	case protodb.CrudReqCode_SELECTONE:
		newMsg, err := crud.DbSelectOne(db, dbmsg, req.SelectOneKeyFields, req.SelectResultFields, req.SchemeName, true)
		if err != nil {
			return nil, nil, fmt.Errorf("selectone msg %s err: %w", req.TableName, err)
		}
		resp, err = buildCrudResp(1, nil, newMsg, req.MsgFormat)
		if err != nil {
			return nil, nil, fmt.Errorf("marshal new msg %s err: %w", req.TableName, err)
		}
	}

	if resp == nil {
		return nil, nil, fmt.Errorf("Unknown crud code: %s", req.Code.String())
	}

	return resp, dbmsg, nil
}

func HandleCrud(ctx context.Context, meta http.Header, req *protodb.CrudReq, fnGetDb TfnProtodbGetDb, fnCrudPermission TfnProtodbCrudPermission) (resp *protodb.CrudResp, err error) {
	if req == nil {
		return nil, fmt.Errorf("crud request is nil")
	}
	if fnGetDb == nil {
		return nil, fmt.Errorf("crud database resolver is nil")
	}
	writable := req.Code != protodb.CrudReqCode_SELECTONE
	db, err := fnGetDb(meta, req.SchemeName, req.TableName, writable)
	if err != nil {
		return nil, err
	}

	resp, requestMessage, err := executeCrud(ctx, meta, req, db, fnCrudPermission)
	if err != nil {
		return nil, err
	}

	if req.Code != protodb.CrudReqCode_SELECTONE {
		GlobalCrudBroadcaster.BroadcastAsync(meta, db, req, requestMessage, resp)
	}

	return resp, nil
}

func HandleTableQuery(ctx context.Context, meta http.Header, req *protodb.TableQueryReq, fnGetDb TfnProtodbGetDb, fnTableQueryPermission TfnTableQueryPermission, fnSend TfnSendQueryResp) (err error) {
	if req == nil {
		return fmt.Errorf("table query request is nil")
	}
	if fnGetDb == nil {
		return fmt.Errorf("table query database resolver is nil")
	}
	if fnSend == nil {
		return fmt.Errorf("table query response sender is nil")
	}
	sendErr := func(err error) error {
		resp := &protodb.QueryResp{
			ResponseNo:  0,
			ErrInfo:     err.Error(),
			MsgBytes:    nil,
			MsgFormat:   0,
			ResponseEnd: true,
		}
		return fnSend(resp)
	}

	TableQueryReq := req

	db, err := fnGetDb(meta, TableQueryReq.SchemeName, TableQueryReq.TableName, false)
	if err != nil {
		return sendErr(err)
	}

	dbmsg, ok := msgstore.GetMsg(TableQueryReq.TableName, false)
	if !ok {
		return sendErr(fmt.Errorf("can not get protodb msg %s err", TableQueryReq.TableName))
	}

	permissionSqlStr := ""
	permissionSqlVals := []any{}

	if fnTableQueryPermission != nil {
		permissionSqlStr, permissionSqlVals, err = fnTableQueryPermission(meta, TableQueryReq.SchemeName, TableQueryReq.TableName, db, dbmsg)

		if err != nil {
			return sendErr(fmt.Errorf("permission check for table %s err: %w", TableQueryReq.TableName, err))
		}
	}

	var respNo int64 = 0
	batchSize := TableQueryReq.PreferBatchSize
	if batchSize <= 0 {
		batchSize = 1
	}
	if batchSize > 10000 {
		batchSize = 10000
	}

	var respBatchSize int32 = 0
	respMsgByteSize := 0
	maxMsgByteSize := 1024 * 1024
	initBatchCap := int(batchSize)
	if initBatchCap > 64 {
		initBatchCap = 64
	}
	resp := &protodb.QueryResp{
		ResponseNo:  respNo,
		MsgFormat:   TableQueryReq.MsgFormat,
		MsgBytes:    make([][]byte, 0, initBatchCap),
		ResponseEnd: false,
	}
	err = crud.DbTableQueryWithPermissionContext(ctx, db, dbmsg, TableQueryReq, permissionSqlStr, permissionSqlVals, func(resultMsg proto.Message) error {
		resultMsgBytes, err := crud.MsgMarshal(resultMsg, TableQueryReq.MsgFormat)
		if err != nil {
			return fmt.Errorf("marshal msg err: %w", err)
		}

		resp.MsgBytes = append(resp.MsgBytes, resultMsgBytes)
		respMsgByteSize += len(resultMsgBytes)
		respBatchSize++

		if respMsgByteSize >= maxMsgByteSize || respBatchSize >= batchSize {
			resp.ResponseNo = respNo
			resp.ResponseEnd = false
			err = fnSend(resp)
			if err != nil {
				return newQueryResponseSendError(err)
			}
			respNo++
			respBatchSize = 0
			respMsgByteSize = 0
			resp = &protodb.QueryResp{
				ResponseNo:  respNo,
				MsgFormat:   TableQueryReq.MsgFormat,
				MsgBytes:    make([][]byte, 0, initBatchCap),
				ResponseEnd: false,
			}
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, errQueryResponseSend) {
			return err
		}
		return sendErr(fmt.Errorf("tablequery %s err: %w", TableQueryReq.TableName, err))
	}

	resp.ResponseEnd = true
	err = fnSend(resp)
	if err != nil {
		return newQueryResponseSendError(err)
	}

	return nil
}

func HandleQuery(ctx context.Context, meta http.Header, req *protodb.QueryReq, fnGetDb TfnProtodbGetDb, fnSend TfnSendQueryResp) error {
	if req == nil {
		return fmt.Errorf("query request is nil")
	}
	if fnGetDb == nil {
		return fmt.Errorf("query database resolver is nil")
	}
	if fnSend == nil {
		return fmt.Errorf("query response sender is nil")
	}

	sendErr := func(err error) error {
		resp := &protodb.QueryResp{
			ResponseNo:  0,
			ErrInfo:     err.Error(),
			MsgBytes:    nil,
			MsgFormat:   0,
			ResponseEnd: true,
		}
		return fnSend(resp)
	}

	executor, err := fnGetDb(meta, "", "", false)
	if err != nil {
		return sendErr(err)
	}

	fn, ok := querystore.GetQuery(req.QueryName)
	if !ok {
		return sendErr(fmt.Errorf("err: can not get query fn for %s", req.QueryName))
	}

	sqlStr, sqlVals, fnGetResultMsg, err := fn(meta, executor, req)
	if err != nil {
		return sendErr(fmt.Errorf("generate query sql for %s err: %w", req.QueryName, err))
	}
	if fnGetResultMsg == nil {
		return sendErr(fmt.Errorf("query %s result message factory is nil", req.QueryName))
	}

	resultMsg := fnGetResultMsg(true)
	if resultMsg == nil {
		return sendErr(fmt.Errorf("query %s result message is nil", req.QueryName))
	}

	// Determine which fields to scan
	resultColumns := req.ResultColumnNames
	useAllFields := len(resultColumns) == 0 || (len(resultColumns) == 1 && resultColumns[0] == "*")
	fieldNames := resultColumns
	if useAllFields {
		fieldNames = nil
	}

	msgDesc := resultMsg.ProtoReflect().Descriptor()
	msgFieldsMap := pdbutil.BuildMsgFieldsMap(fieldNames, msgDesc.Fields(), true)

	rows, err := crud.QueryProtoRowsContext(ctx, executor, sqlStr, sqlVals...)
	if err != nil {
		return sendErr(fmt.Errorf("query %s err: %w", req.QueryName, err))
	}

	defer rows.Close()

	var respNo int64 = 0
	batchSize := req.PreferBatchSize
	if batchSize <= 0 {
		batchSize = 1
	}
	if batchSize > 10000 {
		batchSize = 10000
	}
	var respBatchSize int32 = 0
	respMsgByteSize := 0
	maxMsgByteSize := 1024 * 1024
	resp := &protodb.QueryResp{
		ResponseNo:  respNo,
		MsgFormat:   req.MsgFormat,
		MsgBytes:    nil,
		ResponseEnd: false,
	}
	rowScanner, err := crud.NewDbRowScannerForDB(executor, rows, resultMsg, fieldNames, msgFieldsMap)
	if err != nil {
		return sendErr(fmt.Errorf("create row scanner err: %w", err))
	}

	for rows.Next() {
		proto.Reset(resultMsg)

		// Scan row data
		err = rowScanner.Scan(rows, resultMsg)
		if err != nil {
			return sendErr(fmt.Errorf("scan row data err: %w", err))
		}

		resultMsgBytes, err := crud.MsgMarshal(resultMsg, req.MsgFormat)
		if err != nil {
			return sendErr(fmt.Errorf("marshal msg err: %w", err))
		}
		resp.MsgBytes = append(resp.MsgBytes, resultMsgBytes)
		respMsgByteSize += len(resultMsgBytes)
		respBatchSize++
		if respMsgByteSize >= maxMsgByteSize || respBatchSize >= batchSize {
			resp.ResponseNo = respNo
			resp.ResponseEnd = false
			err = fnSend(resp)
			if err != nil {
				return newQueryResponseSendError(err)
			}
			respNo++
			respBatchSize = 0
			respMsgByteSize = 0
			resp = &protodb.QueryResp{
				ResponseNo:  respNo,
				MsgFormat:   req.MsgFormat,
				MsgBytes:    nil,
				ResponseEnd: false,
			}
		}
	}

	err = rows.Err()
	if err != nil {
		return sendErr(fmt.Errorf("query %s err: %w", req.QueryName, err))
	}

	resp.ResponseEnd = true
	err = fnSend(resp)
	if err != nil {
		return newQueryResponseSendError(err)
	}
	return nil

}

var errQueryResponseSend = errors.New("query response send failed")

func newQueryResponseSendError(err error) error {
	return fmt.Errorf("%w: %w", errQueryResponseSend, err)
}

func validateCrudResultTypeSupported(req *protodb.CrudReq) error {
	switch req.Code {
	case protodb.CrudReqCode_INSERT, protodb.CrudReqCode_DELETE:
		if req.ResultType == protodb.CrudResultType_OldMsgAndNewMsg {
			return fmt.Errorf("result type %s is not supported for %s", req.ResultType.String(), req.Code.String())
		}
	}
	return nil
}
