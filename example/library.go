package example

import "github.com/The127/golinq/linq"

// Author and Book are mapped with annotations. The key of Author is not
// called ID, and the foreign key is not named after Author.
type Author struct {
	Code  int `db:"code,key"`
	Name  string
	Books linq.OneToMany[Book] `fk:"WrittenBy"`
}

type Book struct {
	ID        int
	WrittenBy int
	Title     string
	Author    linq.ManyToOne[Author] `fk:"WrittenBy"`
}

// Writer and Novel are the same tables as Author and Book. Their mapping is
// in the configurations below, and the tag on FullName is overridden there.
type Writer struct {
	Code     int
	FullName string `db:"wrong_column"`
	Novels   linq.OneToMany[Novel]
}

type Novel struct {
	ID         int
	AuthorCode int
	Title      string
	Writer     linq.ManyToOne[Writer]
}

type WriterConfiguration struct{}

func (WriterConfiguration) Configure(builder *linq.EntityBuilder[Writer]) {
	builder.ToTable("authors")
	builder.HasKey(func(w Writer) any { return w.Code })
	builder.Property(func(w Writer) any { return w.FullName }).HasColumn("name")
	builder.HasMany(func(w Writer) linq.OneToMany[Novel] { return w.Novels }).
		HasForeignKey(func(n Novel) any { return n.AuthorCode })
}

type NovelConfiguration struct{}

func (NovelConfiguration) Configure(builder *linq.EntityBuilder[Novel]) {
	builder.ToTable("books")
	builder.Property(func(n Novel) any { return n.AuthorCode }).HasColumn("written_by")
	builder.HasOne(func(n Novel) linq.ManyToOne[Writer] { return n.Writer }).
		HasForeignKey(func(n Novel) any { return n.AuthorCode })
}

// Publication names its table with a method.
type Publication struct {
	ID    int
	Title string
}

func (Publication) TableName() string { return "books" }

// Gadget and Part use the spelling Id, which the conventions accept in any letter case.
type Gadget struct {
	Id    int
	Parts linq.OneToMany[Part]
}

type Part struct {
	Id       int
	GadgetId int
	Gadget   linq.ManyToOne[Gadget]
}
