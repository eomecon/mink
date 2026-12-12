package mssql

import (
	"database/sql/driver"
	"strconv"
	"time"

	"github.com/microsoft/go-mssqldb"
)

// Layouts for the zone-less date and time values. They are the core's own
// layouts for a DATE and a zone-less TIMESTAMP, so SQL Server wall clocks read
// exactly like PostgreSQL's.
const (
	dateLayout      = "2006-01-02"
	timeLayout      = "15:04:05.999999999"
	timestampLayout = "2006-01-02T15:04:05.999999999"
)

// Type names go-mssqldb reports for the values that need shaping.
const (
	typeDecimal    = "DECIMAL"
	typeMoney      = "MONEY"
	typeSmallMoney = "SMALLMONEY"
	typeGUID       = "UNIQUEIDENTIFIER"
	typeReal       = "REAL"
	typeDate       = "DATE"
	typeTime       = "TIME"
	typeVariant    = "SQL_VARIANT"
)

// shape converts one value go-mssqldb produced into the Go shape the core
// renders faithfully. declared is the driver's own DatabaseTypeName.
//
// go-mssqldb hands decimal, money and uniqueidentifier values over as raw
// bytes, which the core cannot tell apart from a binary column, and every
// date and time type as a time.Time whose location says nothing about zones:
// a zone-less DATETIME2 arrives in UTC just like an instant would. Leaving
// those to the core would report a wall clock as a UTC instant, so the
// conversion happens here, where the declared type is known.
func shape(v driver.Value, declared string) driver.Value {
	switch x := v.(type) {
	case []byte:
		if x == nil {
			return nil
		}
		switch declared {
		case typeDecimal, typeMoney, typeSmallMoney:
			// Exact decimal text from the server; it never meets a float.
			return string(x)
		case typeGUID:
			var id mssql.UniqueIdentifier
			if err := id.Scan(x); err == nil {
				return id.String()
			}
		}
	case time.Time:
		return shapeTime(x, declared)
	case float64:
		// REAL is a 32-bit float the driver widened to float64. Printing the
		// widened bits shows 0.1 as 0.10000000149011612; the shortest text
		// that round-trips as the 32-bit value is what the server holds.
		if declared == typeReal {
			return strconv.FormatFloat(x, 'g', -1, 32)
		}
	}
	return v
}

// shapeTime renders a time.Time by what its type means.
//
// DATE, TIME and the zone-less date/time types keep their wall clock and get
// no zone suffix: the value has no instant to report. DATETIMEOFFSET carries
// an offset and is left alone, so the core prints it as a UTC instant like a
// PostgreSQL timestamptz. A SQL_VARIANT does not report which of those it
// holds, so the value decides: the driver anchors a time-of-day to 0001-01-01,
// a zone-less value is decoded in UTC, and an offset only exists on
// DATETIMEOFFSET.
func shapeTime(t time.Time, declared string) driver.Value {
	if declared == typeVariant {
		switch {
		case t.Year() == 1 && t.Month() == time.January && t.Day() == 1:
			return t.Format(timeLayout)
		case t.Location() == time.UTC:
			return t.Format(timestampLayout)
		default:
			return t
		}
	}
	switch declared {
	case typeDate:
		return t.Format(dateLayout)
	case typeTime:
		return t.Format(timeLayout)
	case "DATETIME2", "DATETIME", "SMALLDATETIME":
		return t.Format(timestampLayout)
	}
	return t
}
