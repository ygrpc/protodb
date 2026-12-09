package crud

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/ygrpc/protodb"
	"github.com/ygrpc/protodb/pdbutil"
	"github.com/ygrpc/protodb/protosql"

	"github.com/ygrpc/protodb/sqldb"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// DbUpdatePartial update a message in db
// db can be *sql.DB, *sql.Tx or sqldb.DB for transaction support
func DbUpdatePartial(db sqldb.DB, msg proto.Message, updateFields []string, dbschema string) (dmlResult *protodb.CrudResp, err error) {
	msgPm := msg.ProtoReflect()
	msgDesc := msgPm.Descriptor()
	msgFieldDescs := msgDesc.Fields()
	tableName := string(msgDesc.Name())

	return dbUpdatePartial(db, msg, updateFields, dbschema, tableName, msgDesc, msgFieldDescs)

}

// dbUpdatePartial update a message in db
func dbUpdatePartial(db sqldb.DB, msg proto.Message, updateFields []string, dbschema string, tableName string,
	msgDesc protoreflect.MessageDescriptor,
	msgFieldDescs protoreflect.FieldDescriptors) (dmlResult *protodb.CrudResp, err error) {

	dbdialect := sqldb.GetExecutorDialect(db)

	sqlStr, sqlVals, err := dbBuildSqlUpdatePartial(msg, updateFields, dbschema, tableName, msgDesc, msgFieldDescs, dbdialect, false)
	if err != nil {
		return nil, err

	}

	result, err := db.Exec(sqlStr, sqlVals...)
	if err != nil {
		return nil, err

	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return nil, err

	}

	dmlResult = &protodb.CrudResp{
		RowsAffected: rowsAffected,
	}

	return dmlResult, nil
}

// DbUpdatePartialReturnNew update a message in db and return the updated message
// db can be *sql.DB, *sql.Tx or sqldb.DB for transaction support
func DbUpdatePartialReturnNew(db sqldb.DB, msg proto.Message, updateFields []string, dbschema string) (returnMsg proto.Message, err error) {
	msgPm := msg.ProtoReflect()
	msgDesc := msgPm.Descriptor()
	msgFieldDescs := msgDesc.Fields()
	tableName := string(msgDesc.Name())

	return dbUpdatePartialReturnNew(db, msg, updateFields, dbschema, tableName, msgDesc, msgFieldDescs)
}

// dbUpdatePartialReturnNew update a message in db and return the updated message
func dbUpdatePartialReturnNew(db sqldb.DB, msg proto.Message, updateFields []string, dbschema string, tableName string,
	msgDesc protoreflect.MessageDescriptor,
	msgFieldDescs protoreflect.FieldDescriptors) (returnMsg proto.Message, err error) {

	dbdialect := sqldb.GetExecutorDialect(db)
	if dbdialect == sqldb.Mysql {
		_, err := dbUpdatePartial(db, msg, updateFields, dbschema, tableName, msgDesc, msgFieldDescs)
		if err != nil {
			return nil, err
		}
		return mysqlSelectReturnedMsg(db, msg, dbschema, tableName, msgDesc, msgFieldDescs)
	}

	sqlStr, sqlVals, err := dbBuildSqlUpdatePartial(msg, updateFields, dbschema, tableName, msgDesc, msgFieldDescs, dbdialect, true)
	if err != nil {
		return nil, err
	}

	rows, err := QueryProtoRows(db, sqlStr, sqlVals...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	if !rows.Next() {
		return nil, sql.ErrNoRows
	}

	returnMsg = msg.ProtoReflect().New().Interface()

	msgFieldsMap := pdbutil.GetMessageSchema(msgDesc).AllFieldsLower

	err = dbScan2ProtoMsgForDB(db, rows, returnMsg, nil, msgFieldsMap)

	return returnMsg, err
}

// DbUpdatePartialReturnOldAndNew update a message in db and return both old and new messages
// db can be *sql.DB, *sql.Tx or sqldb.DB for transaction support
func DbUpdatePartialReturnOldAndNew(db sqldb.DB, msg proto.Message, updateFields []string, dbschema string) (oldMsg proto.Message, newMsg proto.Message, err error) {
	msgPm := msg.ProtoReflect()
	msgDesc := msgPm.Descriptor()
	msgFieldDescs := msgDesc.Fields()
	tableName := string(msgDesc.Name())

	return dbUpdatePartialReturnOldAndNew(db, msg, updateFields, dbschema, tableName, msgDesc, msgFieldDescs)
}

// dbUpdatePartialReturnOldAndNew updates a message in db and returns both old and new messages
func dbUpdatePartialReturnOldAndNew(db sqldb.DB, msg proto.Message, updateFields []string, dbschema string, tableName string,
	msgDesc protoreflect.MessageDescriptor,
	msgFieldDescs protoreflect.FieldDescriptors) (oldMsg proto.Message, newMsg proto.Message, err error) {

	dbdialect := sqldb.GetExecutorDialect(db)

	//if db is sqlite/mysql, use selectone + update + selectone fallback
	if dbdialect == sqldb.SQLite || dbdialect == sqldb.Mysql {
		oldMsg, err = dbSelectOne(db, msg, nil, nil, dbschema, tableName, msgDesc, msgFieldDescs, dbdialect, true)
		if err != nil {
			return nil, nil, err
		}
		newMsg, err = dbUpdatePartialReturnNew(db, msg, updateFields, dbschema, tableName, msgDesc, msgFieldDescs)
		return oldMsg, newMsg, err
	}

	fnbuildsql := dbBuildSqlUpdatePartialOldAndNew
	if dbdialect == sqldb.Postgres {
		pgversion, _ := GetPgVersion(db)
		if pgversion.Major >= 18 {

			fnbuildsql = dbBuildSqlUpdatePartialOldAndNewNative
		}
	}
	if dbdialect == sqldb.Oracle {
		fnbuildsql = dbBuildSqlUpdatePartialOldAndNewNative
	}

	sqlStr, sqlVals, err := fnbuildsql(msg, updateFields, dbschema, tableName, msgDesc, msgFieldDescs, dbdialect)
	if err != nil {
		return nil, nil, err
	}

	rows, err := QueryProtoRows(db, sqlStr, sqlVals...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()

	if !rows.Next() {
		return nil, nil, sql.ErrNoRows
	}

	oldMsg = msg.ProtoReflect().New().Interface()
	newMsg = msg.ProtoReflect().New().Interface()

	msgFieldsMap := pdbutil.GetMessageSchema(msgDesc).AllFieldsLower

	err = dbScan2ProtoMsgPairForDB(db, rows, oldMsg, newMsg, nil, msgFieldsMap)

	return oldMsg, newMsg, err
}

// dbBuildSqlUpdatePartial build sql update statement
func dbBuildSqlUpdatePartial(msgobj proto.Message, updateFields []string, dbschema string, tableName string,
	msgDesc protoreflect.MessageDescriptor,
	msgFieldDescs protoreflect.FieldDescriptors,
	dbdialect sqldb.TDBDialect, returnUpdated bool) (sqlStr string, sqlVals []interface{}, err error) {

	sb := strings.Builder{}
	sb.WriteString(protosql.SQL_UPDATE)

	dbtableName := sqldb.BuildDbTableName(tableName, dbschema, dbdialect)
	sb.WriteString(dbtableName)

	sb.WriteString(protosql.SQL_SET)

	schema := pdbutil.GetMessageSchema(msgDesc)
	primaryKeys := schema.PrimaryKeys
	primaryKeyFieldNames := schema.PrimaryKeyMap

	if len(primaryKeys) == 0 {
		return "", nil, fmt.Errorf("no primary key field")
	}

	valFieldNames := make([]string, 0, len(updateFields))
	firstPlaceholder := true
	sqlParaNo := 1
	placeholder := dbdialect.Placeholder()

	updateFieldsMap := make(map[string]bool, len(updateFields))
	for _, fieldName := range updateFields {
		updateFieldsMap[fieldName] = true
	}

	for fi := 0; fi < msgFieldDescs.Len(); fi++ {
		field := msgFieldDescs.Get(fi)

		fieldName := string(field.Name())

		if _, ok := updateFieldsMap[fieldName]; !ok {
			continue
		}

		if _, ok := primaryKeyFieldNames[fieldName]; ok {
			//primary key field, skip
			continue
		}

		fieldPdb, _ := pdbutil.GetPDB(field)

		if !fieldPdb.NeedInUpdate() {
			continue
		}

		valFieldNames = append(valFieldNames, fieldName)

		val, err := getSQLFieldValue(msgobj, field)
		if err != nil {
			err = fmt.Errorf("get field err: %s.%s %w", msgDesc.Name(), fieldName, err)
			return "", nil, err
		}

		isValZero := pdbutil.IsZeroValue(val)
		_, hasDefaultValue := fieldPdb.HasDefaultValue()
		hasSetDefaultValue := false
		if !fieldPdb.IsNotNull() && (fieldPdb.IsReference() || fieldPdb.IsZeroAsNull()) && isValZero {
			val = pdbutil.NullValue
			hasSetDefaultValue = true
		} else if isValZero && hasDefaultValue {
			val = fieldPdb.DefaultValue2SQLArgs()
			hasSetDefaultValue = true
		}

		if !hasSetDefaultValue {
			val, err = EncodeSQLArg(field, dbdialect, val)
			if err != nil {
				return "", nil, fmt.Errorf("encode sql arg msg:%s field:%s err: %w", msgDesc.Name(), fieldName, err)
			}
		}

		sqlVals = append(sqlVals, val)

	}

	if len(valFieldNames) == 0 {
		return "", nil, fmt.Errorf("no field need update")
	}

	for _, fieldName := range valFieldNames {
		if firstPlaceholder {
			firstPlaceholder = false
		} else {
			sb.WriteString(protosql.SQL_COMMA)
		}

		sb.WriteString(fieldName)
		sb.WriteString(protosql.SQL_EQUEAL)

		if placeholder == protosql.SQL_QUESTION {
			sb.WriteString(string(protosql.SQL_QUESTION))
		} else {
			sb.WriteString(string(protosql.SQL_DOLLAR))
			sb.WriteString(strconv.Itoa(sqlParaNo))
			sqlParaNo++
		}
	}

	sb.WriteString(protosql.SQL_WHERE)

	firstPlaceholder = true

	for _, pk := range primaryKeys {
		if firstPlaceholder {
			firstPlaceholder = false
		} else {
			sb.WriteString(protosql.SQL_AND)
		}

		sb.WriteString(pk.Name)
		sb.WriteString(protosql.SQL_EQUEAL)

		if placeholder == protosql.SQL_QUESTION {
			sb.WriteString(string(protosql.SQL_QUESTION))
		} else {
			sb.WriteString(string(protosql.SQL_DOLLAR))
			sb.WriteString(strconv.Itoa(sqlParaNo))
			sqlParaNo++
		}

		val, err := getSQLFieldValue(msgobj, pk.Field)
		if err != nil {
			return "", nil, err
		}
		sqlVals = append(sqlVals, val)
	}

	if returnUpdated && mysqlSupportsReturning(dbdialect) {
		sb.WriteString(" RETURNING * ")
	}

	sb.WriteString(protosql.SQL_SEMICOLON)

	sqlStr = sb.String()

	return sqlStr, sqlVals, nil

}

// dbBuildSqlUpdatePartialOldAndNew build sql update statement and return old and new row
func dbBuildSqlUpdatePartialOldAndNew(msgobj proto.Message, updateFields []string, dbschema string, tableName string,
	msgDesc protoreflect.MessageDescriptor,
	msgFieldDescs protoreflect.FieldDescriptors,
	dbdialect sqldb.TDBDialect) (sqlStr string, sqlVals []interface{}, err error) {

	dbtableName := sqldb.BuildDbTableName(tableName, dbschema, dbdialect)

	placeholder := dbdialect.Placeholder()
	schema := pdbutil.GetMessageSchema(msgDesc)
	primaryKeys := schema.PrimaryKeys
	primaryKeyFieldNames := schema.PrimaryKeyMap

	if len(primaryKeys) == 0 {
		return "", nil, fmt.Errorf("no primary key field")
	}

	sb := strings.Builder{}
	sb.WriteString("with old as (select * from ")
	sb.WriteString(dbtableName)
	sb.WriteString(protosql.SQL_WHERE)

	firstPlaceholder := true
	sqlParaNo := 1

	for _, pk := range primaryKeys {
		if firstPlaceholder {
			firstPlaceholder = false
		} else {
			sb.WriteString(protosql.SQL_AND)
		}

		sb.WriteString(pk.Name)
		sb.WriteString(protosql.SQL_EQUEAL)

		if placeholder == protosql.SQL_QUESTION {
			sb.WriteString(string(protosql.SQL_QUESTION))
		} else {
			sb.WriteString(string(protosql.SQL_DOLLAR))
			sb.WriteString(strconv.Itoa(sqlParaNo))
			sqlParaNo++
		}

		val, err := getSQLFieldValue(msgobj, pk.Field)
		if err != nil {
			return "", nil, err
		}
		sqlVals = append(sqlVals, val)
	}

	sb.WriteString(protosql.SQL_RIGHT_PARENTHESES)

	sb.WriteString(protosql.SQL_UPDATE)
	sb.WriteString(dbtableName)
	sb.WriteString(" new ")
	sb.WriteString(protosql.SQL_SET)

	valFieldNames := make([]string, 0)
	updateFieldsMap := make(map[string]bool)
	for _, fieldName := range updateFields {
		updateFieldsMap[fieldName] = true
	}

	for fi := 0; fi < msgFieldDescs.Len(); fi++ {
		field := msgFieldDescs.Get(fi)
		fieldName := string(field.Name())

		if _, ok := updateFieldsMap[fieldName]; !ok {
			continue
		}

		if _, ok := primaryKeyFieldNames[fieldName]; ok {
			continue
		}

		fieldPdb, _ := pdbutil.GetPDB(field)
		if !fieldPdb.NeedInUpdate() {
			continue
		}

		valFieldNames = append(valFieldNames, fieldName)

		val, err := getSQLFieldValue(msgobj, field)
		if err != nil {
			err = fmt.Errorf("get field err: %s.%s %w", msgDesc.Name(), fieldName, err)
			return "", nil, err
		}

		isValZero := pdbutil.IsZeroValue(val)
		_, hasDefaultValue := fieldPdb.HasDefaultValue()
		hasSetDefaultValue := false
		if !fieldPdb.IsNotNull() && (fieldPdb.IsReference() || fieldPdb.IsZeroAsNull()) && isValZero {
			val = pdbutil.NullValue
			hasSetDefaultValue = true
		} else if isValZero && hasDefaultValue {
			val = fieldPdb.DefaultValue2SQLArgs()
			hasSetDefaultValue = true
		}
		if !hasSetDefaultValue {
			val, err = EncodeSQLArg(field, dbdialect, val)
			if err != nil {
				return "", nil, fmt.Errorf("encode sql arg msg:%s field:%s err: %w", msgDesc.Name(), fieldName, err)
			}
		}
		sqlVals = append(sqlVals, val)
	}

	if len(valFieldNames) == 0 {
		return "", nil, fmt.Errorf("no field need update")
	}

	firstPlaceholder = true
	for _, fieldName := range valFieldNames {
		if firstPlaceholder {
			firstPlaceholder = false
		} else {
			sb.WriteString(protosql.SQL_COMMA)
		}

		sb.WriteString(fieldName)
		sb.WriteString(protosql.SQL_EQUEAL)

		if placeholder == protosql.SQL_QUESTION {
			sb.WriteString(string(protosql.SQL_QUESTION))
		} else {
			sb.WriteString(string(protosql.SQL_DOLLAR))
			sb.WriteString(strconv.Itoa(sqlParaNo))
			sqlParaNo++
		}
	}

	sb.WriteString(protosql.SQL_FROM)
	sb.WriteString(" old ")
	sb.WriteString(protosql.SQL_WHERE)

	firstPlaceholder = true
	for _, pk := range primaryKeys {
		if firstPlaceholder {
			firstPlaceholder = false
		} else {
			sb.WriteString(protosql.SQL_AND)
		}

		sb.WriteString(" new.")
		sb.WriteString(pk.Name)
		sb.WriteString(protosql.SQL_EQUEAL)
		sb.WriteString("old.")
		sb.WriteString(pk.Name)
	}

	sb.WriteString(" RETURNING old.*,new.* ;")

	return sb.String(), sqlVals, nil
}

// dbBuildSqlUpdatePartialOldAndNew build sql update statement and return old and new row
func dbBuildSqlUpdatePartialOldAndNewNative(msgobj proto.Message, updateFields []string, dbschema string, tableName string,
	msgDesc protoreflect.MessageDescriptor,
	msgFieldDescs protoreflect.FieldDescriptors,
	dbdialect sqldb.TDBDialect) (sqlStr string, sqlVals []interface{}, err error) {
	// Build SQL like: UPDATE <table> new SET ... WHERE new.pk=? RETURNING OLD.*,NEW.*;
	dbtableName := sqldb.BuildDbTableName(tableName, dbschema, dbdialect)

	placeholder := dbdialect.Placeholder()
	schema := pdbutil.GetMessageSchema(msgDesc)
	primaryKeys := schema.PrimaryKeys
	primaryKeyFieldNames := schema.PrimaryKeyMap

	if len(primaryKeys) == 0 {
		return "", nil, fmt.Errorf("no primary key field")
	}

	sb := strings.Builder{}
	sb.WriteString(protosql.SQL_UPDATE)
	sb.WriteString(dbtableName)
	sb.WriteString(protosql.SQL_SET)

	valFieldNames := make([]string, 0)
	updateFieldsMap := make(map[string]bool)
	for _, fieldName := range updateFields {
		updateFieldsMap[fieldName] = true
	}

	// Collect updatable fields and append their values first
	for fi := 0; fi < msgFieldDescs.Len(); fi++ {
		field := msgFieldDescs.Get(fi)
		fieldName := string(field.Name())

		if _, ok := updateFieldsMap[fieldName]; !ok {
			continue
		}
		if _, ok := primaryKeyFieldNames[fieldName]; ok {
			continue
		}

		fieldPdb, _ := pdbutil.GetPDB(field)
		if !fieldPdb.NeedInUpdate() {
			continue
		}

		valFieldNames = append(valFieldNames, fieldName)

		val, err := getSQLFieldValue(msgobj, field)
		if err != nil {
			return "", nil, fmt.Errorf("get field err: %s.%s %w", msgDesc.Name(), fieldName, err)
		}

		isValZero := pdbutil.IsZeroValue(val)
		_, hasDefaultValue := fieldPdb.HasDefaultValue()
		hasSetDefaultValue := false
		if !fieldPdb.IsNotNull() && (fieldPdb.IsReference() || fieldPdb.IsZeroAsNull()) && isValZero {
			val = pdbutil.NullValue
			hasSetDefaultValue = true
		} else if isValZero && hasDefaultValue {
			val = fieldPdb.DefaultValue2SQLArgs()
			hasSetDefaultValue = true
		}

		if !hasSetDefaultValue {
			val, err = EncodeSQLArg(field, dbdialect, val)
			if err != nil {
				return "", nil, fmt.Errorf("encode sql arg msg:%s field:%s err: %w", msgDesc.Name(), fieldName, err)
			}
		}
		sqlVals = append(sqlVals, val)
	}

	if len(valFieldNames) == 0 {
		return "", nil, fmt.Errorf("no field need update")
	}

	// Write SET clause
	firstPlaceholder := true
	sqlParaNo := 1
	for _, fieldName := range valFieldNames {
		if firstPlaceholder {
			firstPlaceholder = false
		} else {
			sb.WriteString(protosql.SQL_COMMA)
		}

		sb.WriteString(fieldName)
		sb.WriteString(protosql.SQL_EQUEAL)
		if placeholder == protosql.SQL_QUESTION {
			sb.WriteString(string(protosql.SQL_QUESTION))
		} else {
			sb.WriteString(string(protosql.SQL_DOLLAR))
			sb.WriteString(strconv.Itoa(sqlParaNo))
			sqlParaNo++
		}
	}

	// WHERE clause by primary keys; append PK values after SET values
	sb.WriteString(protosql.SQL_WHERE)
	firstPlaceholder = true
	for _, pk := range primaryKeys {
		if firstPlaceholder {
			firstPlaceholder = false
		} else {
			sb.WriteString(protosql.SQL_AND)
		}
		sb.WriteString(pk.Name)
		sb.WriteString(protosql.SQL_EQUEAL)
		if placeholder == protosql.SQL_QUESTION {
			sb.WriteString(string(protosql.SQL_QUESTION))
		} else {
			sb.WriteString(string(protosql.SQL_DOLLAR))
			sb.WriteString(strconv.Itoa(sqlParaNo))
			sqlParaNo++
		}

		val, err := getSQLFieldValue(msgobj, pk.Field)
		if err != nil {
			return "", nil, err
		}
		sqlVals = append(sqlVals, val)
	}

	sb.WriteString(" RETURNING OLD.*,NEW.* ;")

	return sb.String(), sqlVals, nil
}
