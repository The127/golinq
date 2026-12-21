package linq_test

import (
	"strings"
	"testing"

	"github.com/The127/golinq/dialect/postgres"
	"github.com/The127/golinq/linq"
)

type orderLine struct {
	ID        int
	CreatedAt string
	UserID    int    `db:"owner"`
	Note      string `index:""`
}

type namedTable struct{ ID int }

func (namedTable) TableName() string { return "legacy_names" }

func TestNamingChoosesTheNamesOfTablesAndColumns(t *testing.T) {
	tests := map[string]struct {
		naming linq.Naming
		table  string
		column string
	}{
		"the default is snake_case and plural": {linq.Naming{}, "order_lines", "created_at"},
		"singular":                             {linq.Naming{Singular: true}, "order_line", "created_at"},
		"pascal case":                          {linq.Naming{Case: linq.PascalCase, Singular: true}, "OrderLine", "CreatedAt"},
		"camel case":                           {linq.Naming{Case: linq.CamelCase}, "orderLines", "createdAt"},
		"lower case":                           {linq.Naming{Case: linq.LowerCase}, "orderlines", "createdat"},
		"upper snake case":                     {linq.Naming{Case: linq.UpperSnakeCase}, "ORDER_LINES", "CREATED_AT"},
		"a prefix":                             {linq.Naming{TablePrefix: "app_"}, "app_order_lines", "created_at"},
	}

	for name, test := range tests {
		t.Run(name, func(t *testing.T) {
			db := linq.Open(nil, postgres.Dialect{}, linq.WithNamingStrategy(test.naming))

			statement, _, err := db.Source[orderLine]().ToSQL()

			if err != nil || !strings.Contains(statement, `FROM "`+test.table+`" `) || !strings.Contains(statement, `"`+test.column+`"`) {
				t.Errorf("got %q and %v, want the table %s and the column %s", statement, err, test.table, test.column)
			}
		})
	}
}

func TestNamingKeepsWhatTheModelNamesItself(t *testing.T) {
	db := linq.Open(nil, postgres.Dialect{}, linq.WithNamingStrategy(linq.Naming{Case: linq.PascalCase, TablePrefix: "app_"}))

	orders, _, ordersErr := db.Source[orderLine]().ToSQL()
	legacy, _, legacyErr := db.Source[namedTable]().ToSQL()

	if ordersErr != nil || !strings.Contains(orders, `"owner"`) || legacyErr != nil || !strings.Contains(legacy, `FROM "legacy_names"`) {
		t.Errorf("got %q, %v and %q, %v, want the db tag and TableName to win", orders, ordersErr, legacy, legacyErr)
	}
}

type shoutingNames struct{}

func (shoutingNames) TableName(typeName string) string   { return "T_" + strings.ToUpper(typeName) }
func (shoutingNames) ColumnName(fieldName string) string { return "C_" + strings.ToUpper(fieldName) }

func TestAStrategyOfYourOwnNamesTheTablesAndColumns(t *testing.T) {
	db := linq.Open(nil, postgres.Dialect{}, linq.WithNamingStrategy(shoutingNames{}))

	statement, _, err := db.Source[namedTable2]().ToSQL()

	if err != nil || !strings.Contains(statement, `FROM "T_NAMEDTABLE2"`) || !strings.Contains(statement, `"C_ID"`) {
		t.Errorf("got %q and %v", statement, err)
	}
}

type namedTable2 struct{ ID int }

func TestUseNamingStrategyWorksUntilAStructIsMapped(t *testing.T) {
	db := linq.Open(nil, postgres.Dialect{})

	first := db.UseNamingStrategy(linq.Naming{Singular: true})
	_, _, queryErr := db.Source[orderLine]().ToSQL()
	second := db.UseNamingStrategy(linq.Naming{})

	if first != nil || queryErr != nil || second == nil {
		t.Errorf("got %v, %v and %v, want no error, no error and a refusal", first, queryErr, second)
	}
}

func TestTheNamesOfIndexesFollowTheStrategy(t *testing.T) {
	db := linq.Open(nil, postgres.Dialect{}, linq.WithNamingStrategy(linq.Naming{Case: linq.PascalCase, Singular: true}))
	db.Entity[orderLine]()

	snapshot, err := db.Snapshot()

	if err != nil || len(snapshot.Tables) != 1 || snapshot.Tables[0].Name != "OrderLine" || snapshot.Tables[0].Indexes[0].Name != "IX_OrderLine_Note" {
		t.Errorf("got %+v and %v, want the table OrderLine and the index IX_OrderLine_Note", snapshot, err)
	}
}
