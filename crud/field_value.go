package crud

import (
	"github.com/ygrpc/protodb/pdbutil"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func getSQLFieldValue(msg proto.Message, fieldDesc protoreflect.FieldDescriptor) (any, error) {
	fieldName := string(fieldDesc.Name())
	if fieldDesc.IsMap() || fieldDesc.IsList() || fieldDesc.Kind() == protoreflect.MessageKind || fieldDesc.HasPresence() || fieldDesc.Kind() == protoreflect.EnumKind {
		if goVal, err := pdbutil.GetField(msg, fieldName); err == nil {
			return goVal, nil
		}
		return getSQLFieldValueProtoreflect(msg, fieldDesc)
	}

	pm := msg.ProtoReflect()
	val := pm.Get(fieldDesc)
	switch fieldDesc.Kind() {
	case protoreflect.BoolKind:
		return val.Bool(), nil
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		return int32(val.Int()), nil
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return val.Int(), nil
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return uint32(val.Uint()), nil
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return val.Uint(), nil
	case protoreflect.FloatKind:
		return float32(val.Float()), nil
	case protoreflect.DoubleKind:
		return val.Float(), nil
	case protoreflect.StringKind:
		return val.String(), nil
	case protoreflect.BytesKind:
		return val.Bytes(), nil
	case protoreflect.EnumKind:
		return int32(val.Enum()), nil
	default:
		return getSQLFieldValueProtoreflect(msg, fieldDesc)
	}
}

func getSQLFieldValueProtoreflect(msg proto.Message, fieldDesc protoreflect.FieldDescriptor) (any, error) {
	pm := msg.ProtoReflect()
	if fieldDesc.HasPresence() && !pm.Has(fieldDesc) {
		return nil, nil
	}
	val := pm.Get(fieldDesc)

	if fieldDesc.IsMap() {
		return val.Map(), nil
	}
	if fieldDesc.IsList() {
		return val.List(), nil
	}

	switch fieldDesc.Kind() {
	case protoreflect.MessageKind:
		msgValue := val.Message()
		if msgValue == nil {
			return nil, nil
		}
		return msgValue.Interface(), nil
	case protoreflect.BoolKind:
		return val.Bool(), nil
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		return int32(val.Int()), nil
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		return val.Int(), nil
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		return uint32(val.Uint()), nil
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		return val.Uint(), nil
	case protoreflect.FloatKind:
		return float32(val.Float()), nil
	case protoreflect.DoubleKind:
		return val.Float(), nil
	case protoreflect.StringKind:
		return val.String(), nil
	case protoreflect.BytesKind:
		return val.Bytes(), nil
	case protoreflect.EnumKind:
		return int32(val.Enum()), nil
	default:
		return val.Interface(), nil
	}
}
