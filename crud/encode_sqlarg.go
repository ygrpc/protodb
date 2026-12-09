package crud

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"reflect"

	"github.com/ygrpc/protodb/sqldb"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
)

func EncodeSQLArg(fieldDesc protoreflect.FieldDescriptor, dialect sqldb.TDBDialect, goValue any) (any, error) {
	if goValue == nil {
		return nil, nil
	}
	if isNilPointerValue(goValue) {
		return nil, nil
	}
	if ns, ok := goValue.(sql.NullString); ok {
		if !ns.Valid {
			return ns, nil
		}
	}

	if fieldDesc.IsMap() {
		return encodeSQLMapArg(fieldDesc, goValue)
	}

	if fieldDesc.IsList() {
		return encodeSQLListArg(fieldDesc, dialect, goValue)
	}

	if fieldDesc.Kind() == protoreflect.MessageKind {
		pm, ok := protoMessageFromValue(goValue)
		if !ok {
			return nil, fmt.Errorf("message field expects proto.Message, got %T", goValue)
		}
		if pm == nil {
			return nil, nil
		}
		b, err := protojson.Marshal(pm)
		if err != nil {
			return nil, err
		}
		return string(b), nil
	}

	return goValue, nil
}

func isNilPointerValue(v any) bool {
	rv := reflect.ValueOf(v)
	return rv.IsValid() && rv.Kind() == reflect.Pointer && rv.IsNil()
}

func protoMessageFromValue(v any) (proto.Message, bool) {
	if v == nil {
		return nil, true
	}
	if pm, ok := v.(proto.Message); ok {
		if isNilPointerValue(pm) {
			return nil, true
		}
		return pm, true
	}
	if rm, ok := v.(protoreflect.Message); ok {
		pm := rm.Interface()
		if isNilPointerValue(pm) {
			return nil, true
		}
		return pm, true
	}
	return nil, false
}

func encodeSQLMapArg(fieldDesc protoreflect.FieldDescriptor, goValue any) (any, error) {
	out := make(map[string]json.RawMessage)
	valDesc := fieldDesc.MapValue()

	if mapValue, ok := goValue.(protoreflect.Map); ok {
		var rangeErr error
		mapValue.Range(func(key protoreflect.MapKey, value protoreflect.Value) bool {
			raw, keep, err := encodeSQLMapValue(valDesc, protoreflectMapValueInterface(valDesc, value))
			if err != nil {
				rangeErr = err
				return false
			}
			if keep {
				out[fmt.Sprint(key.Interface())] = raw
			}
			return true
		})
		if rangeErr != nil {
			return nil, rangeErr
		}
	} else {
		v := reflect.ValueOf(goValue)
		if !v.IsValid() {
			return "{}", nil
		}
		if v.Kind() != reflect.Map {
			return nil, fmt.Errorf("map field value must be map, got %T", goValue)
		}
		if v.IsNil() {
			v = reflect.MakeMap(v.Type())
		}

		for _, k := range v.MapKeys() {
			keyStr := fmt.Sprint(k.Interface())
			mv := v.MapIndex(k)
			if !mv.IsValid() {
				continue
			}
			raw, keep, err := encodeSQLMapValue(valDesc, mv.Interface())
			if err != nil {
				return nil, err
			}
			if keep {
				out[keyStr] = raw
			}
		}
	}

	b, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

func protoreflectMapValueInterface(valDesc protoreflect.FieldDescriptor, value protoreflect.Value) any {
	if valDesc.Kind() == protoreflect.MessageKind {
		msg := value.Message()
		if msg == nil {
			return nil
		}
		return msg.Interface()
	}
	return value.Interface()
}

func encodeSQLMapValue(valDesc protoreflect.FieldDescriptor, value any) (json.RawMessage, bool, error) {
	if value == nil {
		return nil, false, nil
	}
	if isNilPointerValue(value) {
		return nil, false, nil
	}

	if valDesc.Kind() == protoreflect.MessageKind {
		pm, ok := protoMessageFromValue(value)
		if !ok {
			return nil, false, fmt.Errorf("map message value must be proto.Message, got %T", value)
		}
		if pm == nil {
			return nil, false, nil
		}
		b, err := protojson.Marshal(pm)
		if err != nil {
			return nil, false, err
		}
		return json.RawMessage(b), true, nil
	}

	b, err := json.Marshal(value)
	if err != nil {
		return nil, false, err
	}
	return json.RawMessage(b), true, nil
}

func encodeSQLListArg(fieldDesc protoreflect.FieldDescriptor, dialect sqldb.TDBDialect, goValue any) (any, error) {
	if listValue, ok := goValue.(protoreflect.List); ok {
		if fieldDesc.Kind() == protoreflect.MessageKind {
			return encodeProtoReflectMessageList(listValue)
		}
		var err error
		goValue, err = protoReflectScalarListToGoSlice(fieldDesc.Kind(), listValue)
		if err != nil {
			return nil, err
		}
	} else {
		v := reflect.ValueOf(goValue)
		if v.IsValid() && v.Kind() == reflect.Slice && v.IsNil() {
			goValue = reflect.MakeSlice(v.Type(), 0, 0).Interface()
		}

		if fieldDesc.Kind() == protoreflect.MessageKind {
			return encodeReflectMessageList(goValue)
		}
	}

	// For Postgres, our DDL maps uint32/uint64 to bigint, so convert to []int64 for arrays.
	if dialect == sqldb.Postgres {
		switch fieldDesc.Kind() {
		case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
			if s, ok := goValue.([]uint32); ok {
				out := make([]int64, 0, len(s))
				for _, x := range s {
					out = append(out, int64(x))
				}
				goValue = out
			}
		case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
			if s, ok := goValue.([]uint64); ok {
				out := make([]int64, 0, len(s))
				for _, x := range s {
					if x > math.MaxInt64 {
						return nil, fmt.Errorf("uint64 array value %d overflows PostgreSQL bigint", x)
					}
					out = append(out, int64(x))
				}
				goValue = out
			}
		}
	}

	if dialect == sqldb.SQLite || dialect == sqldb.Mysql {
		b, err := json.Marshal(goValue)
		if err != nil {
			return nil, err
		}
		return string(b), nil
	}
	return goValue, nil
}

func encodeProtoReflectMessageList(listValue protoreflect.List) (any, error) {
	raws := make([]json.RawMessage, 0, listValue.Len())
	for i := 0; i < listValue.Len(); i++ {
		msg := listValue.Get(i).Message()
		if msg == nil {
			continue
		}
		pm := msg.Interface()
		if pm == nil {
			continue
		}
		b, err := protojson.Marshal(pm)
		if err != nil {
			return nil, err
		}
		raws = append(raws, json.RawMessage(b))
	}
	b, err := json.Marshal(raws)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

func encodeReflectMessageList(goValue any) (any, error) {
	val := reflect.ValueOf(goValue)
	if !val.IsValid() || val.Kind() != reflect.Slice {
		return nil, fmt.Errorf("repeated message value must be slice, got %T", goValue)
	}
	raws := make([]json.RawMessage, 0, val.Len())
	for i := 0; i < val.Len(); i++ {
		e := val.Index(i)
		if e.Kind() == reflect.Pointer && e.IsNil() {
			continue
		}
		pm, ok := protoMessageFromValue(e.Interface())
		if !ok {
			return nil, fmt.Errorf("repeated message elem must be proto.Message, got %T", val.Index(i).Interface())
		}
		if pm == nil {
			continue
		}
		b, err := protojson.Marshal(pm)
		if err != nil {
			return nil, err
		}
		raws = append(raws, json.RawMessage(b))
	}
	b, err := json.Marshal(raws)
	if err != nil {
		return nil, err
	}
	return string(b), nil
}

func protoReflectScalarListToGoSlice(kind protoreflect.Kind, listValue protoreflect.List) (any, error) {
	switch kind {
	case protoreflect.BoolKind:
		out := make([]bool, 0, listValue.Len())
		for i := 0; i < listValue.Len(); i++ {
			out = append(out, listValue.Get(i).Bool())
		}
		return out, nil
	case protoreflect.Int32Kind, protoreflect.Sint32Kind, protoreflect.Sfixed32Kind:
		out := make([]int32, 0, listValue.Len())
		for i := 0; i < listValue.Len(); i++ {
			out = append(out, int32(listValue.Get(i).Int()))
		}
		return out, nil
	case protoreflect.EnumKind:
		out := make([]int32, 0, listValue.Len())
		for i := 0; i < listValue.Len(); i++ {
			out = append(out, int32(listValue.Get(i).Enum()))
		}
		return out, nil
	case protoreflect.Int64Kind, protoreflect.Sint64Kind, protoreflect.Sfixed64Kind:
		out := make([]int64, 0, listValue.Len())
		for i := 0; i < listValue.Len(); i++ {
			out = append(out, listValue.Get(i).Int())
		}
		return out, nil
	case protoreflect.Uint32Kind, protoreflect.Fixed32Kind:
		out := make([]uint32, 0, listValue.Len())
		for i := 0; i < listValue.Len(); i++ {
			out = append(out, uint32(listValue.Get(i).Uint()))
		}
		return out, nil
	case protoreflect.Uint64Kind, protoreflect.Fixed64Kind:
		out := make([]uint64, 0, listValue.Len())
		for i := 0; i < listValue.Len(); i++ {
			out = append(out, listValue.Get(i).Uint())
		}
		return out, nil
	case protoreflect.FloatKind:
		out := make([]float32, 0, listValue.Len())
		for i := 0; i < listValue.Len(); i++ {
			out = append(out, float32(listValue.Get(i).Float()))
		}
		return out, nil
	case protoreflect.DoubleKind:
		out := make([]float64, 0, listValue.Len())
		for i := 0; i < listValue.Len(); i++ {
			out = append(out, listValue.Get(i).Float())
		}
		return out, nil
	case protoreflect.StringKind:
		out := make([]string, 0, listValue.Len())
		for i := 0; i < listValue.Len(); i++ {
			out = append(out, listValue.Get(i).String())
		}
		return out, nil
	case protoreflect.BytesKind:
		out := make([][]byte, 0, listValue.Len())
		for i := 0; i < listValue.Len(); i++ {
			out = append(out, append([]byte(nil), listValue.Get(i).Bytes()...))
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unsupported repeated scalar kind %v", kind)
	}
}
