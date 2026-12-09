package pdbutil

import (
	"slices"
	"strings"

	"github.com/puzpuzpuz/xsync/v4"
	"github.com/ygrpc/protodb"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// FieldMeta holds precomputed immutable metadata for a single protobuf field.
type FieldMeta struct {
	Field           protoreflect.FieldDescriptor
	Name            string
	LowerName       string
	Number          int32
	PDB             *protodb.PDBField
	IsPrimary       bool
	NeedInInsert    bool
	NeedInUpdate    bool
	IsNotNull       bool
	IsReference     bool
	IsZeroAsNull    bool
	HasDefaultValue bool
}

// MessageSchema holds immutable, cached per-MessageDescriptor metadata for hot CRUD/scan paths.
// All maps and slices on MessageSchema are read-only and must not be mutated by callers.
type MessageSchema struct {
	Descriptor        protoreflect.MessageDescriptor
	Fields            []FieldMeta
	AllFieldsLower    map[string]protoreflect.FieldDescriptor
	PrimaryKeys       []FieldMeta
	PrimaryKeyMap     map[string]protoreflect.FieldDescriptor
	InsertFields      []FieldMeta
	UpdateFields      []FieldMeta
	UniqueConstraints map[string]*TuniqueConstraints
}

var messageSchemaCache = xsync.NewMap[descriptorCacheKey, *MessageSchema]()

// GetMessageSchema returns cached immutable metadata for msgDesc.
// PrimaryKeys are deterministically ordered by protobuf field number so generated SQL
// statements remain stable across calls and maximize prepared-statement cache hits.
func GetMessageSchema(msgDesc protoreflect.MessageDescriptor) *MessageSchema {
	if msgDesc == nil {
		return &MessageSchema{}
	}
	cacheKey := makeDescriptorCacheKey(msgDesc)
	if cached, ok := messageSchemaCache.Load(cacheKey); ok {
		return cached
	}

	fieldDescs := msgDesc.Fields()
	n := fieldDescs.Len()
	schema := &MessageSchema{
		Descriptor:        msgDesc,
		Fields:            make([]FieldMeta, n),
		AllFieldsLower:    make(map[string]protoreflect.FieldDescriptor, n),
		PrimaryKeys:       make([]FieldMeta, 0, 2),
		PrimaryKeyMap:     make(map[string]protoreflect.FieldDescriptor, 2),
		InsertFields:      make([]FieldMeta, 0, n),
		UpdateFields:      make([]FieldMeta, 0, n),
		UniqueConstraints: make(map[string]*TuniqueConstraints, 2),
	}

	for i := 0; i < n; i++ {
		field := fieldDescs.Get(i)
		name := string(field.Name())
		lower := strings.ToLower(name)
		fieldPdb, _ := GetPDB(field)
		_, hasDefault := fieldPdb.HasDefaultValue()

		meta := FieldMeta{
			Field:           field,
			Name:            name,
			LowerName:       lower,
			Number:          int32(field.Number()),
			PDB:             fieldPdb,
			IsPrimary:       fieldPdb != nil && fieldPdb.IsPrimary(),
			NeedInInsert:    fieldPdb.NeedInInsert(),
			NeedInUpdate:    fieldPdb.NeedInUpdate(),
			IsNotNull:       fieldPdb.IsNotNull(),
			IsReference:     fieldPdb.IsReference(),
			IsZeroAsNull:    fieldPdb.IsZeroAsNull(),
			HasDefaultValue: hasDefault,
		}
		schema.Fields[i] = meta
		schema.AllFieldsLower[lower] = field

		if meta.IsPrimary {
			schema.PrimaryKeys = append(schema.PrimaryKeys, meta)
			schema.PrimaryKeyMap[name] = field
		}
		if meta.NeedInInsert {
			schema.InsertFields = append(schema.InsertFields, meta)
		}
		if !meta.IsPrimary && meta.NeedInUpdate {
			schema.UpdateFields = append(schema.UpdateFields, meta)
		}

		if fieldPdb != nil && (fieldPdb.IsPrimary() || fieldPdb.IsUnique() || len(fieldPdb.UniqueName) > 0) {
			uniqueName := fieldPdb.UniqueName
			if fieldPdb.IsPrimary() {
				uniqueName = "primary"
			}
			if len(uniqueName) == 0 {
				uniqueName = name
			}
			item, ok := schema.UniqueConstraints[uniqueName]
			if !ok {
				item = &TuniqueConstraints{
					PrimaryOrUniqueName: uniqueName,
					Fields:              make(map[string]protoreflect.FieldDescriptor),
				}
				schema.UniqueConstraints[uniqueName] = item
			}
			item.Fields[name] = field
		}
	}

	slices.SortFunc(schema.PrimaryKeys, func(a, b FieldMeta) int {
		if a.Number < b.Number {
			return -1
		}
		if a.Number > b.Number {
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})

	if cached, loaded := messageSchemaCache.LoadOrStore(cacheKey, schema); loaded {
		return cached
	}
	return schema
}

// LookupFieldLower looks up a field descriptor by lowercase field name without mutating the cache.
func (s *MessageSchema) LookupFieldLower(lowerName string) (protoreflect.FieldDescriptor, bool) {
	if s == nil {
		return nil, false
	}
	fd, ok := s.AllFieldsLower[lowerName]
	return fd, ok
}

// IsPrimaryKey reports whether exact fieldName is part of the message primary key.
func (s *MessageSchema) IsPrimaryKey(fieldName string) bool {
	if s == nil {
		return false
	}
	_, ok := s.PrimaryKeyMap[fieldName]
	return ok
}
