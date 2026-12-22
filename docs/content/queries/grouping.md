# Grouping

`GroupBy` puts the rows with the same key in a group. `Where` after it filters the groups, and `Select` reads them:

```go
totals, err := db.Source[Order]().
	GroupBy(func(o Order) int { return o.UserID }).
	Where(func(g linq.Group[int, Order]) bool { return g.Count() > 1 }).
	Select(func(g linq.Group[int, Order]) UserTotals {
		return UserTotals{
			UserID:  g.Key,
			Orders:  g.Count(),
			Total:   g.Sum(func(o Order) int { return o.Total }),
			Average: g.Avg(func(o Order) int { return o.Total }),
		}
	}).
	ToList(ctx)
```

This runs `GROUP BY user_id HAVING COUNT(*) > ?`. A group has `Key`, `Count()`, `Sum`, `Avg`, `Min` and `Max`.
To group by more than one column, return a struct literal with keyed fields and read one field of it, like `g.Key.UserID`.

Note that the numbers in a key, like the `40` in `o.Total % 40`, go into the SQL text and not into the arguments. The database needs the key in the column list and in `GROUP BY` to be the same expression. A key that is a number alone, like `GroupBy(func(o Order) int { return 0 })`, puts all rows in one group. That is a way to add up a whole table, and an empty table gives no group.
A key can't hold text, dates or other values besides columns. Group by a column and do the calculation in `Select`.

After `GroupBy` you can sort and page the groups. Their functions read the group like `Where` does:

```go
top, err := db.Source[Order]().
	GroupBy(func(o Order) int { return o.UserID }).
	OrderByDescending(func(g linq.Group[int, Order]) any { return g.Sum(func(o Order) int { return o.Total }) }).
	Take(3).
	Select(func(g linq.Group[int, Order]) int { return g.Key }).
	ToList(ctx)
```

`OrderBy`, `Skip` and `Take` before `GroupBy` are refused, because they would mean the rows and not the groups.
