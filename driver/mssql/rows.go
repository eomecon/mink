package mssql

import (
	"database/sql/driver"
)

// rows wraps a driver.Rows and shapes every value it yields.
//
// Only the column type name is forwarded. go-mssqldb answers the other
// ColumnType queries (length, precision, nullable, scan type) by panicking
// for a type id it does not know, and database/sql calls all of them at once
// from ColumnTypes; leaving them unimplemented reports "unknown" instead of
// taking the process down.
type rows struct {
	driver.Rows
	declared []string
}

// Next implements driver.Rows.
func (r *rows) Next(dest []driver.Value) error {
	if err := r.Rows.Next(dest); err != nil {
		return err
	}
	if r.declared == nil {
		r.declared = make([]string, len(dest))
		for i := range r.declared {
			r.declared[i] = r.name(i)
		}
	}
	for i := range dest {
		if i < len(r.declared) {
			dest[i] = shape(dest[i], r.declared[i])
		}
	}
	return nil
}

// ColumnTypeDatabaseTypeName implements driver.RowsColumnTypeDatabaseTypeName
// and keeps the server's own type name.
func (r *rows) ColumnTypeDatabaseTypeName(index int) string { return r.name(index) }

// name returns the declared type of one column.
//
// go-mssqldb panics for a type id it has no name for (NULL and the legacy
// type ids among them). An unnamed column is then labelled from its first
// value by the core, which is the contract for a driver that reports no type.
func (r *rows) name(index int) (name string) {
	defer func() {
		if recover() != nil {
			name = ""
		}
	}()
	if typed, ok := r.Rows.(driver.RowsColumnTypeDatabaseTypeName); ok {
		name = typed.ColumnTypeDatabaseTypeName(index)
	}
	return name
}
