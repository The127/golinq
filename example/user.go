package example

import (
	"time"

	"github.com/The127/golinq/linq"
)

// User maps by default to the table "users" with the columns id, name, age,
// email and created_at.
type User struct {
	ID        int
	Name      string
	Age       int
	Email     *string
	CreatedAt time.Time
	// Orders are the orders that have this user's ID in their UserID field.
	Orders linq.OneToMany[Order]
}

// Customer is configured by CustomerConfiguration: table "people".
type Customer struct {
	ID       int
	FullName string
}

// CustomerConfiguration maps Customer to the table "people".
type CustomerConfiguration struct{}

func (CustomerConfiguration) Configure(builder *linq.EntityBuilder[Customer]) {
	builder.ToTable("people")
	builder.Property(func(c Customer) any { return c.FullName }).HasColumn("full_name")
}

type UserSummary struct {
	Label string
	Years int
}

// Order belongs to a User. It maps to the table "orders" with the columns
// id, user_id and total.
type Order struct {
	ID     int
	UserID int
	Total  int
	// User is the user whose ID is in UserID.
	User linq.ManyToOne[User]
	// Lines are the products of this order.
	Lines linq.OneToMany[OrderLine]
}

// UserOrder is the result of joining a User with one of their Orders.
type UserOrder struct {
	Name  string
	Total int
}

// OrderLine is one product of an Order. It maps to the table "order_lines".
type OrderLine struct {
	ID      int
	OrderID int
	Product string
	Order   linq.ManyToOne[Order]
}

// UserLine is the result of joining a User with the products of their orders.
type UserLine struct {
	Name    string
	Product string
}

// UserMaybeOrder is the result of a left join. Total is nil for a User
// without an Order.
type UserMaybeOrder struct {
	Name  string
	Total *int
}

// Stock is the quantity of a product in a warehouse. A product is named by a
// warehouse and a sku together, which is a composite key that the mapping
// doesn't support, so the struct is keyless.
type Stock struct {
	Warehouse string
	Sku       string
	Quantity  int
}

func (Stock) Keyless() {}

// Price is what a product costs in a warehouse.
type Price struct {
	Warehouse string
	Sku       string
	Amount    int
}

func (Price) Keyless() {}

// StockValue is the result of joining a Stock with its Price.
type StockValue struct {
	Warehouse string
	Sku       string
	Value     int
}
