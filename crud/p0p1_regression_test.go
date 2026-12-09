package crud

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/ygrpc/protodb"
	"github.com/ygrpc/protodb/protosql"
	"github.com/ygrpc/protodb/sqldb"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestSetProtoMsgField_GeneratedProtoMapMessageAndRepeatedMessage(t *testing.T) {
	st := &structpb.Struct{}
	mapField := st.ProtoReflect().Descriptor().Fields().ByName("fields")
	if err := SetProtoMsgField(st, mapField, `{"k":"v"}`); err != nil {
		t.Fatalf("SetProtoMsgField generated map: %v", err)
	}
	if got := st.Fields["k"].GetStringValue(); got != "v" {
		t.Fatalf("generated map value = %q, want v", got)
	}

	file := &descriptorpb.FileDescriptorProto{}
	listField := file.ProtoReflect().Descriptor().Fields().ByName("message_type")
	if err := SetProtoMsgField(file, listField, `[{"name":"A"},{"name":"B"}]`); err != nil {
		t.Fatalf("SetProtoMsgField generated repeated message: %v", err)
	}
	if len(file.MessageType) != 2 || file.MessageType[0].GetName() != "A" || file.MessageType[1].GetName() != "B" {
		t.Fatalf("unexpected generated repeated message: %#v", file.MessageType)
	}
}

func TestSetProtoMsgFieldDirect_FormatsTimeUUIDAndJSONForStringFields(t *testing.T) {
	msg := &protodb.TableQueryReq{}
	fd := msg.ProtoReflect().Descriptor().Fields().ByName("TableName")
	for _, tc := range []struct {
		name  string
		value any
		want  string
	}{
		{"time", time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC), "2026-01-02 03:04:05"},
		{"uuid", [16]byte{1}, "01000000-0000-0000-0000-000000000000"},
		{"json", map[string]any{"k": "v"}, `{"k":"v"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := setProtoMsgFieldDirect(msg, fd, tc.value); err != nil {
				t.Fatalf("setProtoMsgFieldDirect: %v", err)
			}
			if got := msg.GetTableName(); got != tc.want {
				t.Fatalf("TableName = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestSetProtoMsgField_RepeatedUint64_JSONPreservesLargeInteger(t *testing.T) {
	msgDesc, u64Field, _, _, _ := buildTestArrayDescriptors(t)
	msg := dynamicpb.NewMessage(msgDesc)
	if err := SetProtoMsgField(msg, u64Field, `[9223372036854775807]`); err != nil {
		t.Fatalf("SetProtoMsgField: %v", err)
	}
	list := msg.ProtoReflect().Get(u64Field).List()
	if list.Len() != 1 || list.Get(0).Uint() != 9223372036854775807 {
		t.Fatalf("large integer was not preserved: %#v", list)
	}
}

func TestParseScalarJSONArray_PreservesLargeIntegersAndBytes(t *testing.T) {
	got, err := parseScalarJSONArray(protoreflect.Int64Kind, `[9007199254740993]`)
	if err != nil {
		t.Fatalf("parse int64 array: %v", err)
	}
	if values := got.([]int64); len(values) != 1 || values[0] != 9007199254740993 {
		t.Fatalf("int64 array = %#v, want exact integer", got)
	}
	got, err = parseScalarJSONArray(protoreflect.BytesKind, `["AQI="]`)
	if err != nil {
		t.Fatalf("parse bytes array: %v", err)
	}
	if values := got.([][]byte); len(values) != 1 || !bytes.Equal(values[0], []byte{1, 2}) {
		t.Fatalf("bytes array = %#v, want [[1 2]]", got)
	}
}

func TestParseScalarJSONArray_Uint64RejectsPostgresBigintOverflow(t *testing.T) {
	if _, err := parseScalarJSONArray(protoreflect.Uint64Kind, `[9223372036854775808]`); err == nil {
		t.Fatal("expected PostgreSQL bigint overflow error")
	}
}

func TestEncodeSQLArg_TypedNilMessageReturnsNil(t *testing.T) {
	file := &descriptorpb.FileDescriptorProto{}
	optionsField := file.ProtoReflect().Descriptor().Fields().ByName("options")
	var typedNil *descriptorpb.FileOptions
	got, err := EncodeSQLArg(optionsField, sqldb.Postgres, typedNil)
	if err != nil {
		t.Fatalf("EncodeSQLArg: %v", err)
	}
	if got != nil {
		t.Fatalf("typed nil encoded as %#v, want nil", got)
	}
}

func TestGetSQLFieldValue_UsesProtoreflectForSnakeDynamicMessage(t *testing.T) {
	msgDesc, _, _, subsField, subMsgDesc := buildTestArrayDescriptors(t)
	msg := dynamicpb.NewMessage(msgDesc)
	list := msg.ProtoReflect().Mutable(subsField).List()
	sub := dynamicpb.NewMessage(subMsgDesc)
	sub.ProtoReflect().Set(subMsgDesc.Fields().ByName("name"), protoreflect.ValueOfString("snake"))
	list.Append(protoreflect.ValueOfMessage(sub.ProtoReflect()))

	got, err := getSQLFieldValue(msg, subsField)
	if err != nil {
		t.Fatalf("getSQLFieldValue: %v", err)
	}
	if _, ok := got.(protoreflect.List); !ok {
		t.Fatalf("getSQLFieldValue returned %T, want protoreflect.List", got)
	}
}

func TestTableQueryBuildSql_OffsetWithoutLimitGetsDialectLimit(t *testing.T) {
	msgDesc := (&protodb.TableQueryReq{}).ProtoReflect().Descriptor()
	for _, tc := range []struct {
		dialect sqldb.TDBDialect
		want    string
	}{
		{sqldb.Mysql, "LIMIT 18446744073709551615"},
		{sqldb.SQLite, "LIMIT -1"},
	} {
		db := &sqldb.DBWithDialect{Executor: dummyDB2{}, Dialect: tc.dialect}
		sqlStr, _, err := TableQueryBuildSql(db, msgDesc, &protodb.TableQueryReq{
			TableName: string(msgDesc.Name()),
			Offset:    5,
		}, "", nil)
		if err != nil {
			t.Fatalf("TableQueryBuildSql %v: %v", tc.dialect, err)
		}
		if !strings.Contains(sqlStr, tc.want) {
			t.Fatalf("%v SQL %q does not contain %q", tc.dialect, sqlStr, tc.want)
		}
	}
}

func TestBuildWhere2Condition_MysqlHasKeyUsesQuotedJSONPath(t *testing.T) {
	msgDesc := (&protodb.TableQueryReq{}).ProtoReflect().Descriptor()
	whereField := msgDesc.Fields().ByName("Where")
	cond, args, _, err := buildWhere2Condition(sqldb.Mysql, protosql.SQL_QUESTION, 1, whereField, protodb.WhereOperator_WOP_HAS_KEY, `a b\"key`)
	if err != nil {
		t.Fatalf("buildWhere2Condition: %v", err)
	}
	if !strings.Contains(cond, `CONCAT('$."', REPLACE(REPLACE(?, CHAR(92), CONCAT(CHAR(92), CHAR(92))), '"', CONCAT(CHAR(92), '"')), '"'))`) {
		t.Fatalf("unexpected MySQL JSON path condition: %s", cond)
	}
	if len(args) != 1 || args[0] != `a b\"key` {
		t.Fatalf("unexpected args: %#v", args)
	}
}

func TestSetProtoMsgField_PGArrayNullMapsToScalarZeroValue(t *testing.T) {
	msgDesc, u64Field, strsField, _, _ := buildTestArrayDescriptors(t)

	msgU64 := dynamicpb.NewMessage(msgDesc)
	if err := SetProtoMsgField(msgU64, u64Field, `{1,NULL,3}`); err != nil {
		t.Fatalf("SetProtoMsgField uint64 PG array with NULL: %v", err)
	}
	u64List := msgU64.ProtoReflect().Get(u64Field).List()
	if u64List.Len() != 3 || u64List.Get(0).Uint() != 1 || u64List.Get(1).Uint() != 0 || u64List.Get(2).Uint() != 3 {
		t.Fatalf("unexpected uint64 list: %#v", u64List)
	}

	msgStr := dynamicpb.NewMessage(msgDesc)
	if err := SetProtoMsgField(msgStr, strsField, `{"NULL",NULL,"a"}`); err != nil {
		t.Fatalf("SetProtoMsgField string PG array with NULL: %v", err)
	}
	strList := msgStr.ProtoReflect().Get(strsField).List()
	if strList.Len() != 3 || strList.Get(0).String() != "NULL" || strList.Get(1).String() != "" || strList.Get(2).String() != "a" {
		t.Fatalf("unexpected string list: %#v", strList)
	}
}
