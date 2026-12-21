package linq

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/The127/golinq/migrate"
)

// Snapshot describes the schema of the model: the entities that were added
// with Entity or Apply, and the ones their navigation properties lead to. It
// is what the golinq command compares with the last migration.
func (db *DB) Snapshot() (migrate.Snapshot, error) {
	mapping := db.mapping

	entityTypes, err := mapping.reachableEntityTypes()
	if err != nil {
		return migrate.Snapshot{}, err
	}

	var snapshot migrate.Snapshot

	tableOwners := map[string]reflect.Type{}

	for _, entityType := range entityTypes {
		entity := mapping.forType(entityType)
		if other, taken := tableOwners[entity.Table]; taken {
			return migrate.Snapshot{}, fmt.Errorf("linq: %s and %s both map to the table %s. Add only one of them to the model", other.Name(), entityType.Name(), entity.Table)
		}

		tableOwners[entity.Table] = entityType

		table, err := mapping.tableOf(entityType)
		if err != nil {
			return migrate.Snapshot{}, err
		}

		snapshot.Tables = append(snapshot.Tables, table)
	}

	if err := mapping.addForeignKeys(&snapshot, entityTypes); err != nil {
		return migrate.Snapshot{}, err
	}

	snapshot.Normalize()

	return snapshot, nil
}

// reachableEntityTypes returns the registered entities and the ones their
// navigation properties lead to, each once, in the order they are found.
func (mapping *Mapping) reachableEntityTypes() ([]reflect.Type, error) {
	mapping.mu.Lock()
	roots := slices.Clone(mapping.registered)
	mapping.mu.Unlock()

	var entityTypes []reflect.Type

	for _, root := range roots {
		if err := mapping.collectEntityTypes(root, &entityTypes); err != nil {
			return nil, err
		}
	}

	return entityTypes, nil
}

func (mapping *Mapping) collectEntityTypes(entityType reflect.Type, entityTypes *[]reflect.Type) error {
	if slices.Contains(*entityTypes, entityType) {
		return nil
	}

	if err := mapping.validate(entityType); err != nil {
		return err
	}

	*entityTypes = append(*entityTypes, entityType)

	for index := range entityType.NumField() {
		field := entityType.Field(index)
		if !field.IsExported() || !fieldIsNavigation(field.Type) {
			continue
		}

		target, err := mapping.navigationTarget(entityType, field.Name)
		if err != nil {
			return err
		}

		if err := mapping.collectEntityTypes(target, entityTypes); err != nil {
			return err
		}
	}

	return nil
}

// tableOf describes the columns, the key and the indexes of one entity.
func (mapping *Mapping) tableOf(entityType reflect.Type) (migrate.Table, error) {
	entity := mapping.forType(entityType)

	table := migrate.Table{Name: entity.Table}
	for _, field := range entity.Fields {
		if field.Xmin {
			continue // every table of PostgreSQL has it already
		}

		column, err := columnOf(entityType.Field(field.Index), field)
		if err != nil {
			return table, fmt.Errorf("linq: %s.%s: %w", entityType.Name(), field.Name, err)
		}

		if field.Name == entity.Key {
			column.Nullable = false
			column.Identity = !field.NoIdentity && field.DefaultSQL == "" && isIntegerType(column.Type)
			table.PrimaryKey = []string{field.Column}
		}

		table.Columns = append(table.Columns, column)
	}

	if len(table.PrimaryKey) > 0 {
		table.PrimaryKeyName = entity.PrimaryKeyName
		if table.PrimaryKeyName == "" {
			table.PrimaryKeyName = mapping.constraintNamer().PrimaryKeyName(entity.Table)
		}
	}

	for _, check := range entity.Checks {
		described, err := mapping.checkOf(entity, check)
		if err != nil {
			return table, fmt.Errorf("linq: %s: %w", entityType.Name(), err)
		}

		table.Checks = append(table.Checks, described)
	}

	for _, index := range entity.Indexes {
		indexed, err := indexOf(entity, index, mapping.constraintNamer())
		if err != nil {
			return table, fmt.Errorf("linq: %s: %w", entityType.Name(), err)
		}

		table.Indexes = append(table.Indexes, indexed)
	}

	return table, nil
}

var (
	timeType   = reflect.TypeFor[time.Time]()
	hstoreType = reflect.TypeFor[Hstore]()
	bytesType  = reflect.TypeFor[[]byte]()
)

// columnOf chooses the logical type of a column from the Go type of its field.
func columnOf(field reflect.StructField, mapped FieldMap) (migrate.Column, error) {
	column := migrate.Column{Name: mapped.Column, MaxLength: mapped.MaxLength, SQLType: mapped.SQLType, Default: mapped.DefaultSQL}

	fieldType := field.Type
	if fieldType.Kind() == reflect.Pointer {
		column.Nullable = true
		fieldType = fieldType.Elem()
	}

	if inner, isNull := nullableValue(fieldType); isNull {
		column.Nullable = true
		fieldType = inner
	}

	columnType, known := logicalType(fieldType)
	if fieldType == hstoreType {
		columnType, known = migrate.String, true

		if column.SQLType == "" {
			column.SQLType = "hstore"
		}
	}

	if mapped.JSON {
		columnType, known = migrate.JSON, true
	}

	switch {
	case known:
		column.Type = columnType
	case mapped.SQLType != "":
		// The type is named, so the logical type only has to be something.
		column.Type = migrate.String
	default:
		return column, fmt.Errorf("the SQL type for %s can't be chosen. Name it with the tag `coltype:\"...\"` or HasColumnType", field.Type)
	}

	if column.MaxLength > 0 && column.Type != migrate.String {
		return column, fmt.Errorf("a maximum length only fits a string column, not %s", field.Type)
	}

	return column, nil
}

// nullableValue finds the type inside sql.NullString, sql.Null[T] and the like.
func nullableValue(fieldType reflect.Type) (reflect.Type, bool) {
	if fieldType.Kind() != reflect.Struct || !reflect.PointerTo(fieldType).Implements(scannerType) {
		return nil, false
	}

	if _, hasValid := fieldType.FieldByName("Valid"); !hasValid || fieldType.NumField() != 2 {
		return nil, false
	}

	for index := range fieldType.NumField() {
		if field := fieldType.Field(index); field.Name != "Valid" {
			return field.Type, true
		}
	}

	return nil, false
}

func logicalType(fieldType reflect.Type) (migrate.Type, bool) {
	switch {
	case fieldType == timeType:
		return migrate.Time, true
	case isUUIDType(fieldType):
		return migrate.UUID, true
	case fieldType == bytesType || (fieldType.Kind() == reflect.Slice && fieldType.Elem().Kind() == reflect.Uint8):
		return migrate.Bytes, true
	}

	switch fieldType.Kind() {
	case reflect.Bool:
		return migrate.Bool, true
	case reflect.Int8, reflect.Int16, reflect.Uint8:
		return migrate.SmallInt, true
	case reflect.Int, reflect.Int32, reflect.Uint16:
		return migrate.Int, true
	case reflect.Int64, reflect.Uint, reflect.Uint32, reflect.Uint64:
		return migrate.BigInt, true
	case reflect.Float32:
		return migrate.Float, true
	case reflect.Float64:
		return migrate.Double, true
	case reflect.String:
		return migrate.String, true
	}

	return "", false
}

func isIntegerType(columnType migrate.Type) bool {
	return columnType == migrate.SmallInt || columnType == migrate.Int || columnType == migrate.BigInt
}

// addForeignKeys adds the constraints that navigation properties imply, and
// an index for each foreign key unless one already covers it.
func (mapping *Mapping) addForeignKeys(snapshot *migrate.Snapshot, entityTypes []reflect.Type) error {
	tableIndex := func(name string) int {
		return slices.IndexFunc(snapshot.Tables, func(table migrate.Table) bool { return table.Name == name })
	}

	namer := mapping.constraintNamer()
	// explicitNames are the names that the model gave, for the foreign key of a table and a column.
	explicitNames := map[string]string{}

	for _, ownerType := range entityTypes {
		for index := range ownerType.NumField() {
			field := ownerType.Field(index)
			if !field.IsExported() || !fieldIsNavigation(field.Type) {
				continue
			}

			target, err := mapping.navigationTarget(ownerType, field.Name)
			if err != nil {
				return err
			}

			foreignColumn, err := mapping.foreignKeyColumn(ownerType, field.Name)
			if err != nil {
				return fmt.Errorf("linq: %w", err)
			}

			// A ManyToOne holds the foreign key itself, a OneToMany finds it on the other struct.
			holderType, principalType := ownerType, target
			if _, isMany := collectionTarget(field.Type); isMany {
				holderType, principalType = target, ownerType
			}

			holder, principal := mapping.forType(holderType), mapping.forType(principalType)

			principalColumn, err := mapping.principalColumn(ownerType, field.Name)
			if err != nil {
				return fmt.Errorf("linq: %w", err)
			}

			key := migrate.ForeignKey{
				Name:       namer.ForeignKeyName(holder.Table, []string{foreignColumn}, principal.Table),
				Columns:    []string{foreignColumn},
				RefTable:   principal.Table,
				RefColumns: []string{principalColumn},
			}

			// Both sides of a relation, the ManyToOne and the OneToMany, describe one foreign key.
			// Either of them can name it.
			explicitKey := holder.Table + "." + foreignColumn
			explicit := mapping.forType(ownerType).ForeignKeyNames[field.Name]

			if previous, named := explicitNames[explicitKey]; named && explicit != "" && previous != explicit {
				return fmt.Errorf("linq: the foreign key %s.%s is named %q on one side and %q on the other", holder.Table, foreignColumn, previous, explicit)
			}

			table := &snapshot.Tables[tableIndex(holder.Table)]
			if existing := slices.IndexFunc(table.ForeignKeys, func(other migrate.ForeignKey) bool {
				return slices.Equal(other.Columns, key.Columns) && other.RefTable == key.RefTable
			}); existing >= 0 {
				if explicit != "" {
					table.ForeignKeys[existing].Name = explicit
					explicitNames[explicitKey] = explicit
				}

				continue
			}

			if explicit != "" {
				key.Name = explicit
				explicitNames[explicitKey] = explicit
			}

			table.ForeignKeys = append(table.ForeignKeys, key)

			covered := slices.Equal(table.PrimaryKey, key.Columns) || slices.ContainsFunc(table.Indexes, func(other migrate.Index) bool {
				return coversForeignKey(other, foreignColumn)
			})
			if !covered {
				table.Indexes = append(table.Indexes, migrate.Index{Name: namer.IndexName(holder.Table, key.Columns), Columns: key.Columns})
			}
		}
	}

	return nil
}

// constraintName is prefix_table_columns. Databases cut names at 63 or 64
// characters, so a long name keeps its start and ends with a hash of the whole.
func constraintName(prefix, table string, columns []string) string {
	name := strings.Join(append([]string{prefix, table}, columns...), "_")
	if len(name) <= 60 {
		return name
	}

	hash := fnv.New32a()
	_, _ = hash.Write([]byte(name))

	return fmt.Sprintf("%s_%08x", name[:51], hash.Sum32())
}

// Migrate applies the registered migrations that the database doesn't have
// yet. Import the package of your migrations, so they register themselves, and
// call it at startup if you want the program to bring its own database up to
// date. The dialect has to implement migrate.Dialect, which the ones of golinq do.
func (db *DB) Migrate(ctx context.Context) error {
	dialect, canMigrate := db.dialect.(migrate.Dialect)
	if db.scope != nil {
		return errors.New("linq: Migrate can't run in a transaction. Call it on the DB that Open returned")
	}

	if !canMigrate || db.conn == nil {
		return errors.New("linq: Migrate needs a connection and a dialect that implements migrate.Dialect")
	}

	return migrate.NewMigrator(db.conn, dialect, migrate.Registered()).Update(ctx, "")
}

// indexOf describes an index of the model for migrations.
func indexOf(entity *EntityMap, index IndexMap, namer ConstraintNamer) (migrate.Index, error) {
	columns := make([]string, len(index.Fields))
	for position, name := range index.Fields {
		columns[position], _ = entity.column(name)
	}

	name := index.Name

	if alternateNamer, canName := namer.(AlternateKeyNamer); name == "" && index.Alternate && canName {
		name = alternateNamer.AlternateKeyName(entity.Table, columns)
	}

	if name == "" {
		name = namer.IndexName(entity.Table, columns)
	}

	if len(index.Descending) > len(index.Fields) || len(index.Operators) > len(index.Fields) {
		return migrate.Index{}, fmt.Errorf("the index %s has more IsDescending or HasOperators values than fields", name)
	}

	described := migrate.Index{Name: name, Columns: columns, Unique: index.Unique, Method: index.Method, Filter: index.Filter, NullsNotDistinct: index.NullsNotDistinct}

	for position, descending := range index.Descending {
		if descending {
			described.Descending = append(described.Descending, columns[position])
		}
	}

	for position, operatorClass := range index.Operators {
		if operatorClass != "" {
			if described.Operators == nil {
				described.Operators = map[string]string{}
			}

			described.Operators[columns[position]] = operatorClass
		}
	}

	for _, field := range index.Include {
		column, found := entity.column(field)
		if !found {
			return migrate.Index{}, fmt.Errorf("the index %s includes %s, which has no column", name, field)
		}

		described.Include = append(described.Include, column)
	}

	return described, nil
}

// coversForeignKey tells whether an index makes the lookups of a foreign key fast: it starts with the column, and
// it has all rows and a method that finds a value.
func coversForeignKey(index migrate.Index, column string) bool {
	return len(index.Columns) > 0 && index.Columns[0] == column && index.Filter == "" &&
		(index.Method == "" || strings.EqualFold(index.Method, "btree") || strings.EqualFold(index.Method, "hash"))
}
