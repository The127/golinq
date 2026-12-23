package linq

import (
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// EntityMap says where a Go struct lives in the database.
type EntityMap struct {
	Table  string
	Fields []FieldMap
	// scalar is set for the derived table of a Select of a single value. It has one
	// column, and a lambda reads it by naming the parameter itself, like id > 5.
	scalar bool
	// Key is the name of the field that identifies a row. Navigation
	// properties use it. It is empty if the struct has none.
	Key string
	// Keyless says that the struct has no key on purpose. Its rows can be
	// read, but it can't have navigation properties.
	Keyless bool
	// Relations hold, for each navigation field, the name of the field that
	// is the foreign key, where a tag or a configuration says so. For a
	// OneToMany it is a field of the other struct, and for a ManyToOne it is
	// a field of this one. Without an entry, the convention finds it.
	Relations map[string]string
	// PrincipalKeys hold, for each navigation field, the name of the field of the principal
	// that the foreign key points to. Without an entry, the foreign key points to the key.
	PrincipalKeys map[string]string
	// ForeignKeyNames hold, for each navigation field, the name of its foreign key constraint.
	ForeignKeyNames map[string]string
	// PrimaryKeyName is the name of the primary key constraint. Without one, the NamingStrategy chooses.
	PrimaryKeyName string
	// QueryFilter is a condition that every query on the entity gets, like "not deleted".
	QueryFilter *bound
	// Checks are the CHECK constraints that migrations create.
	Checks []CheckMap
	// ForeignKeyErrors hold, for each navigation field, the error that a violation of its foreign key becomes.
	ForeignKeyErrors map[string]error
	// ForeignKeys are the foreign keys that a configuration declares without a navigation property.
	ForeignKeys []ForeignKeyMap
	// PrimaryKeyError is the error that a duplicate primary key becomes.
	PrimaryKeyError error
	// Indexes are the indexes that migrations create, besides the ones for foreign keys.
	Indexes []IndexMap
	// taggedKeys are the fields that the db tag marks as key.
	taggedKeys []string
	// taggedAlternateKeys are the fields that the altkey tag puts in an alternate key.
	taggedAlternateKeys []taggedIndexField
	// taggedIndexes are the fields that the index tag puts in an index.
	taggedIndexes []taggedIndexField
	// tagProblems are tags that couldn't be read. Validation reports them.
	tagProblems []string
}

// FieldMap maps one struct field to a column.
type FieldMap struct {
	Name   string
	Column string
	Index  int
	// The rest only matters to migrations, which create the column.
	//
	// MaxLength limits a string column. SQLType replaces the type that
	// migrations choose from the Go type. NoIdentity stops the database from
	// numbering the rows if the field is an integer key.
	MaxLength  int
	SQLType    string
	NoIdentity bool
	// DefaultSQL is the SQL expression that gives the column a value when an
	// INSERT leaves it out. A Session leaves out a field that is empty.
	DefaultSQL string
	// Version marks the integer field that guards a row against lost
	// updates. A Session sets it to 1 on insert and adds 1 on every update,
	// and an update or delete only matches the row if the version is still
	// the one the Session read.
	Version bool
	// Xmin makes the version the xmin of the row, which PostgreSQL keeps itself. The field
	// is not a column of the table. It is a uint32, and implies Version.
	Xmin bool
	// NotNullError is the error that a NULL in the column becomes.
	NotNullError error
	// JSON stores the field as JSON in one column. It can hold a struct, a map
	// or a slice, see json.go.
	JSON bool
}

// IndexMap is an index on one or more fields.
type IndexMap struct {
	// Name is the name in the database. Without one, migrations make it from the table and the columns.
	Name   string
	Fields []string
	Unique bool
	// Alternate says that the index is an alternate key: a unique key that
	// relationships can point to. See HasAlternateKey.
	Alternate bool
	// Method, Descending, Operators, Include, Filter and NullsNotDistinct are
	// what only some databases can do. Descending and Operators have an entry
	// for each of Fields, from the first. Operators leaves a field without
	// an operator class by writing "".
	Method           string
	Descending       []bool
	Operators        []string
	Include          []string
	Filter           string
	NullsNotDistinct bool
	// Err is the error that a duplicate value in a unique index becomes.
	Err error
}

// CheckMap is a CHECK constraint that migrations create.
type CheckMap struct {
	Name string
	// Condition is the function that was written, and SQL is the SQL of a check written as text. One of them is set.
	Condition *bound
	SQL       string
	// Err is the error that a row that the check refuses becomes.
	Err error
}

// taggedIndexField is a field that the index tag puts in an index.
type taggedIndexField struct {
	field      string
	name       string
	unique     bool
	descending bool
	method     string
	operator   string
}

func (entity *EntityMap) clone() *EntityMap {
	copied := *entity
	copied.Fields = slices.Clone(entity.Fields)
	copied.Indexes = slices.Clone(entity.Indexes)
	copied.Checks = slices.Clone(entity.Checks)
	copied.ForeignKeys = slices.Clone(entity.ForeignKeys)
	copied.Relations = maps.Clone(entity.Relations)
	copied.PrincipalKeys = maps.Clone(entity.PrincipalKeys)
	copied.ForeignKeyNames = maps.Clone(entity.ForeignKeyNames)
	copied.ForeignKeyErrors = maps.Clone(entity.ForeignKeyErrors)

	return &copied
}

// keyColumn is the column of the key. The name says what to do if there is none.
// isAlternateKey tells whether a field alone is an alternate key.
func (entity *EntityMap) isAlternateKey(fieldName string) bool {
	return slices.ContainsFunc(entity.Indexes, func(index IndexMap) bool {
		return index.Alternate && len(index.Fields) == 1 && index.Fields[0] == fieldName
	})
}

func (entity *EntityMap) keyColumn(entityName string) (string, error) {
	if entity.Key == "" {
		return "", fmt.Errorf("%s has no key. Name a field ID, mark one with the tag `db:\",key\"`, or call HasKey in its configuration", entityName)
	}

	column, found := entity.column(entity.Key)
	if !found {
		return "", fmt.Errorf("the key %s of %s is not a mapped field", entity.Key, entityName)
	}

	return column, nil
}

func (entity *EntityMap) fieldNamed(fieldName string) (FieldMap, bool) {
	for _, field := range entity.Fields {
		if field.Name == fieldName {
			return field, true
		}
	}

	return FieldMap{}, false
}

func (entity *EntityMap) column(fieldName string) (string, bool) {
	if entity.scalar && fieldName == "" {
		return entity.Fields[0].Column, true
	}

	for _, field := range entity.Fields {
		if field.Name == fieldName {
			return field.Column, true
		}
	}

	return "", false
}

// Mapping holds the entity maps. They come from three places, and the later
// one wins. First the conventions, which are the ones of EF Core:
//
//   - the table is the snake_case type name plus "s", and a column is the
//     snake_case field name. A NamingStrategy changes that, see WithNamingStrategy
//   - the key is the field ID or <Type>ID, in any letter case
//   - the foreign key is the name of the navigation field plus the key of the
//     other type, or the name of the other type plus its key. For a OneToMany
//     the field is on the other struct, and the ManyToOne there that points
//     back names it. For a ManyToOne the field is on this struct.
//
// Then the annotations of the struct:
//
//	TableName() string                a method, names the table
//	Keyless()                         a method, says the struct has no key
//	`db:"full_name"`                  names the column of a field
//	`db:"-"`                          leaves the field out
//	`db:"code,key"` or `db:",key"`    marks the field that is the key
//	`db:",noidentity"`                the database doesn't number the rows of this integer key
//	`db:",json"`                      stores a struct, map or slice as JSON in one column
//	`max:"100"`                       the length of a string column, for migrations
//	`coltype:"jsonb"`                 the SQL type of the column, for migrations
//	`fk:"WrittenBy"`                  on a navigation field, names the foreign key
//	`constraint:"fk_books_author"`    on a navigation field, names the foreign key constraint
//
// Then a configuration that you apply with DB.Apply. DB.Validate reports
// what the mapping can't work out, and so does the first query of a type.
type Mapping struct {
	mu        sync.Mutex
	entities  map[reflect.Type]*EntityMap
	validated map[reflect.Type]error
	// registered are the entity types of the model, see DB.Entity.
	registered []reflect.Type
	naming     NamingStrategy
}

// constraintNamer is how the model names constraints and indexes it doesn't name.
func (mapping *Mapping) constraintNamer() ConstraintNamer {
	mapping.mu.Lock()
	defer mapping.mu.Unlock()

	if namer, isNamer := mapping.naming.(ConstraintNamer); isNamer {
		return namer
	}

	return Naming{}
}

func newMapping(naming NamingStrategy) *Mapping {
	return &Mapping{entities: map[reflect.Type]*EntityMap{}, validated: map[reflect.Type]error{}, naming: naming}
}

// hasQueryFilters tells whether any mapped entity has a query filter.
func (mapping *Mapping) hasQueryFilters() bool {
	mapping.mu.Lock()
	defer mapping.mu.Unlock()

	for _, entity := range mapping.entities {
		if entity.QueryFilter != nil {
			return true
		}
	}

	return false
}

func (mapping *Mapping) forType(entityType reflect.Type) *EntityMap {
	mapping.mu.Lock()
	defer mapping.mu.Unlock()

	entity, found := mapping.entities[entityType]
	if !found {
		entity = mapping.defaultEntityMap(entityType)
		mapping.entities[entityType] = entity
	}

	return entity
}

// replace stores a changed map. What was validated before may be wrong now.
func (mapping *Mapping) replace(entityType reflect.Type, entity *EntityMap) {
	mapping.mu.Lock()
	defer mapping.mu.Unlock()

	mapping.entities[entityType] = entity
	clear(mapping.validated)
}

// register adds an entity type to the model that migrations describe.
func (mapping *Mapping) register(entityType reflect.Type) {
	mapping.mu.Lock()
	defer mapping.mu.Unlock()

	if !slices.Contains(mapping.registered, entityType) {
		mapping.registered = append(mapping.registered, entityType)
	}
}

type tableNamer interface{ TableName() string }

type keylessMarker interface{ Keyless() }

func (mapping *Mapping) defaultEntityMap(entityType reflect.Type) *EntityMap {
	entity := &EntityMap{Table: mapping.naming.TableName(entityType.Name()), Relations: map[string]string{}, PrincipalKeys: map[string]string{}, ForeignKeyNames: map[string]string{}, ForeignKeyErrors: map[string]error{}}

	instance := reflect.New(entityType).Interface()
	if namer, hasName := instance.(tableNamer); hasName {
		entity.Table = namer.TableName()
	}

	_, entity.Keyless = instance.(keylessMarker)
	if entityType.Kind() != reflect.Struct {
		return entity
	}

	for index := range entityType.NumField() {
		field := entityType.Field(index)
		if !field.IsExported() {
			continue
		}

		if fieldIsNavigation(field.Type) {
			if tagged, hasTag := field.Tag.Lookup("principal"); hasTag {
				entity.PrincipalKeys[field.Name] = tagged
			}

			if tagged, hasTag := field.Tag.Lookup("fk"); hasTag {
				entity.Relations[field.Name] = tagged
			}

			if tagged, hasTag := field.Tag.Lookup("constraint"); hasTag {
				entity.ForeignKeyNames[field.Name] = tagged
			}

			continue
		}

		var (
			mapped FieldMap
			err    error
		)

		column := mapping.naming.ColumnName(field.Name)
		if tag, found := field.Tag.Lookup("db"); found {
			if tag == "-" {
				continue
			}

			name, options, _ := strings.Cut(tag, ",")
			if name != "" {
				column = name
			}

			for _, option := range strings.Split(options, ",") {
				switch option {
				case "":
				case "key":
					entity.taggedKeys = append(entity.taggedKeys, field.Name)
				case "noidentity":
					mapped.NoIdentity = true
				case "version":
					mapped.Version = true
				case "xmin":
					mapped.Version, mapped.Xmin = true, true
					column = "xmin"
				case "json":
					mapped.JSON = true
				default:
					entity.tagProblems = append(entity.tagProblems, fmt.Sprintf("%s.%s: the db tag has the unknown option %q", entityType.Name(), field.Name, option))
				}
			}
		}

		mapped.Name, mapped.Column, mapped.Index = field.Name, column, index

		if tag, found := field.Tag.Lookup("index"); found {
			tagged, problem := parseIndexTag(field.Name, tag)
			if problem != "" {
				entity.tagProblems = append(entity.tagProblems, fmt.Sprintf("%s.%s: %s", entityType.Name(), field.Name, problem))
			} else {
				entity.taggedIndexes = append(entity.taggedIndexes, tagged)
			}
		}

		if name, hasTag := field.Tag.Lookup("altkey"); hasTag {
			entity.taggedAlternateKeys = append(entity.taggedAlternateKeys, taggedIndexField{field: field.Name, name: name, unique: true})
		}

		mapped.SQLType = field.Tag.Get("coltype")
		mapped.DefaultSQL = field.Tag.Get("default")

		if length, hasLength := field.Tag.Lookup("max"); hasLength {
			if mapped.MaxLength, err = strconv.Atoi(length); err != nil || mapped.MaxLength < 1 {
				entity.tagProblems = append(entity.tagProblems, fmt.Sprintf("%s.%s: the max tag must be a number above 0, not %q", entityType.Name(), field.Name, length))
			}
		}

		entity.Fields = append(entity.Fields, mapped)
	}

	entity.Key = conventionalKey(entityType, entity.taggedKeys)
	entity.Indexes = append(entity.Indexes, indexesOfTags(entity.taggedIndexes)...)

	for _, key := range indexesOfTags(entity.taggedAlternateKeys) {
		key.Alternate = true
		entity.Indexes = append(entity.Indexes, key)
	}

	return entity
}

func fieldIsNavigation(fieldType reflect.Type) bool { return fieldType.Implements(navigationType) }

// conventionalKey is the tagged field, or else the field ID or <Type>ID in any letter case.
func conventionalKey(entityType reflect.Type, tagged []string) string {
	if len(tagged) > 0 {
		return tagged[0]
	}

	for index := range entityType.NumField() {
		name := entityType.Field(index).Name
		if entityType.Field(index).IsExported() && (strings.EqualFold(name, "ID") || strings.EqualFold(name, entityType.Name()+"ID")) {
			return name
		}
	}

	return ""
}

var navigationType = reflect.TypeFor[interface{ navigation() }]()

func snakeCase(name string) string {
	runes := []rune(name)

	var snake strings.Builder

	for index, char := range runes {
		if unicode.IsUpper(char) {
			startsWord := index > 0 && (unicode.IsLower(runes[index-1]) || unicode.IsDigit(runes[index-1]) ||
				(index+1 < len(runes) && unicode.IsLower(runes[index+1])))
			if startsWord {
				snake.WriteByte('_')
			}

			char = unicode.ToLower(char)
		}

		snake.WriteRune(char)
	}

	return snake.String()
}

// parseIndexTag reads index:"name,unique,desc,method=gin,ops=gin_trgm_ops".
func parseIndexTag(fieldName, tag string) (taggedIndexField, string) {
	name, options, _ := strings.Cut(tag, ",")
	tagged := taggedIndexField{field: fieldName, name: name}

	for _, option := range strings.Split(options, ",") {
		key, value, _ := strings.Cut(option, "=")

		switch {
		case option == "":
		case key == "unique" && value == "":
			tagged.unique = true
		case key == "desc" && value == "":
			tagged.descending = true
		case key == "method" && value != "":
			tagged.method = value
		case key == "ops" && value != "":
			tagged.operator = value
		default:
			return tagged, fmt.Sprintf("the index tag has the unknown option %q", option)
		}
	}

	return tagged, ""
}

// indexesOfTags makes one index of the fields that share a name, in the order of the fields.
// A field without a name has an index of its own.
func indexesOfTags(tagged []taggedIndexField) []IndexMap {
	var indexes []IndexMap

	positions := map[string]int{}

	for _, field := range tagged {
		position, grouped := positions[field.name]
		if !grouped || field.name == "" {
			indexes = append(indexes, IndexMap{Name: field.name})
			position = len(indexes) - 1
			positions[field.name] = position
		}

		index := &indexes[position]
		index.Fields = append(index.Fields, field.field)
		index.Unique = index.Unique || field.unique
		index.Descending = append(index.Descending, field.descending)
		index.Operators = append(index.Operators, field.operator)

		if field.method != "" {
			index.Method = field.method
		}
	}

	return indexes
}
