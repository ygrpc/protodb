package crud

import (
	"strconv"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/ygrpc/protodb"
	"github.com/ygrpc/protodb/sqldb"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
	"google.golang.org/protobuf/types/dynamicpb"
)

func buildCRUDMySQLMessageDesc(t *testing.T) (protoreflect.MessageDescriptor, protoreflect.FieldDescriptor, protoreflect.FieldDescriptor, protoreflect.FieldDescriptor) {
	t.Helper()

	idOpts := &descriptorpb.FieldOptions{}
	proto.SetExtension(idOpts, protodb.E_Pdb, &protodb.PDBField{Primary: true, NoInsert: true})

	fdp := &descriptorpb.FileDescriptorProto{
		Syntax:  strPtr("proto3"),
		Name:    strPtr("crud_mysql_test.proto"),
		Package: strPtr("test"),
		MessageType: []*descriptorpb.DescriptorProto{
			{
				Name: strPtr("User"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:    strPtr("id"),
						Number:  int32Ptr(1),
						Label:   descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:    descriptorpb.FieldDescriptorProto_TYPE_INT64.Enum(),
						Options: idOpts,
					},
					{
						Name:   strPtr("name"),
						Number: int32Ptr(2),
						Label:  descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:   descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
					},
					{
						Name:   strPtr("tags"),
						Number: int32Ptr(3),
						Label:  descriptorpb.FieldDescriptorProto_LABEL_REPEATED.Enum(),
						Type:   descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
					},
				},
			},
		},
	}

	fd, err := protodesc.NewFile(fdp, nil)
	if err != nil {
		t.Fatalf("protodesc.NewFile: %v", err)
	}

	msgDesc := fd.Messages().ByName("User")
	return msgDesc, msgDesc.Fields().ByName("id"), msgDesc.Fields().ByName("name"), msgDesc.Fields().ByName("tags")
}

func newUserMessage(t *testing.T, id int64, name string, tags []string) (proto.Message, protoreflect.MessageDescriptor) {
	t.Helper()

	msgDesc, idField, nameField, tagsField := buildCRUDMySQLMessageDesc(t)
	msg := dynamicpb.NewMessage(msgDesc)
	if id != 0 {
		msg.ProtoReflect().Set(idField, protoreflect.ValueOfInt64(id))
	}
	if name != "" {
		msg.ProtoReflect().Set(nameField, protoreflect.ValueOfString(name))
	}
	if tags != nil {
		list := msg.ProtoReflect().Mutable(tagsField).List()
		for _, tag := range tags {
			list.Append(protoreflect.ValueOfString(tag))
		}
	}
	return msg, msgDesc
}

func TestEncodeSQLArg_RepeatedString_MysqlJSON(t *testing.T) {
	_, _, _, tagsField := buildCRUDMySQLMessageDesc(t)
	v, err := EncodeSQLArg(tagsField, sqldb.Mysql, []string{"a", "b"})
	if err != nil {
		t.Fatalf("EncodeSQLArg: %v", err)
	}
	s, ok := v.(string)
	if !ok {
		t.Fatalf("expected string, got %T", v)
	}
	if s != "[\"a\",\"b\"]" {
		t.Fatalf("unexpected json: %s", s)
	}
}

func TestMysqlSupportsReturning(t *testing.T) {
	if mysqlSupportsReturning(sqldb.Mysql) {
		t.Fatalf("mysql should not use RETURNING")
	}
	if !mysqlSupportsReturning(sqldb.Postgres) {
		t.Fatalf("postgres should support RETURNING")
	}
}

func TestSQLBuildersRejectEmptyInsertAndUpdates(t *testing.T) {
	msg, desc := newUserMessage(t, 1, "", nil)
	noInsertOptions := &descriptorpb.FieldOptions{}
	proto.SetExtension(noInsertOptions, protodb.E_Pdb, &protodb.PDBField{NoInsert: true})
	fdp := &descriptorpb.FileDescriptorProto{
		Syntax:  strPtr("proto3"),
		Name:    strPtr("crud_empty_insert_test.proto"),
		Package: strPtr("test"),
		MessageType: []*descriptorpb.DescriptorProto{{
			Name: strPtr("EmptyInsert"),
			Field: []*descriptorpb.FieldDescriptorProto{{
				Name: strPtr("value"), Number: int32Ptr(1),
				Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
				Type:  descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(), Options: noInsertOptions,
			}},
		}},
	}
	fd, err := protodesc.NewFile(fdp, nil)
	if err != nil {
		t.Fatal(err)
	}
	emptyDesc := fd.Messages().ByName("EmptyInsert")
	_, _, err = dbBuildSqlInsert(dynamicpb.NewMessage(emptyDesc), 0, "", "EmptyInsert", emptyDesc, emptyDesc.Fields(), sqldb.Postgres, false)
	if err == nil || err.Error() != "no field need insert" {
		t.Fatalf("empty insert error = %v, want no field need insert", err)
	}
	if _, _, err := dbBuildSqlUpdate(msg, 1, "", "User", desc, desc.Fields(), sqldb.Postgres, false); err == nil || err.Error() != "no field need update" {
		t.Fatalf("empty update error = %v, want no field need update", err)
	}
	if _, _, err := dbBuildSqlUpdatePartial(msg, []string{"id"}, "", "User", desc, desc.Fields(), sqldb.Postgres, false); err == nil || err.Error() != "no field need update" {
		t.Fatalf("empty partial update error = %v, want no field need update", err)
	}
}

func TestMysqlPopulateInsertPrimaryKey_FromLastInsertID(t *testing.T) {
	msg, msgDesc := newUserMessage(t, 0, "alice", []string{"a", "b"})
	idField := msgDesc.Fields().ByName("id")

	if err := mysqlPopulateInsertPrimaryKey(msg, msgDesc, msgDesc.Fields(), sqlmock.NewResult(7, 1)); err != nil {
		t.Fatalf("mysqlPopulateInsertPrimaryKey: %v", err)
	}
	if got := msg.ProtoReflect().Get(idField).Int(); got != 7 {
		t.Fatalf("unexpected id: %d", got)
	}
}

func TestMysqlCloneMessageWithInsertPrimaryKeyDoesNotMutateOriginal(t *testing.T) {
	msg, msgDesc := newUserMessage(t, 0, "alice", nil)
	idField := msgDesc.Fields().ByName("id")

	cloned, err := mysqlCloneMessageWithInsertPrimaryKey(msg, msgDesc, msgDesc.Fields(), sqlmock.NewResult(7, 1))
	if err != nil {
		t.Fatalf("mysqlCloneMessageWithInsertPrimaryKey: %v", err)
	}
	if got := msg.ProtoReflect().Get(idField).Int(); got != 0 {
		t.Fatalf("original id = %d, want unchanged zero", got)
	}
	if got := cloned.ProtoReflect().Get(idField).Int(); got != 7 {
		t.Fatalf("cloned id = %d, want 7", got)
	}
}

func TestMysqlPopulateInsertPrimaryKeyRejectsInt32Overflow(t *testing.T) {
	idOptions := &descriptorpb.FieldOptions{}
	proto.SetExtension(idOptions, protodb.E_Pdb, &protodb.PDBField{Primary: true, NoInsert: true})
	file := &descriptorpb.FileDescriptorProto{
		Syntax:  strPtr("proto3"),
		Name:    strPtr("crud_mysql_int32_test.proto"),
		Package: strPtr("test"),
		MessageType: []*descriptorpb.DescriptorProto{{
			Name: strPtr("NarrowKey"),
			Field: []*descriptorpb.FieldDescriptorProto{{
				Name:    strPtr("id"),
				Number:  int32Ptr(1),
				Label:   descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
				Type:    descriptorpb.FieldDescriptorProto_TYPE_INT32.Enum(),
				Options: idOptions,
			}},
		}},
	}
	fd, err := protodesc.NewFile(file, nil)
	if err != nil {
		t.Fatal(err)
	}
	desc := fd.Messages().ByName("NarrowKey")
	msg := dynamicpb.NewMessage(desc)
	if err := mysqlPopulateInsertPrimaryKey(msg, desc, desc.Fields(), sqlmock.NewResult(1<<31, 1)); err == nil {
		t.Fatal("expected int32 overflow error")
	}
	if msg.ProtoReflect().Has(desc.Fields().ByName("id")) {
		t.Fatal("overflow mutated the message")
	}
}

func TestMysqlPopulateInsertPrimaryKeyRejectsUint32OverflowAndNegativeID(t *testing.T) {
	idOptions := &descriptorpb.FieldOptions{}
	proto.SetExtension(idOptions, protodb.E_Pdb, &protodb.PDBField{Primary: true, NoInsert: true})
	file := &descriptorpb.FileDescriptorProto{
		Syntax:  strPtr("proto3"),
		Name:    strPtr("crud_mysql_uint32_test.proto"),
		Package: strPtr("test"),
		MessageType: []*descriptorpb.DescriptorProto{{
			Name: strPtr("UnsignedKey"),
			Field: []*descriptorpb.FieldDescriptorProto{{
				Name: strPtr("id"), Number: int32Ptr(1),
				Label: descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
				Type:  descriptorpb.FieldDescriptorProto_TYPE_UINT32.Enum(), Options: idOptions,
			}},
		}},
	}
	fd, err := protodesc.NewFile(file, nil)
	if err != nil {
		t.Fatal(err)
	}
	desc := fd.Messages().ByName("UnsignedKey")
	idField := desc.Fields().ByName("id")

	for _, lastInsertID := range []int64{1 << 32, -1} {
		t.Run(strconv.FormatInt(lastInsertID, 10), func(t *testing.T) {
			msg := dynamicpb.NewMessage(desc)
			if err := mysqlPopulateInsertPrimaryKey(msg, desc, desc.Fields(), sqlmock.NewResult(lastInsertID, 1)); err == nil {
				t.Fatalf("expected error for LastInsertId %d", lastInsertID)
			}
			if msg.ProtoReflect().Has(idField) {
				t.Fatalf("failed conversion mutated message for LastInsertId %d", lastInsertID)
			}
		})
	}
}

func TestMysqlPopulateInsertPrimaryKey_KeepsExistingKey(t *testing.T) {
	msg, msgDesc := newUserMessage(t, 9, "alice", nil)
	idField := msgDesc.Fields().ByName("id")

	if err := mysqlPopulateInsertPrimaryKey(msg, msgDesc, msgDesc.Fields(), sqlmock.NewResult(7, 1)); err != nil {
		t.Fatalf("mysqlPopulateInsertPrimaryKey: %v", err)
	}
	if got := msg.ProtoReflect().Get(idField).Int(); got != 9 {
		t.Fatalf("unexpected id overwrite: %d", got)
	}
}
