package crud

import (
	"database/sql"
	"fmt"
	"strconv"
	"strings"

	"github.com/ygrpc/protodb/pdbutil"
	"github.com/ygrpc/protodb/protosql"
	"github.com/ygrpc/protodb/sqldb"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// DbSelectOne select one message from db, if keyColumns is empty, use primary key fields as key columns, keyColumns need is unique
// if resultColumns is empty, use all fields as result columns
// limitPkUk: if true, limit primary key or unique key columns for select one, keyColumns should be unique
// db can be *sql.DB, *sql.Tx or sqldb.DB for transaction support
func DbSelectOne(db sqldb.DB, msg proto.Message, keyColumns []string, resultColumns []string, dbschema string, limitPkUk bool) (returnMsg proto.Message, err error) {
	if len(keyColumns) > 0 {
		err = checkSQLColumnsIsNoInjection(keyColumns, ColumnNameCheckMethodStrict)
		if err != nil {
			return nil, err
		}
	}

	if len(resultColumns) > 0 {
		err = checkSQLColumnsIsNoInjection(resultColumns, ColumnNameCheckMethodInWhereOrResult)
		if err != nil {
			return nil, err
		}
	}

	msgPm := msg.ProtoReflect()
	msgDesc := msgPm.Descriptor()
	msgFieldDescs := msgDesc.Fields()
	tableName := string(msgDesc.Name())
	dbdialect := sqldb.GetExecutorDialect(db)

	return dbSelectOne(db, msg, keyColumns, resultColumns, dbschema, tableName, msgDesc, msgFieldDescs, dbdialect, limitPkUk)
}

func dbSelectOne(db sqldb.DB, msg proto.Message, keyColumns []string, resultColumns []string, dbschema string, tableName string,
	msgDesc protoreflect.MessageDescriptor,
	msgFieldDescs protoreflect.FieldDescriptors,
	dbdialect sqldb.TDBDialect, limitPkUk bool) (returnMsg proto.Message, err error) {

	sqlStr, sqlVals, err := dbBuildSqlSelectOne(msg, keyColumns, resultColumns, dbschema, tableName, msgDesc, msgFieldDescs, dbdialect, limitPkUk)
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

	if len(resultColumns) == 0 || (len(resultColumns) == 1 && resultColumns[0] == "*") {
		msgFieldsMap := pdbutil.BuildMsgFieldsMap(nil, msgDesc.Fields(), true)
		err = dbScan2ProtoMsgForDB(db, rows, returnMsg, nil, msgFieldsMap)
	} else {
		msgFieldsMap := pdbutil.BuildMsgFieldsMap(resultColumns, msgDesc.Fields(), true)
		err = dbScan2ProtoMsgForDB(db, rows, returnMsg, resultColumns, msgFieldsMap)
	}

	return returnMsg, err
}

func dbBuildSqlSelectOne(msg proto.Message, keyColumns []string, resultColumns []string, dbschema string, tableName string,
	msgDesc protoreflect.MessageDescriptor,
	msgFieldDescs protoreflect.FieldDescriptors,
	dbdialect sqldb.TDBDialect, limitPkUk bool) (sqlStr string, sqlVals []interface{}, err error) {

	for _, resultColumn := range resultColumns {
		if err := validateExpressionForMessage(resultColumn, msgDesc); err != nil {
			return "", nil, fmt.Errorf("check result column %s err: %w", resultColumn, err)
		}
	}

	sb := strings.Builder{}
	sb.WriteString(protosql.SQL_SELECT)

	if len(resultColumns) == 0 {
		sb.WriteString(protosql.SQL_ASTERISK)
	} else {
		sb.WriteString(strings.Join(resultColumns, protosql.SQL_COMMA))
	}

	sb.WriteString(protosql.SQL_FROM)

	dbtableName := sqldb.BuildDbTableName(tableName, dbschema, dbdialect)
	sb.WriteString(dbtableName)

	sb.WriteString(protosql.SQL_WHERE)

	if len(keyColumns) == 0 {
		primaryKeyFieldNames := pdbutil.GetPrimaryKeyFieldDescs(msgDesc, msgFieldDescs, false)
		keyColumns = make([]string, 0, len(primaryKeyFieldNames))
		for fieldName := range primaryKeyFieldNames {
			keyColumns = append(keyColumns, fieldName)
		}

		if len(keyColumns) == 0 {
			return "", nil, fmt.Errorf("no primary key field for table %s", tableName)
		}
	} else {
		if limitPkUk {
			primaryOrUniqueKeyFieldNames := pdbutil.GetPrimaryKeyOrUniqueFieldDescs(msgDesc, msgFieldDescs, false)
			matchedConstraint := false
			for _, constraint := range primaryOrUniqueKeyFieldNames {
				if keyColumnsMatchConstraint(keyColumns, constraint) {
					matchedConstraint = true
					break
				}
			}
			if !matchedConstraint {
				return "", nil, fmt.Errorf("columns [%s] do not exactly match any primary or unique key of table %s", strings.Join(keyColumns, ","), tableName)
			}
		}
	}

	firstPlaceholder := true
	placeholder := dbdialect.Placeholder()
	sqlParaNo := 1

	for _, fieldName := range keyColumns {
		if firstPlaceholder {
			firstPlaceholder = false
		} else {
			sb.WriteString(protosql.SQL_AND)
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

		fieldDesc := findFieldDescByNameFold(msgDesc, fieldName)
		var val any
		if fieldDesc == nil {
			val, err = pdbutil.GetField(msg, fieldName)
		} else {
			val, err = getSQLFieldValue(msg, fieldDesc)
		}
		if err != nil {
			return "", nil, err
		}
		sqlVals = append(sqlVals, val)
	}

	sb.WriteString(protosql.SQL_LIMIT_1)

	sqlStr = sb.String()

	return sqlStr, sqlVals, nil
}

func keyColumnsMatchConstraint(keyColumns []string, constraint *pdbutil.TuniqueConstraints) bool {
	if constraint == nil || len(keyColumns) != len(constraint.Fields) {
		return false
	}

	keyColumnSet := make(map[string]struct{}, len(keyColumns))
	for _, fieldName := range keyColumns {
		keyColumnSet[strings.ToLower(fieldName)] = struct{}{}
	}
	if len(keyColumnSet) != len(keyColumns) {
		return false
	}

	for fieldName := range constraint.Fields {
		if _, ok := keyColumnSet[strings.ToLower(fieldName)]; !ok {
			return false
		}
	}
	return true
}

func findFieldDescByNameFold(msgDesc protoreflect.MessageDescriptor, fieldName string) protoreflect.FieldDescriptor {
	fields := msgDesc.Fields()
	if fieldDesc := fields.ByName(protoreflect.Name(fieldName)); fieldDesc != nil {
		return fieldDesc
	}
	for i := 0; i < fields.Len(); i++ {
		fieldDesc := fields.Get(i)
		if strings.EqualFold(fieldName, string(fieldDesc.Name())) || strings.EqualFold(fieldName, fieldDesc.TextName()) {
			return fieldDesc
		}
	}
	return nil
}
