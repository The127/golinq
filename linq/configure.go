package linq

import (
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// EntityConfiguration configures how one struct maps to the database. Put the
// mapping of a struct in a type of its own, and apply it at startup:
//
//	type AuthorConfiguration struct{}
//
//	func (AuthorConfiguration) Configure(builder *linq.EntityBuilder[Author]) {
//		builder.ToTable("writers")
//		builder.HasKey(func(a Author) any { return a.Code })
//		builder.Property(func(a Author) any { return a.FullName }).HasColumn("name")
//		builder.HasMany(func(a Author) linq.OneToMany[Book] { return a.Books }).
//			HasForeignKey(func(b Book) any { return b.WrittenBy })
//	}
//
//	err := db.Apply(AuthorConfiguration{})
//
// A configuration wins over the annotations of the struct, and those win over
// the conventions. The functions only name fields, and the precompiler reads
// them, so a renamed field breaks the build and not the first query.
type EntityConfiguration[T any] interface {
	Configure(builder *EntityBuilder[T])
}

// Apply runs a configuration and stores the mapping it builds. Apply all
// configurations before the first query, and then call Validate.
func (db *DB) Apply[T any](configuration EntityConfiguration[T]) error {
	entityType := reflect.TypeFor[T]()
	builder := &EntityBuilder[T]{entity: db.mapping.forType(entityType).clone()}
	configuration.Configure(builder)

	if err := errors.Join(builder.problems...); err != nil {
		return fmt.Errorf("linq: configuring %s: %w", entityType.Name(), err)
	}

	db.mapping.replace(entityType, builder.entity)
	db.mapping.register(entityType)

	return nil
}

// Entity adds a struct to the model, so migrations create its table. Apply
// does the same for the structs it configures. The types that navigation
// properties lead to join the model by themselves.
func (db *DB) Entity[T any]() {
	db.mapping.register(reflect.TypeFor[T]())
}

// EntityBuilder changes the mapping of T. It is the argument of Configure.
type EntityBuilder[T any] struct {
	pendingLambdas
	entity   *EntityMap
	problems []error
}

// WithLambda is what the precompiler puts in front of a call that takes a
// function. Don't call it yourself.
func (builder *EntityBuilder[T]) WithLambda(body Node, args func() []any) *EntityBuilder[T] {
	builder.addLambda(body, args)
	return builder
}

// ToTable names the table.
func (builder *EntityBuilder[T]) ToTable(table string) *EntityBuilder[T] {
	builder.entity.Table = table
	return builder
}

// HasKey names the field that identifies a row.
func (builder *EntityBuilder[T]) HasKey(_ func(T) any) *EntityBuilder[T] {
	name := builder.fieldName()
	if builder.mapped(name) {
		builder.entity.Key, builder.entity.Keyless = name, false
		builder.entity.taggedKeys = nil
	}

	return builder
}

// HasPrimaryKeyName names the primary key constraint in the database. Without
// a name, the NamingStrategy chooses one, and by default the database does.
// MySQL accepts the name and calls every primary key PRIMARY.
func (builder *EntityBuilder[T]) HasPrimaryKeyName(name string) *EntityBuilder[T] {
	builder.entity.PrimaryKeyName = name
	return builder
}

// WithPrimaryKeyError makes SaveChanges return err when a row with the same key
// exists already. The error still matches ErrUniqueViolation, and errors.As finds the *DatabaseError.
func (builder *EntityBuilder[T]) WithPrimaryKeyError(err error) *EntityBuilder[T] {
	builder.entity.PrimaryKeyError = err
	return builder
}

// HasCheckConstraint adds a CHECK constraint that migrations create: a function
// that every row has to satisfy, written like the condition of Where.
//
//	builder.HasCheckConstraint("ck_users_age", func(u User) bool { return u.Age >= 0 && u.Age < 150 })
//
// The function can't read other tables, and the values it captures are written
// into the SQL, so they have to be a string, a bool or a number. For anything
// else, use HasCheckConstraintSQL.
func (builder *EntityBuilder[T]) HasCheckConstraint(name string, _ func(T) bool) *CheckBuilder[T] {
	condition := builder.takeLambda()
	condition.rowType = reflect.TypeFor[T]()

	return builder.addCheck(CheckMap{Name: name, Condition: &condition})
}

// HasQueryFilter adds a condition to every query on the entity, like a soft
// delete or a tenant:
//
//	builder.HasQueryFilter(func(u User) bool { return !u.Deleted })
//
// The filter applies to Source, to the rows that Include loads, to joins and to
// subqueries, and to a Session's Find. Call IgnoreQueryFilters on a query to
// leave it out. It doesn't apply to a ManyToOne field that a lambda follows,
// or to what SaveChanges reads and writes. Values the function captures are
// read once, when you configure the entity. A second call replaces the filter.
func (builder *EntityBuilder[T]) HasQueryFilter(_ func(T) bool) *EntityBuilder[T] {
	filter := builder.takeLambda()
	filter.rowType = reflect.TypeFor[T]()
	builder.entity.QueryFilter = &filter

	return builder
}

// HasCheckConstraintSQL adds a CHECK constraint that is SQL. Write a column as
// {{name}} where it needs the quotes of the database, like {{age}} >= 0. It ties
// the migration to the databases that know the SQL.
func (builder *EntityBuilder[T]) HasCheckConstraintSQL(name, condition string) *CheckBuilder[T] {
	return builder.addCheck(CheckMap{Name: name, SQL: condition})
}

func (builder *EntityBuilder[T]) addCheck(check CheckMap) *CheckBuilder[T] {
	if check.Name == "" {
		builder.fail("%s: a check constraint needs a name", reflect.TypeFor[T]().Name())
		return &CheckBuilder[T]{builder: builder, position: -1}
	}

	builder.entity.Checks = append(slices.Clone(builder.entity.Checks), check)

	return &CheckBuilder[T]{builder: builder, position: len(builder.entity.Checks) - 1}
}

// CheckBuilder configures a CHECK constraint.
type CheckBuilder[T any] struct {
	builder  *EntityBuilder[T]
	position int
}

// WithError makes SaveChanges return err when a row violates the check. The
// error still matches ErrCheckViolation, and errors.As finds the *DatabaseError.
func (check *CheckBuilder[T]) WithError(err error) *CheckBuilder[T] {
	if check.position >= 0 {
		check.builder.entity.Checks[check.position].Err = err
	}

	return check
}

// HasNoKey says that the struct has no key. Its rows can be read, but it can't
// have navigation properties.
func (builder *EntityBuilder[T]) HasNoKey() *EntityBuilder[T] {
	builder.entity.Key, builder.entity.Keyless = "", true
	builder.entity.taggedKeys = nil

	return builder
}

// Property starts the configuration of one field.
func (builder *EntityBuilder[T]) Property(_ func(T) any) *PropertyBuilder[T] {
	name := builder.fieldName()
	builder.mapped(name)

	return &PropertyBuilder[T]{builder: builder, name: name}
}

// Ignore leaves a field out of the mapping.
func (builder *EntityBuilder[T]) Ignore(_ func(T) any) *EntityBuilder[T] {
	name := builder.fieldName()
	if builder.mapped(name) {
		builder.entity.Fields = slices.DeleteFunc(builder.entity.Fields, func(other FieldMap) bool { return other.Name == name })
		if builder.entity.Key == name {
			builder.entity.Key = ""
		}
	}

	return builder
}

// HasIndex adds an index for migrations. The function returns one field, or a
// struct literal with keyed fields for an index on more than one:
//
//	builder.HasIndex(func(a Author) any { return a.Name }).IsUnique()
//	builder.HasIndex(func(s Stock) any { return stockKey{Warehouse: s.Warehouse, Sku: s.Sku} })
func (builder *EntityBuilder[T]) HasIndex(_ func(T) any) *IndexBuilder[T] {
	return builder.addIndex(builder.fieldNames())
}

func (builder *EntityBuilder[T]) addIndex(names []string) *IndexBuilder[T] {
	index := &IndexBuilder[T]{builder: builder, position: -1}
	if len(names) == 0 {
		return index
	}

	for _, name := range names {
		if !builder.mapped(name) {
			return index
		}
	}

	builder.entity.Indexes = append(builder.entity.Indexes, IndexMap{Fields: names})
	index.position = len(builder.entity.Indexes) - 1

	return index
}

// HasAlternateKey says that the field, or the fields of a struct literal, are
// unique and that a relationship can point to them, like a key:
//
//	builder.HasAlternateKey(func(u User) any { return u.Email })
//
// Migrations create a unique key named ak_table_columns. A relationship uses it
// with HasPrincipalKey or the tag principal:"Email". Like an index, the call
// returns a builder, so WithError names the error of a duplicate value.
func (builder *EntityBuilder[T]) HasAlternateKey(_ func(T) any) *IndexBuilder[T] {
	index := builder.addIndex(builder.fieldNames())
	index.change(func(mapped *IndexMap) { mapped.Unique, mapped.Alternate = true, true })

	return index
}

// HasMany starts the configuration of a OneToMany field.
func (builder *EntityBuilder[T]) HasMany[C any](_ func(T) OneToMany[C]) *CollectionBuilder[T, C] {
	name := builder.fieldName()
	if field, found := reflect.TypeFor[T]().FieldByName(name); found {
		if target, isMany := collectionTarget(field.Type); !isMany || target != reflect.TypeFor[C]() {
			builder.fail("%s is not a OneToMany[%s] field", name, reflect.TypeFor[C]().Name())
		}
	}

	return &CollectionBuilder[T, C]{builder: builder, name: name}
}

// HasOne starts the configuration of a ManyToOne field.
func (builder *EntityBuilder[T]) HasOne[R any](_ func(T) ManyToOne[R]) *ReferenceBuilder[T, R] {
	name := builder.fieldName()
	if field, found := reflect.TypeFor[T]().FieldByName(name); found {
		if target, isOne := referenceTarget(field.Type); !isOne || target != reflect.TypeFor[R]() {
			builder.fail("%s is not a ManyToOne[%s] field", name, reflect.TypeFor[R]().Name())
		}
	}

	return &ReferenceBuilder[T, R]{builder: builder, name: name}
}

// fieldName reads the field that the next function names. The functions must
// return a field of their parameter, like func(a Author) any { return a.Code }.
func (builder *EntityBuilder[T]) fieldName() string {
	return namedField(&builder.pendingLambdas, reflect.TypeFor[T](), &builder.problems)
}

// fieldNames reads the fields that the next function names, one or a struct literal of them.
func (builder *EntityBuilder[T]) fieldNames() []string {
	return fieldNamesOf(&builder.pendingLambdas, reflect.TypeFor[T](), &builder.problems)
}

func fieldNamesOf(lambdas *pendingLambdas, rowType reflect.Type, problems *[]error) []string {
	body := lambdas.takeLambda().body

	items := []ProjectionItem{{Value: body}}
	if projection, isStruct := body.(Projection); isStruct {
		items = projection.Items
	}

	names := make([]string, 0, len(items))
	for _, item := range items {
		field, isField := item.Value.(Field)
		if !isField || field.Source != 0 || len(field.Path) > 0 {
			*problems = append(*problems, errors.New("a function must return a field of its parameter, or a struct literal of them, like func(a Author) any { return a.Code }"))
			return nil
		}

		if _, found := rowType.FieldByName(field.Name); !found {
			*problems = append(*problems, fmt.Errorf("%s has no field %s", rowType.Name(), field.Name))
			return nil
		}

		names = append(names, field.Name)
	}

	return names
}

// mapped checks that the struct has a field of this name that is not left out.
func (builder *EntityBuilder[T]) mapped(name string) bool {
	if name == "" {
		return false
	}

	for _, field := range builder.entity.Fields {
		if field.Name == name {
			return true
		}
	}

	if _, isField := reflect.TypeFor[T]().FieldByName(name); !isField {
		builder.fail("%s has no field %s", reflect.TypeFor[T]().Name(), name)
	} else {
		builder.fail("%s.%s is a navigation property or is left out, so it has no column", reflect.TypeFor[T]().Name(), name)
	}

	return false
}

func (builder *EntityBuilder[T]) fail(format string, arguments ...any) {
	builder.problems = append(builder.problems, fmt.Errorf(format, arguments...))
}

// namedField takes the next lambda, which has to be a field of the row type.
func namedField(lambdas *pendingLambdas, rowType reflect.Type, problems *[]error) string {
	body := lambdas.takeLambda().body

	field, isField := body.(Field)
	if !isField || field.Source != 0 || len(field.Path) > 0 {
		*problems = append(*problems, errors.New("a function must return a field of its parameter, like func(a Author) any { return a.Code }"))
		return ""
	}

	if _, found := rowType.FieldByName(field.Name); !found {
		*problems = append(*problems, fmt.Errorf("%s has no field %s", rowType.Name(), field.Name))
		return ""
	}

	return field.Name
}

// PropertyBuilder configures one field.
type PropertyBuilder[T any] struct {
	builder *EntityBuilder[T]
	name    string
}

// HasColumn names the column of the field.
func (property *PropertyBuilder[T]) HasColumn(column string) *PropertyBuilder[T] {
	for index, field := range property.builder.entity.Fields {
		if field.Name == property.name {
			property.builder.entity.Fields[index].Column = column
		}
	}

	return property
}

// HasMaxLength limits a string column. It matters to migrations.
func (property *PropertyBuilder[T]) HasMaxLength(length int) *PropertyBuilder[T] {
	property.change(func(field *FieldMap) { field.MaxLength = length })
	return property
}

// IsJSON stores the field as JSON in one column, like the tag db:",json". The
// field can be a struct, a map, a slice or a pointer to one. A nil pointer is a NULL.
func (property *PropertyBuilder[T]) IsJSON() *PropertyBuilder[T] {
	property.change(func(field *FieldMap) { field.JSON = true })
	return property
}

// HasColumnType names the SQL type of the column, like "jsonb". It matters to
// migrations, which would choose a type from the Go type otherwise. It ties
// the migration to the databases that know the type.
func (property *PropertyBuilder[T]) HasColumnType(sqlType string) *PropertyBuilder[T] {
	property.change(func(field *FieldMap) { field.SQLType = sqlType })
	return property
}

// HasDefaultValue gives the column a default, which migrations write into the
// table. The value is a string, a bool, a number, and nothing else. A Session
// leaves out a field that is empty, so the database fills it in, and the
// entity gets the value after SaveChanges. That means you can't write the
// empty value of a field that has a default.
func (property *PropertyBuilder[T]) HasDefaultValue(value any) *PropertyBuilder[T] {
	literal, err := sqlLiteral(value)
	if err != nil {
		property.builder.fail("%s.%s: %v", reflect.TypeFor[T]().Name(), property.name, err)
		return property
	}

	return property.HasDefaultValueSQL(literal)
}

// HasDefaultValueSQL gives the column a default that is a SQL expression, like
// "now()" or "gen_random_uuid()". It ties the migration to the databases that
// know the expression. MySQL wants an expression that is not a plain value in
// parentheses, like "(uuid())". See HasDefaultValue for what a Session does with it.
func (property *PropertyBuilder[T]) HasDefaultValueSQL(expression string) *PropertyBuilder[T] {
	property.change(func(field *FieldMap) { field.DefaultSQL = expression })
	return property
}

// WithNotNullError makes SaveChanges return err when a NULL is written to the
// column, which the database refuses if the column is not nullable. The error
// still matches ErrNotNullViolation, and errors.As finds the *DatabaseError.
func (property *PropertyBuilder[T]) WithNotNullError(err error) *PropertyBuilder[T] {
	property.change(func(field *FieldMap) { field.NotNullError = err })
	return property
}

// ValueGeneratedNever stops the database from numbering the rows of an
// integer key. By default it does, like EF Core.
func (property *PropertyBuilder[T]) ValueGeneratedNever() *PropertyBuilder[T] {
	property.change(func(field *FieldMap) { field.NoIdentity = true })
	return property
}

// IsVersion makes the integer field the version of the row. A Session sets it
// to 1 on insert and adds 1 on every update, and refuses to update or delete a
// row that someone else changed in the meantime.
func (property *PropertyBuilder[T]) IsVersion() *PropertyBuilder[T] {
	property.change(func(field *FieldMap) { field.Version = true })
	return property
}

// IsXmin makes the uint32 field the version of the row, and the version is the xmin that
// PostgreSQL keeps on every row. It is like the tag db:",xmin". The field is not a column,
// so migrations don't create one. A Session reads it with the row and gets the new one from
// every INSERT and UPDATE. It only works on PostgreSQL.
func (property *PropertyBuilder[T]) IsXmin() *PropertyBuilder[T] {
	property.change(func(field *FieldMap) {
		field.Version, field.Xmin = true, true
		field.Column = "xmin"
	})

	return property
}

func (property *PropertyBuilder[T]) change(apply func(*FieldMap)) {
	for index := range property.builder.entity.Fields {
		if property.builder.entity.Fields[index].Name == property.name {
			apply(&property.builder.entity.Fields[index])
		}
	}
}

// IndexBuilder configures an index.
type IndexBuilder[T any] struct {
	pendingLambdas
	builder  *EntityBuilder[T]
	position int
}

// IsUnique makes the database refuse two rows with the same values.
func (index *IndexBuilder[T]) IsUnique() *IndexBuilder[T] {
	index.change(func(mapped *IndexMap) { mapped.Unique = true })
	return index
}

// WithError makes SaveChanges return err, and not a *DatabaseError alone, when
// a duplicate value violates this index. It has to be unique. The error still
// matches ErrUniqueViolation, and errors.As finds the *DatabaseError.
func (index *IndexBuilder[T]) WithError(err error) *IndexBuilder[T] {
	index.change(func(mapped *IndexMap) { mapped.Err = err })
	return index
}

// HasDatabaseName names the index. Without a name, migrations make one from the table and the columns.
func (index *IndexBuilder[T]) HasDatabaseName(name string) *IndexBuilder[T] {
	index.change(func(mapped *IndexMap) { mapped.Name = name })
	return index
}

// HasMethod says how the database stores the index. Postgres has "btree", "hash",
// "gin", "gist", "spgist" and "brin". MySQL has "btree", "hash", "fulltext" and "spatial".
func (index *IndexBuilder[T]) HasMethod(method string) *IndexBuilder[T] {
	index.change(func(mapped *IndexMap) { mapped.Method = method })
	return index
}

// IsDescending sorts columns from the highest to the lowest. Give one bool for
// each field of the index, in order, like IsDescending(false, true).
func (index *IndexBuilder[T]) IsDescending(descending ...bool) *IndexBuilder[T] {
	index.change(func(mapped *IndexMap) { mapped.Descending = descending })
	return index
}

// HasOperators gives each field of the index its operator class, like "gin_trgm_ops",
// in order. Write "" for a field that has none. Postgres only.
func (index *IndexBuilder[T]) HasOperators(operatorClasses ...string) *IndexBuilder[T] {
	index.change(func(mapped *IndexMap) { mapped.Operators = operatorClasses })
	return index
}

// HasFilter keeps only the rows that match the SQL condition in the index, like "deleted_at IS NULL".
// It ties the migration to the databases that have partial indexes, which is Postgres.
func (index *IndexBuilder[T]) HasFilter(condition string) *IndexBuilder[T] {
	index.change(func(mapped *IndexMap) { mapped.Filter = condition })
	return index
}

// AreNullsDistinct says whether a unique index sees two NULLs as different values,
// which is what databases do by default. Pass false for Postgres 15's NULLS NOT DISTINCT.
func (index *IndexBuilder[T]) AreNullsDistinct(distinct bool) *IndexBuilder[T] {
	index.change(func(mapped *IndexMap) { mapped.NullsNotDistinct = !distinct })
	return index
}

// WithLambda is what the precompiler puts in front of a call that takes a
// function. Don't call it yourself.
func (index *IndexBuilder[T]) WithLambda(body Node, args func() []any) *IndexBuilder[T] {
	index.addLambda(body, args)
	return index
}

// IncludeProperties stores more fields in the index, without sorting by them.
// The function returns one field, or a struct literal of fields, like HasIndex.
// Postgres only.
func (index *IndexBuilder[T]) IncludeProperties(_ func(T) any) *IndexBuilder[T] {
	names := fieldNamesOf(&index.pendingLambdas, reflect.TypeFor[T](), &index.builder.problems)
	for _, name := range names {
		if !index.builder.mapped(name) {
			return index
		}
	}

	index.change(func(mapped *IndexMap) { mapped.Include = append(slices.Clone(mapped.Include), names...) })

	return index
}

func (index *IndexBuilder[T]) change(apply func(*IndexMap)) {
	if index.position >= 0 {
		apply(&index.builder.entity.Indexes[index.position])
	}
}

// CollectionBuilder configures a OneToMany field of T that holds rows of C.
type CollectionBuilder[T, C any] struct {
	pendingLambdas
	builder *EntityBuilder[T]
	name    string
}

// WithLambda is what the precompiler puts in front of a call that takes a
// function. Don't call it yourself.
func (collection *CollectionBuilder[T, C]) WithLambda(body Node, args func() []any) *CollectionBuilder[T, C] {
	collection.addLambda(body, args)
	return collection
}

// HasForeignKey names the field of C that holds the key of T.
func (collection *CollectionBuilder[T, C]) HasForeignKey(_ func(C) any) *CollectionBuilder[T, C] {
	foreign := namedField(&collection.pendingLambdas, reflect.TypeFor[C](), &collection.builder.problems)
	if foreign != "" && collection.name != "" {
		collection.builder.entity.Relations[collection.name] = foreign
	}

	return collection
}

// HasPrincipalKey names the field of T that the foreign key points to. It has to
// be the key or an alternate key of T. Without it, the foreign key points to the key.
func (collection *CollectionBuilder[T, C]) HasPrincipalKey(_ func(T) any) *CollectionBuilder[T, C] {
	principal := namedField(&collection.pendingLambdas, reflect.TypeFor[T](), &collection.builder.problems)
	if principal != "" && collection.name != "" {
		collection.builder.entity.PrincipalKeys[collection.name] = principal
	}

	return collection
}

// WithError makes SaveChanges return err when this foreign key is violated. The
// error still matches ErrForeignKeyViolation, and errors.As finds the *DatabaseError.
func (collection *CollectionBuilder[T, C]) WithError(err error) *CollectionBuilder[T, C] {
	if collection.name != "" {
		collection.builder.entity.ForeignKeyErrors[collection.name] = err
	}

	return collection
}

// HasConstraintName names the foreign key constraint in the database.
func (collection *CollectionBuilder[T, C]) HasConstraintName(name string) *CollectionBuilder[T, C] {
	if collection.name != "" {
		collection.builder.entity.ForeignKeyNames[collection.name] = name
	}

	return collection
}

// ReferenceBuilder configures a ManyToOne field of T that points to a row of R.
type ReferenceBuilder[T, R any] struct {
	pendingLambdas
	builder *EntityBuilder[T]
	name    string
}

// WithLambda is what the precompiler puts in front of a call that takes a
// function. Don't call it yourself.
func (reference *ReferenceBuilder[T, R]) WithLambda(body Node, args func() []any) *ReferenceBuilder[T, R] {
	reference.addLambda(body, args)
	return reference
}

// HasForeignKey names the field of T that holds the key of R.
func (reference *ReferenceBuilder[T, R]) HasForeignKey(_ func(T) any) *ReferenceBuilder[T, R] {
	foreign := namedField(&reference.pendingLambdas, reflect.TypeFor[T](), &reference.builder.problems)
	if foreign != "" && reference.name != "" {
		reference.builder.entity.Relations[reference.name] = foreign
	}

	return reference
}

// HasPrincipalKey names the field of R that the foreign key points to. It has to
// be the key or an alternate key of R. Without it, the foreign key points to the key.
func (reference *ReferenceBuilder[T, R]) HasPrincipalKey(_ func(R) any) *ReferenceBuilder[T, R] {
	principal := namedField(&reference.pendingLambdas, reflect.TypeFor[R](), &reference.builder.problems)
	if principal != "" && reference.name != "" {
		reference.builder.entity.PrincipalKeys[reference.name] = principal
	}

	return reference
}

// WithError makes SaveChanges return err when this foreign key is violated. The
// error still matches ErrForeignKeyViolation, and errors.As finds the *DatabaseError.
func (reference *ReferenceBuilder[T, R]) WithError(err error) *ReferenceBuilder[T, R] {
	if reference.name != "" {
		reference.builder.entity.ForeignKeyErrors[reference.name] = err
	}

	return reference
}

// HasConstraintName names the foreign key constraint in the database.
func (reference *ReferenceBuilder[T, R]) HasConstraintName(name string) *ReferenceBuilder[T, R] {
	if reference.name != "" {
		reference.builder.entity.ForeignKeyNames[reference.name] = name
	}

	return reference
}

// sqlLiteral writes a value as a SQL literal, for a default.
func sqlLiteral(value any) (string, error) {
	reflected := reflect.ValueOf(value)

	switch {
	case !reflected.IsValid():
		return "", errors.New("a default value can't be nil. Leave the default out and make the field a pointer")
	case reflected.Kind() == reflect.String:
		return "'" + strings.ReplaceAll(reflected.String(), "'", "''") + "'", nil
	case reflected.Kind() == reflect.Bool:
		return strconv.FormatBool(reflected.Bool()), nil
	case reflected.CanInt():
		return strconv.FormatInt(reflected.Int(), 10), nil
	case reflected.CanUint():
		return strconv.FormatUint(reflected.Uint(), 10), nil
	case reflected.CanFloat():
		return strconv.FormatFloat(reflected.Float(), 'g', -1, 64), nil
	}

	return "", fmt.Errorf("a default value of the type %s can't be written. Use HasDefaultValueSQL", reflected.Type())
}
