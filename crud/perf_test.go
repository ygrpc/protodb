package crud

import (
	"encoding/json"
	"testing"

	"github.com/ygrpc/protodb"
	"github.com/ygrpc/protodb/sqldb"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestTableQueryBuildSql_DeterministicWhereOrder(t *testing.T) {
	msgDesc := (&protodb.TableQueryReq{}).ProtoReflect().Descriptor()
	db := &sqldb.DBWithDialect{Executor: dummyDB2{}, Dialect: sqldb.Postgres}
	req := &protodb.TableQueryReq{
		TableName: string(msgDesc.Name()),
		Where: map[string]string{
			"TableName":  "users",
			"SchemeName": "public",
		},
		Where2: map[string]string{
			"Limit":  "10",
			"Offset": "5",
		},
		Where2Operator: map[string]protodb.WhereOperator{
			"Limit":  protodb.WhereOperator_WOP_GTE,
			"Offset": protodb.WhereOperator_WOP_LTE,
		},
	}

	wantSQL, wantArgs, err := TableQueryBuildSql(db, msgDesc, req, "", nil)
	if err != nil {
		t.Fatalf("TableQueryBuildSql: %v", err)
	}
	for i := 0; i < 20; i++ {
		gotSQL, gotArgs, err := TableQueryBuildSql(db, msgDesc, req, "", nil)
		if err != nil {
			t.Fatalf("TableQueryBuildSql iteration %d: %v", i, err)
		}
		if gotSQL != wantSQL {
			t.Fatalf("non-deterministic SQL on iteration %d:\ngot:  %s\nwant: %s", i, gotSQL, wantSQL)
		}
		if len(gotArgs) != len(wantArgs) {
			t.Fatalf("args len mismatch on iteration %d: got %d, want %d", i, len(gotArgs), len(wantArgs))
		}
		for j := range wantArgs {
			if gotArgs[j] != wantArgs[j] {
				t.Fatalf("arg[%d] mismatch on iteration %d: got %#v, want %#v", j, i, gotArgs[j], wantArgs[j])
			}
		}
	}
}

func TestEncodeSQLArg_SinglePassMapAndRepeatedMessage(t *testing.T) {
	st := &structpb.Struct{
		Fields: map[string]*structpb.Value{
			"plain":   structpb.NewStringValue("ok"),
			`a"b\c中文`: structpb.NewNumberValue(42),
		},
	}
	mapField := st.ProtoReflect().Descriptor().Fields().ByName("fields")
	encodedMap, err := EncodeSQLArg(mapField, sqldb.Postgres, st.ProtoReflect().Get(mapField).Map())
	if err != nil {
		t.Fatalf("EncodeSQLArg protoreflect.Map: %v", err)
	}
	var decoded map[string]any
	if err := json.Unmarshal([]byte(encodedMap.(string)), &decoded); err != nil {
		t.Fatalf("unmarshal encoded map %q: %v", encodedMap, err)
	}
	if decoded["plain"] != "ok" || decoded[`a"b\c中文`] != float64(42) {
		t.Fatalf("unexpected decoded map: %#v", decoded)
	}
	wantEncodedMap, err := json.Marshal(map[string]json.RawMessage{
		"plain":   json.RawMessage(`"ok"`),
		`a"b\c中文`: json.RawMessage(`42`),
	})
	if err != nil {
		t.Fatalf("marshal expected map: %v", err)
	}
	if encodedMap != string(wantEncodedMap) {
		t.Fatalf("encoded map order/format = %s, want %s", encodedMap, wantEncodedMap)
	}

	file := &descriptorpb.FileDescriptorProto{
		MessageType: []*descriptorpb.DescriptorProto{
			{Name: strPtr("Alpha")},
			nil,
			{Name: strPtr("Beta")},
		},
	}
	listField := file.ProtoReflect().Descriptor().Fields().ByName("message_type")
	encodedList, err := EncodeSQLArg(listField, sqldb.Postgres, file.MessageType)
	if err != nil {
		t.Fatalf("EncodeSQLArg repeated message: %v", err)
	}
	var decodedList []map[string]any
	if err := json.Unmarshal([]byte(encodedList.(string)), &decodedList); err != nil {
		t.Fatalf("unmarshal encoded list %q: %v", encodedList, err)
	}
	if len(decodedList) != 2 || decodedList[0]["name"] != "Alpha" || decodedList[1]["name"] != "Beta" {
		t.Fatalf("unexpected decoded list: %#v", decodedList)
	}

	protoListArg, err := EncodeSQLArg(listField, sqldb.Postgres, file.ProtoReflect().Get(listField).List())
	if err != nil {
		t.Fatalf("EncodeSQLArg protoreflect.List: %v", err)
	}
	var decodedProtoList []map[string]any
	if err := json.Unmarshal([]byte(protoListArg.(string)), &decodedProtoList); err != nil {
		t.Fatalf("unmarshal encoded protoreflect list %q: %v", protoListArg, err)
	}
	if len(decodedProtoList) != 2 || decodedProtoList[0]["name"] != "Alpha" || decodedProtoList[1]["name"] != "Beta" {
		t.Fatalf("unexpected decoded protoreflect list: %#v", decodedProtoList)
	}
}

func TestEncodeSQLArg_JSONKeyCompatibilityWithStdlib(t *testing.T) {
	keys := []string{
		"",
		"simple_key-123",
		"control\x00\x01\n\r\t\x1f",
		`<tag>&"quote"\slash`,
		"中文🚀\u2028\u2029",
		string([]byte{0xff, 0xfe, 'a'}),
	}
	for _, k := range keys {
		buf := acquireJSONEncodeBuf()
		if err := writeJSONKey(buf, k); err != nil {
			releaseJSONEncodeBuf(buf)
			t.Fatalf("writeJSONKey(%q): %v", k, err)
		}
		got := buf.String()
		releaseJSONEncodeBuf(buf)

		wantBytes, err := json.Marshal(k)
		if err != nil {
			t.Fatalf("json.Marshal(%q): %v", k, err)
		}
		if got != string(wantBytes) {
			t.Fatalf("writeJSONKey(%q) = %s, want %s", k, got, string(wantBytes))
		}
	}

	// Verify non-string map keys (int64) produce valid JSON matching encoding/json.
	mapField := (&structpb.Struct{}).ProtoReflect().Descriptor().Fields().ByName("fields")
	intKeyMap := map[int64]*structpb.Value{
		-1: structpb.NewStringValue("neg"),
		42: structpb.NewNumberValue(7),
	}
	encodedIntMap, err := EncodeSQLArg(mapField, sqldb.Postgres, intKeyMap)
	if err != nil {
		t.Fatalf("EncodeSQLArg int64 map: %v", err)
	}
	var decodedInt map[string]any
	if err := json.Unmarshal([]byte(encodedIntMap.(string)), &decodedInt); err != nil {
		t.Fatalf("unmarshal int64 map %q: %v", encodedIntMap, err)
	}
	if decodedInt["-1"] != "neg" || decodedInt["42"] != float64(7) {
		t.Fatalf("unexpected decoded int64 map: %#v", decodedInt)
	}
}
