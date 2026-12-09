package pdbutil

import (
	"testing"

	"github.com/ygrpc/protodb"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/descriptorpb"
)

func TestIsZeroValue(t *testing.T) {
	type args struct {
		val interface{}
	}
	tests := []struct {
		name string
		args args
		want bool
	}{
		{
			name: "zero int",
			args: args{
				val: 0,
			},
			want: true,
		},
		{
			name: "zero string",
			args: args{
				val: "",
			},
			want: true,
		},
		//dobule 0.0
		{
			name: "zero double",
			args: args{
				val: 0.0,
			},
			want: true,
		},
		//float 0.0
		{
			name: "zero float",
			args: args{
				val: float32(0.0),
			},
			want: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsZeroValue(tt.args.val); got != tt.want {
				t.Errorf("IsZeroValue() = %v, want %v", got, tt.want)
			}
		})
	}
}

var isZeroValueSink bool

func BenchmarkIsZeroValueScalars(b *testing.B) {
	vals := []any{
		0,
		int32(0),
		int64(1),
		uint32(0),
		uint64(1),
		float32(0),
		float64(1),
		"",
		"abc",
		false,
	}

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		for _, val := range vals {
			isZeroValueSink = IsZeroValue(val)
		}
	}
}

var buildMsgFieldsMapSink map[string]protoreflect.FieldDescriptor

func BenchmarkBuildMsgFieldsMapAllFields(b *testing.B) {
	fields := (&protodb.TableQueryReq{}).ProtoReflect().Descriptor().Fields()

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		buildMsgFieldsMapSink = BuildMsgFieldsMap(nil, fields, true)
	}
}

func BenchmarkBuildMsgFieldsMapSelectedFields(b *testing.B) {
	fields := (&protodb.TableQueryReq{}).ProtoReflect().Descriptor().Fields()
	fieldNames := []string{"SchemeName", "TableName", "Limit", "Offset"}

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		buildMsgFieldsMapSink = BuildMsgFieldsMap(fieldNames, fields, true)
	}
}

func TestGetPDBCacheSeparatesFilesWithSameFullName(t *testing.T) {
	fieldWithoutOption := buildPDBTestField(t, "pdb_cache_a.proto", false)
	fieldWithOption := buildPDBTestField(t, "pdb_cache_b.proto", true)

	pdb, found := GetPDB(fieldWithoutOption)
	if found || pdb != EmptyPDB {
		t.Fatalf("GetPDB without option = (%#v, %v), want EmptyPDB,false", pdb, found)
	}

	pdb, found = GetPDB(fieldWithOption)
	if !found || !pdb.IsPrimary() {
		t.Fatalf("GetPDB with option = (%#v, %v), want primary,true", pdb, found)
	}

	pdb, found = GetPDB(fieldWithoutOption)
	if found || pdb != EmptyPDB {
		t.Fatalf("GetPDB without option after cached peer = (%#v, %v), want EmptyPDB,false", pdb, found)
	}
}

func TestGetPDBCacheSeparatesDescriptorInstancesWithSameName(t *testing.T) {
	fieldWithoutOption := buildPDBTestField(t, "pdb_cache_same.proto", false)
	fieldWithOption := buildPDBTestField(t, "pdb_cache_same.proto", true)

	pdb, found := GetPDB(fieldWithoutOption)
	if found || pdb != EmptyPDB {
		t.Fatalf("GetPDB without option = (%#v, %v), want EmptyPDB,false", pdb, found)
	}

	pdb, found = GetPDB(fieldWithOption)
	if !found || !pdb.IsPrimary() {
		t.Fatalf("GetPDB with option from same descriptor name = (%#v, %v), want primary,true", pdb, found)
	}

	pdb, found = GetPDB(fieldWithoutOption)
	if found || pdb != EmptyPDB {
		t.Fatalf("GetPDB without option after same-name peer = (%#v, %v), want EmptyPDB,false", pdb, found)
	}
}

func TestBuildMsgFieldsMapCacheSeparatesFilesWithSameFullName(t *testing.T) {
	msgA := buildFieldMapTestMessage(t, "field_map_cache_a.proto", "id")
	msgB := buildFieldMapTestMessage(t, "field_map_cache_b.proto", "email")

	fieldsA := BuildMsgFieldsMap(nil, msgA.Fields(), true)
	if _, ok := fieldsA["id"]; !ok {
		t.Fatalf("fieldsA missing id: %#v", fieldsA)
	}
	if _, ok := fieldsA["email"]; ok {
		t.Fatalf("fieldsA unexpectedly contains email: %#v", fieldsA)
	}

	fieldsB := BuildMsgFieldsMap(nil, msgB.Fields(), true)
	if _, ok := fieldsB["email"]; !ok {
		t.Fatalf("fieldsB missing email: %#v", fieldsB)
	}
	if _, ok := fieldsB["id"]; ok {
		t.Fatalf("fieldsB unexpectedly contains id: %#v", fieldsB)
	}

	fieldsA = BuildMsgFieldsMap(nil, msgA.Fields(), true)
	if _, ok := fieldsA["id"]; !ok {
		t.Fatalf("fieldsA missing id after peer cache: %#v", fieldsA)
	}
	if _, ok := fieldsA["email"]; ok {
		t.Fatalf("fieldsA contains email after peer cache: %#v", fieldsA)
	}
}

func TestBuildMsgFieldsMapCacheSeparatesDescriptorInstancesWithSameName(t *testing.T) {
	msgA := buildFieldMapTestMessage(t, "field_map_cache_same.proto", "id")
	msgB := buildFieldMapTestMessage(t, "field_map_cache_same.proto", "email")

	fieldsA := BuildMsgFieldsMap(nil, msgA.Fields(), true)
	if _, ok := fieldsA["id"]; !ok {
		t.Fatalf("fieldsA missing id: %#v", fieldsA)
	}
	if _, ok := fieldsA["email"]; ok {
		t.Fatalf("fieldsA unexpectedly contains email: %#v", fieldsA)
	}

	fieldsB := BuildMsgFieldsMap(nil, msgB.Fields(), true)
	if _, ok := fieldsB["email"]; !ok {
		t.Fatalf("fieldsB missing email: %#v", fieldsB)
	}
	if _, ok := fieldsB["id"]; ok {
		t.Fatalf("fieldsB unexpectedly contains id: %#v", fieldsB)
	}

	fieldsA = BuildMsgFieldsMap(nil, msgA.Fields(), true)
	if _, ok := fieldsA["id"]; !ok {
		t.Fatalf("fieldsA missing id after same-name peer cache: %#v", fieldsA)
	}
	if _, ok := fieldsA["email"]; ok {
		t.Fatalf("fieldsA contains email after same-name peer cache: %#v", fieldsA)
	}
}

var pdbSink *protodb.PDBField
var pdbFoundSink bool

func BenchmarkGetPDBCacheHit(b *testing.B) {
	field := buildPDBTestField(b, "pdb_cache_bench.proto", true)
	GetPDB(field)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pdbSink, pdbFoundSink = GetPDB(field)
	}
}

func BenchmarkGetPDBDirectExtensionRead(b *testing.B) {
	field := buildPDBTestField(b, "pdb_direct_bench.proto", true)

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		opts := field.Options()
		if opts == nil || !proto.HasExtension(opts, protodb.E_Pdb) {
			pdbSink, pdbFoundSink = EmptyPDB, false
			continue
		}
		pdbSink, pdbFoundSink = proto.GetExtension(opts, protodb.E_Pdb).(*protodb.PDBField)
	}
}

func BenchmarkGetPDBCacheHitNoOption(b *testing.B) {
	field := buildPDBTestField(b, "pdb_cache_no_option_bench.proto", false)
	GetPDB(field)

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pdbSink, pdbFoundSink = GetPDB(field)
	}
}

func BenchmarkGetPDBDirectNoOptionRead(b *testing.B) {
	field := buildPDBTestField(b, "pdb_direct_no_option_bench.proto", false)

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		opts := field.Options()
		if opts == nil || !proto.HasExtension(opts, protodb.E_Pdb) {
			pdbSink, pdbFoundSink = EmptyPDB, false
			continue
		}
		pdbSink, pdbFoundSink = proto.GetExtension(opts, protodb.E_Pdb).(*protodb.PDBField)
	}
}

var primaryKeyFieldsSink map[string]protoreflect.FieldDescriptor
var uniqueFieldsSink map[string]*TuniqueConstraints

func BenchmarkGetPrimaryKeyFieldDescs(b *testing.B) {
	msgDesc := buildPDBTestMessage(b, "pdb_primary_bench.proto")
	fields := msgDesc.Fields()

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		primaryKeyFieldsSink = GetPrimaryKeyFieldDescs(msgDesc, fields, false)
	}
}

func BenchmarkGetPrimaryKeyOrUniqueFieldDescs(b *testing.B) {
	msgDesc := buildPDBTestMessage(b, "pdb_unique_bench.proto")
	fields := msgDesc.Fields()

	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		uniqueFieldsSink = GetPrimaryKeyOrUniqueFieldDescs(msgDesc, fields, false)
	}
}

func buildPDBTestField(tb testing.TB, fileName string, withOption bool) protoreflect.FieldDescriptor {
	tb.Helper()

	field := &descriptorpb.FieldDescriptorProto{
		Name:   testStringPtr("id"),
		Number: testInt32Ptr(1),
		Label:  descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
		Type:   descriptorpb.FieldDescriptorProto_TYPE_INT64.Enum(),
	}
	if withOption {
		opts := &descriptorpb.FieldOptions{}
		proto.SetExtension(opts, protodb.E_Pdb, &protodb.PDBField{Primary: true})
		field.Options = opts
	}

	fd, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name:    testStringPtr(fileName),
		Package: testStringPtr("cachetest"),
		MessageType: []*descriptorpb.DescriptorProto{
			{
				Name:  testStringPtr("Msg"),
				Field: []*descriptorpb.FieldDescriptorProto{field},
			},
		},
		Syntax: testStringPtr("proto3"),
	}, nil)
	if err != nil {
		tb.Fatalf("protodesc.NewFile: %v", err)
	}
	return fd.Messages().ByName("Msg").Fields().ByName("id")
}

func buildPDBTestMessage(tb testing.TB, fileName string) protoreflect.MessageDescriptor {
	tb.Helper()

	primaryOpts := &descriptorpb.FieldOptions{}
	proto.SetExtension(primaryOpts, protodb.E_Pdb, &protodb.PDBField{Primary: true})
	uniqueOpts := &descriptorpb.FieldOptions{}
	proto.SetExtension(uniqueOpts, protodb.E_Pdb, &protodb.PDBField{Unique: true})

	fd, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name:    testStringPtr(fileName),
		Package: testStringPtr("cachetest"),
		MessageType: []*descriptorpb.DescriptorProto{
			{
				Name: testStringPtr("Msg"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:    testStringPtr("id"),
						Number:  testInt32Ptr(1),
						Label:   descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:    descriptorpb.FieldDescriptorProto_TYPE_INT64.Enum(),
						Options: primaryOpts,
					},
					{
						Name:    testStringPtr("email"),
						Number:  testInt32Ptr(2),
						Label:   descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:    descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
						Options: uniqueOpts,
					},
					{
						Name:   testStringPtr("name"),
						Number: testInt32Ptr(3),
						Label:  descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:   descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
					},
				},
			},
		},
		Syntax: testStringPtr("proto3"),
	}, nil)
	if err != nil {
		tb.Fatalf("protodesc.NewFile: %v", err)
	}
	return fd.Messages().ByName("Msg")
}

func buildFieldMapTestMessage(tb testing.TB, fileName string, fieldName string) protoreflect.MessageDescriptor {
	tb.Helper()

	fd, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name:    testStringPtr(fileName),
		Package: testStringPtr("cachetest"),
		MessageType: []*descriptorpb.DescriptorProto{
			{
				Name: testStringPtr("Msg"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:   testStringPtr(fieldName),
						Number: testInt32Ptr(1),
						Label:  descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:   descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
					},
				},
			},
		},
		Syntax: testStringPtr("proto3"),
	}, nil)
	if err != nil {
		tb.Fatalf("protodesc.NewFile: %v", err)
	}
	return fd.Messages().ByName("Msg")
}

func testStringPtr(s string) *string { return &s }

func testInt32Ptr(i int32) *int32 { return &i }

func TestIsZeroValueNilAndEmptyBytes(t *testing.T) {
	if !IsZeroValue(nil) {
		t.Fatal("nil should be zero")
	}
	if !IsZeroValue([]byte{}) {
		t.Fatal("empty []byte should be zero")
	}
	if IsZeroValue([]byte{0}) {
		t.Fatal("non-empty []byte should not be zero")
	}
}

func TestSetFieldNilAndTypedPointerSafety(t *testing.T) {
	if err := SetField(nil, "Value", int64(1)); err == nil {
		t.Fatal("SetField(nil) should return an error")
	}
	type target struct {
		Value   string
		Timeout string
	}
	obj := &target{}
	num := int64(123)
	if err := SetField(obj, "Timeout", &num); err != nil {
		t.Fatalf("SetField typed pointer: %v", err)
	}
	if obj.Timeout != "123" {
		t.Fatalf("Timeout=%q, want numeric string without time-name heuristic", obj.Timeout)
	}
}

func TestSetFieldRejectsIntegerOverflow(t *testing.T) {
	type target struct {
		Signed   int32
		Unsigned uint32
	}
	obj := &target{}
	if err := SetField(obj, "Signed", int64(1<<31)); err == nil {
		t.Fatal("expected int32 overflow error")
	}
	if err := SetField(obj, "Unsigned", int64(-1)); err == nil {
		t.Fatal("expected uint32 negative value error")
	}
	if err := SetField(obj, "Unsigned", uint64(1<<32)); err == nil {
		t.Fatal("expected uint32 overflow error")
	}
	var nilInt64 *int64
	if err := SetField(obj, "Signed", nilInt64); err != nil {
		t.Fatalf("nil typed pointer should be treated as null: %v", err)
	}
}

func TestSetFieldPointerAndOptionalFields(t *testing.T) {
	type nested struct {
		Name string
	}
	type target struct {
		Sub    *nested
		OptStr *string
		OptInt *int32
	}

	obj := &target{}
	sub := &nested{Name: "child"}
	if err := SetField(obj, "Sub", sub); err != nil {
		t.Fatalf("SetField pointer struct: %v", err)
	}
	if obj.Sub != sub || obj.Sub.Name != "child" {
		t.Fatalf("Sub = %#v, want %#v", obj.Sub, sub)
	}

	var nilSub *nested
	objNil := &target{}
	if err := SetField(objNil, "Sub", nilSub); err != nil {
		t.Fatalf("SetField nil pointer struct: %v", err)
	}
	if objNil.Sub != nil {
		t.Fatalf("Sub = %#v, want nil", objNil.Sub)
	}

	if err := SetField(obj, "OptStr", "hello"); err != nil {
		t.Fatalf("SetField optional string from value: %v", err)
	}
	if obj.OptStr == nil || *obj.OptStr != "hello" {
		t.Fatalf("OptStr = %#v, want hello", obj.OptStr)
	}

	if err := SetField(obj, "OptInt", int64(42)); err != nil {
		t.Fatalf("SetField optional int32 from int64: %v", err)
	}
	if obj.OptInt == nil || *obj.OptInt != 42 {
		t.Fatalf("OptInt = %#v, want 42", obj.OptInt)
	}

	if err := SetField(obj, "OptInt", int64(1<<31)); err == nil {
		t.Fatal("expected overflow error for optional int32")
	}
}

func TestGetMessageSchemaCachesAndOrdersPrimaryKeys(t *testing.T) {
	pkOpts := &descriptorpb.FieldOptions{}
	proto.SetExtension(pkOpts, protodb.E_Pdb, &protodb.PDBField{Primary: true})

	fd, err := protodesc.NewFile(&descriptorpb.FileDescriptorProto{
		Name:    testStringPtr("schema_pk_order.proto"),
		Package: testStringPtr("schematest"),
		Syntax:  testStringPtr("proto3"),
		MessageType: []*descriptorpb.DescriptorProto{
			{
				Name: testStringPtr("Composite"),
				Field: []*descriptorpb.FieldDescriptorProto{
					{
						Name:    testStringPtr("tenant_id"),
						Number:  testInt32Ptr(3),
						Label:   descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:    descriptorpb.FieldDescriptorProto_TYPE_INT64.Enum(),
						Options: pkOpts,
					},
					{
						Name:    testStringPtr("user_id"),
						Number:  testInt32Ptr(1),
						Label:   descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:    descriptorpb.FieldDescriptorProto_TYPE_INT64.Enum(),
						Options: pkOpts,
					},
					{
						Name:   testStringPtr("name"),
						Number: testInt32Ptr(2),
						Label:  descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
						Type:   descriptorpb.FieldDescriptorProto_TYPE_STRING.Enum(),
					},
				},
			},
		},
	}, nil)
	if err != nil {
		t.Fatalf("protodesc.NewFile: %v", err)
	}

	msgDesc := fd.Messages().ByName("Composite")
	schema1 := GetMessageSchema(msgDesc)
	schema2 := GetMessageSchema(msgDesc)
	if schema1 != schema2 {
		t.Fatal("expected GetMessageSchema to return cached pointer")
	}
	if len(schema1.PrimaryKeys) != 2 || schema1.PrimaryKeys[0].Name != "user_id" || schema1.PrimaryKeys[1].Name != "tenant_id" {
		t.Fatalf("unexpected primary key order: %#v", schema1.PrimaryKeys)
	}
	if len(schema1.UpdateFields) != 1 || schema1.UpdateFields[0].Name != "name" {
		t.Fatalf("unexpected update fields: %#v", schema1.UpdateFields)
	}
}

func TestHasFieldUsesCache(t *testing.T) {
	type sample struct {
		Exported string
		hidden   string
	}
	s := &sample{}
	for i := 0; i < 2; i++ {
		ok, err := HasField(s, "Exported")
		if err != nil || !ok {
			t.Fatalf("HasField(Exported) = (%v, %v), want (true, nil)", ok, err)
		}
		ok, err = HasField(s, "hidden")
		if err != nil || ok {
			t.Fatalf("HasField(hidden) = (%v, %v), want (false, nil)", ok, err)
		}
		ok, err = HasField(s, "Missing")
		if err != nil || ok {
			t.Fatalf("HasField(Missing) = (%v, %v), want (false, nil)", ok, err)
		}
	}
}
