// Package shop is a small model for the migration tests. It shows the pieces
// that migrations read: types, keys, indexes and navigation properties.
package shop

import (
	"time"

	"github.com/The127/golinq/linq"
)

// Customer is a person who orders.
type Customer struct {
	ID     int
	Email  string `max:"200"`
	Name   string
	Joined time.Time
	Phone  *string `max:"30"`
	Orders linq.OneToMany[Order]
}

// Order is what one customer buys at one time.
type Order struct {
	ID         int
	CustomerID int
	Total      int
	Note       *string
	PlacedAt   time.Time
	Customer   linq.ManyToOne[Customer]
	Items      linq.OneToMany[OrderItem]
}

// OrderItem is one line of an order.
type OrderItem struct {
	ID       int
	OrderID  int
	Sku      string `max:"60"`
	Quantity int
	Order    linq.ManyToOne[Order]
}

// CustomerConfiguration makes the email unique.
type CustomerConfiguration struct{}

// Configure makes the email address of a customer unique.
func (CustomerConfiguration) Configure(builder *linq.EntityBuilder[Customer]) {
	builder.HasIndex(func(c Customer) any { return c.Email }).IsUnique()
}

// ConfigureModel is what `golinq migrations add` calls to learn the schema.
func ConfigureModel(db *linq.DB) error {
	db.Entity[Order]() // OrderItem and Customer follow from its navigation properties
	return db.Apply(CustomerConfiguration{})
}
