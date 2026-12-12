package trino

import (
	"database/sql/driver"
)

// rows wraps a driver.Rows and shapes every value it yields.
//
// Only the column type name is forwarded. The core reads no other
// ColumnType query, and the name is what decides how a value is rendered.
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
// The client fills its column types while it reads the first page, so a name
// read before that point would index an empty slice. An unnamed column is then
// labelled from its first value by the core, which is the contract for a
// driver that reports no type.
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
