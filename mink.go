// Package mink is a small, agent-oriented SQL execution core.
//
// The library is the product and cmd/mink is a thin shell around it. Open
// creates one handle per data source; Exec runs a list of statements in order,
// stops at the first failure and reports per-statement results that map one to
// one onto the CLI's JSON output contract.
//
// Two properties are deliberate:
//
//   - No implicit retries. Every statement in a Batch runs at most once, so a
//     failure is never masked by a replay with different side effects.
//   - One statement per Stmt. The core never concatenates SQL with
//     multiStatements=true, which keeps every error attributable to its
//     statement.
package mink

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Version is the released library and CLI version. A release tag must match
// it: the release workflow refuses to build when "v"+Version differs from the
// pushed tag.
const Version = "0.2.0"

// SchemaVersion is the version of the result envelope this package produces.
const SchemaVersion = 1

// DefaultPreview is the number of rows returned per statement when Opts.Preview
// is unset and Opts.Full is false.
const DefaultPreview = 20

// Statement outcomes reported in Result.Outcome.
const (
	OutcomeRows     = "rows"     // statement returned a result set
	OutcomeAffected = "affected" // statement ran without a result set
	OutcomeFailed   = "failed"   // statement failed, see Result.Error
)

// Statement error codes reported in StmtError.Code.
const (
	CodeStatementFailed = "statement_failed"
	CodeContextCanceled = "context_canceled"
)

// CodeSSHTunnelFailed is reported when a jump-host tunnel cannot be built. The
// error message names the stage (config, resolve, dial, handshake, auth,
// hostkey, forward) so a caller can tell a typo from a network problem.
const CodeSSHTunnelFailed = "ssh_tunnel_failed"

// ErrClosed is returned when a Conn is used after Close.
var ErrClosed = errors.New("mink: connection is closed")

// ErrNoStatements is returned when Exec is called with no statements.
var ErrNoStatements = errors.New("mink: no statements to execute")

// TLS modes accepted in Spec.TLS. A driver maps them onto whatever its
// transport can express and must reject a mode it cannot, instead of falling
// back to plaintext.
const (
	TLSDisable    = "disable"
	TLSSkipVerify = "skip-verify"
	TLSPreferred  = "preferred"
	TLSVerifyFull = "verify-full"
)

// TimeHint tells the core how a driver's time.Time values should be rendered.
//
// The zero value keeps the historical behavior: every time.Time is an absolute
// instant and is printed as RFC3339Nano in UTC. A driver whose columns
// distinguish zoned instants from zone-less wall-clock values opts into
// TimeHintDeclared, which lets the declared column type pick the shape.
type TimeHint int

const (
	// TimeHintUTC renders every time.Time as an RFC3339Nano instant in UTC.
	// Use it when the declared column type is only a hint a database may not
	// enforce (SQLite has no real column types).
	TimeHintUTC TimeHint = iota
	// TimeHintDeclared renders by declared type: DATE as a date, TIMESTAMP
	// without a zone suffix, and anything else, TIMESTAMPTZ included, as an
	// RFC3339Nano instant in UTC. The original offset of a timestamptz is not
	// recoverable, so keeping the instant stable beats echoing the process's
	// local zone.
	TimeHintDeclared
)

// DefaultTLS is the mode used when Spec.TLS is empty: no TLS.
const DefaultTLS = TLSDisable

// TLSModes returns the accepted TLS modes in documented order.
func TLSModes() []string {
	return []string{TLSDisable, TLSSkipVerify, TLSPreferred, TLSVerifyFull}
}

// Spec describes how to reach a data source.
//
// Driver is a registered driver type ("sqlite", "mysql"). DSN is a
// driver-specific target string; drivers that reach a server read the
// connection fields instead.
//
// Password is the resolved secret, never a stored one: mink persists nothing,
// and callers are expected to read the password from the environment at open
// time. Props carries extra driver parameters.
type Spec struct {
	Driver   string
	DSN      string
	Path     string
	Host     string
	Port     int
	Username string
	Password string
	Database string
	TLS      string
	Props    map[string]string
	// SSH, when set, reaches Host through a jump-host tunnel. The tunnel is
	// built per Open call and closed with the Conn; nothing listens longer.
	SSH *SSH
	// DialAddr overrides the TCP address a driver dials. The tunnel layer
	// sets it to its loopback listener, while Host stays the endpoint as seen
	// from the bastion and therefore the name TLS verifies.
	DialAddr string
	// TLSName overrides the name a driver verifies the server certificate
	// against. Empty means Host.
	TLSName string
}

// ConnectAddr is the TCP address a driver dials: the tunnel listener when one
// is active, otherwise Host:Port.
func (s Spec) ConnectAddr() string {
	if addr := strings.TrimSpace(s.DialAddr); addr != "" {
		return addr
	}
	return net.JoinHostPort(strings.TrimSpace(s.Host), strconv.Itoa(s.Port))
}

// ServerName is the name a driver verifies the server certificate against. A
// tunnel changes only the dialed address, never the certificate name.
func (s Spec) ServerName() string {
	if name := strings.TrimSpace(s.TLSName); name != "" {
		return name
	}
	return strings.TrimSpace(s.Host)
}

// OpenFunc opens a database handle for a Spec.
type OpenFunc func(ctx context.Context, spec Spec) (*sql.DB, error)

// ValueShape carries driver-supplied value-shaping rules that the core applies
// generically. A driver fills it in when its columns carry shapes the core
// cannot infer from the Go value alone.
//
// A zero ValueShape keeps the historical behavior: numbers as decimal strings,
// binary columns as Base64, and every time.Time as a UTC instant.
type ValueShape struct {
	// TimeHint selects how the core renders the time.Time values this driver
	// returns.
	TimeHint TimeHint
	// DateTypes names declared column types that hold a calendar date with no
	// time of day. A matching time.Time is rendered as YYYY-MM-DD even when
	// TimeHint is TimeHintUTC. The names stay in the driver so the core never
	// needs to know an engine's type spellings, and a database whose declared
	// types are unreliable (SQLite) simply leaves this empty.
	DateTypes []string
	// NestedType reports whether a declared column type holds a structured
	// value (an array, map or tuple). Such a value is rendered as compact JSON
	// text and the column encoding marker becomes EncodingJSON. The predicate
	// lives in the driver because only it knows its own type syntax.
	NestedType func(declaredType string) bool
}

// Driver is a registered driver type.
type Driver struct {
	Type string
	Open OpenFunc
	// ValueShape carries the driver's value-shaping rules. Embedding it keeps
	// Driver{TimeHint: ...} literals readable.
	ValueShape
	// QueryOnly marks a driver whose language cannot be classified by leading
	// keyword. Every statement then runs through the query path and is
	// reported as OutcomeRows. Without it, a statement such as SurrealQL's
	// INFO FOR DB or RETURN 1 would be guessed as a write and its rows lost.
	QueryOnly bool
	// Probe is the statement `datasource test` runs to prove a connection.
	// Empty means "select 1"; an engine whose language has no such statement
	// names its own (SurrealQL uses RETURN 1).
	Probe string
}

var (
	driversMu sync.RWMutex
	drivers   = make(map[string]Driver)
)

// Register adds a driver type. It panics on an empty or duplicate type: drivers
// register from init, so a clash is a programming error rather than a runtime
// condition callers could handle.
func Register(d Driver) {
	typ := strings.ToLower(strings.TrimSpace(d.Type))
	if typ == "" {
		panic("mink: driver type must not be empty")
	}
	if d.Open == nil {
		panic("mink: driver " + typ + " has no Open function")
	}
	driversMu.Lock()
	defer driversMu.Unlock()
	if _, ok := drivers[typ]; ok {
		panic("mink: driver " + typ + " registered twice")
	}
	drivers[typ] = Driver{Type: typ, Open: d.Open, ValueShape: d.ValueShape, QueryOnly: d.QueryOnly, Probe: d.Probe}
}

// Drivers returns the registered driver types, sorted.
func Drivers() []string {
	driversMu.RLock()
	defer driversMu.RUnlock()
	out := make([]string, 0, len(drivers))
	for typ := range drivers {
		out = append(out, typ)
	}
	sort.Strings(out)
	return out
}

// DriverFor looks up a registered driver type, case-insensitively.
func DriverFor(typ string) (Driver, bool) {
	driversMu.RLock()
	defer driversMu.RUnlock()
	d, ok := drivers[strings.ToLower(strings.TrimSpace(typ))]
	return d, ok
}

// Stmt is a single SQL statement with optional arguments. The core executes it
// exactly once.
type Stmt struct {
	SQL  string
	Args []any
}

// Opts tunes one Exec run. Options only change what is returned, never what
// runs: every statement still executes at most once.
type Opts struct {
	// Preview caps the rows returned per statement. Zero means DefaultPreview.
	Preview int
	// Full disables Preview and returns every row.
	Full bool
}

// rowLimit is the number of rows to keep, or -1 for unlimited.
func (o Opts) rowLimit() int {
	if o.Full {
		return -1
	}
	if o.Preview > 0 {
		return o.Preview
	}
	return DefaultPreview
}

// StmtError is a statement failure. Code is stable and machine readable;
// Message is the driver's message, unchanged.
type StmtError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *StmtError) Error() string { return e.Message }

// Skipped is a statement that never ran because an earlier one failed.
type Skipped struct {
	Stmt   string `json:"stmt"`
	Reason string `json:"reason"`
}

// Result is the outcome of one statement.
//
// Outcome is one of OutcomeRows, OutcomeAffected or OutcomeFailed. Count is the
// number of rows affected for statements without a result set, and the total
// number of rows produced by a query even when Rows was truncated by
// Opts.Preview, so a caller can detect truncation by comparing len(Rows) to
// Count.
type Result struct {
	Stmt    string      `json:"stmt"`
	Outcome string      `json:"outcome"`
	Count   int64       `json:"count"`
	Cols    [][3]string `json:"cols"`
	Rows    [][]any     `json:"rows"`
	Error   *StmtError  `json:"error,omitempty"`
}

// Batch is the outcome of one Exec run.
//
// Success is true only when every statement ran and none failed. Results holds
// the statements that ran, including the one that failed; Skipped holds the
// statements that never ran.
type Batch struct {
	Version int       `json:"version"`
	Success bool      `json:"success"`
	Results []Result  `json:"results"`
	Skipped []Skipped `json:"skipped"`
}

// Conn is one open data source. It owns exactly one database handle and one
// underlying connection, which keeps :memory: databases stable across
// statements.
type Conn struct {
	driver    string
	shape     ValueShape
	queryOnly bool
	db        *sql.DB
	tunnel    *Tunnel

	mu     sync.Mutex
	closed bool
}

// Open resolves a driver and opens a single connection to the data source.
//
// When Spec.SSH is set, Open builds one jump-host tunnel first, points the
// driver at its loopback listener and keeps the tunnel until Close. A tunnel
// failure is reported as *SSHTunnelError, before any driver runs.
func Open(ctx context.Context, spec Spec) (*Conn, error) {
	if strings.TrimSpace(spec.Driver) == "" {
		return nil, errors.New("mink: spec.Driver is required")
	}
	if strings.TrimSpace(spec.DSN) == "" && strings.TrimSpace(spec.Path) == "" && strings.TrimSpace(spec.Host) == "" {
		return nil, errors.New("mink: spec needs a DSN, a path or a host")
	}
	d, ok := DriverFor(spec.Driver)
	if !ok {
		return nil, fmt.Errorf("mink: unknown driver %q (registered: %s)", spec.Driver, strings.Join(Drivers(), ", "))
	}
	var tunnel *Tunnel
	if spec.SSH != nil && spec.SSH.Configured() {
		if strings.TrimSpace(spec.Host) == "" {
			return nil, tunnelError(StageConfig, errors.New("spec.SSH needs spec.Host: it is the endpoint as seen from the bastion"))
		}
		t, err := dialTunnel(ctx, *spec.SSH, net.JoinHostPort(spec.Host, strconv.Itoa(spec.Port)))
		if err != nil {
			return nil, err
		}
		tunnel = t
		spec.DialAddr = t.Addr()
		// TLS keeps verifying the real host name even though the socket now
		// comes from 127.0.0.1.
		spec.TLSName = spec.Host
	}
	db, err := d.Open(ctx, spec)
	if err != nil {
		if tunnel != nil {
			tunnel.Close()
		}
		return nil, fmt.Errorf("mink: open %s: %w", d.Type, err)
	}
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		if tunnel != nil {
			tunnel.Close()
		}
		return nil, fmt.Errorf("mink: open %s: %w", d.Type, err)
	}
	return &Conn{driver: d.Type, shape: d.ValueShape, queryOnly: d.QueryOnly, db: db, tunnel: tunnel}, nil
}

// Driver reports the resolved driver type.
func (c *Conn) Driver() string { return c.driver }

// Close releases the database handle and any tunnel built for it. It is safe
// to call more than once.
func (c *Conn) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	err := c.db.Close()
	if c.tunnel != nil {
		if terr := c.tunnel.Close(); err == nil {
			err = terr
		}
	}
	return err
}

// Exec runs stmts in order on one connection and stops at the first failure.
//
// A statement error is reported in the Batch, not as an error return: callers
// inspect Batch.Success and Result.Error. The error return is reserved for
// conditions that prevent running at all (no statements, a closed Conn, or a
// context already canceled).
func (c *Conn) Exec(ctx context.Context, stmts []Stmt, opts Opts) (Batch, error) {
	if len(stmts) == 0 {
		return Batch{}, ErrNoStatements
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return Batch{}, ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return Batch{}, err
	}

	batch := Batch{
		Version: SchemaVersion,
		Success: true,
		Results: make([]Result, 0, len(stmts)),
		Skipped: make([]Skipped, 0),
	}
	limit := opts.rowLimit()

	for _, stmt := range stmts {
		if !batch.Success {
			batch.Skipped = append(batch.Skipped, Skipped{
				Stmt:   stmt.SQL,
				Reason: "not executed: an earlier statement failed",
			})
			continue
		}
		if err := ctx.Err(); err != nil {
			batch.Success = false
			batch.Skipped = append(batch.Skipped, Skipped{
				Stmt:   stmt.SQL,
				Reason: "not executed: context canceled",
			})
			continue
		}
		res := c.execStmt(ctx, stmt, limit)
		batch.Results = append(batch.Results, res)
		if res.Error != nil {
			batch.Success = false
		}
	}
	return batch, nil
}

// execStmt runs one statement and classifies the result.
//
// A QueryOnly driver never consults IsQuery: its language has keywords the
// SQL heuristic misreads (SurrealQL's INFO, DEFINE and RETURN), and guessing a
// result-producing statement as a write would discard its rows.
func (c *Conn) execStmt(ctx context.Context, stmt Stmt, limit int) Result {
	res := Result{
		Stmt: stmt.SQL,
		Cols: make([][3]string, 0),
		Rows: make([][]any, 0),
	}
	if c.queryOnly || IsQuery(stmt.SQL) {
		res.Outcome = OutcomeRows
		if err := c.query(ctx, stmt, &res, limit); err != nil {
			return failedResult(stmt.SQL, err)
		}
		return res
	}

	res.Outcome = OutcomeAffected
	out, err := c.db.ExecContext(ctx, stmt.SQL, stmt.Args...)
	if err != nil {
		return failedResult(stmt.SQL, err)
	}
	// RowsAffected is best effort: drivers may not support it for every
	// statement, and a zero count is harmless for the caller.
	if n, err := out.RowsAffected(); err == nil {
		res.Count = n
	}
	return res
}

// query reads a result set. It keeps at most limit rows but counts all of them,
// so callers can tell a truncated result from a short one.
func (c *Conn) query(ctx context.Context, stmt Stmt, res *Result, limit int) error {
	rows, err := c.db.QueryContext(ctx, stmt.SQL, stmt.Args...)
	if err != nil {
		return err
	}
	defer rows.Close()

	types, err := rows.ColumnTypes()
	if err != nil {
		return err
	}
	seen := make(map[string]int, len(types))
	cols := make([][3]string, len(types))
	declared := make([]string, len(types))
	encodings := make([]string, len(types))
	for i, t := range types {
		declared[i] = strings.TrimSpace(t.DatabaseTypeName())
		cols[i] = [3]string{columnName(t.Name(), seen), declared[i], ""}
		encodings[i] = ColumnEncodingWithShape(declared[i], nil, c.shape)
	}

	values := make([]any, len(types))
	dest := make([]any, len(types))
	for i := range values {
		dest[i] = &values[i]
	}
	for rows.Next() {
		if err := rows.Scan(dest...); err != nil {
			return err
		}
		res.Count++
		if limit >= 0 && len(res.Rows) >= limit {
			continue
		}
		row := make([]any, len(values))
		for i, v := range values {
			// Some drivers (SQLite among them) report no type for an
			// expression column. The first value seen labels the column so
			// the envelope never carries an unnamed type, and later rows do
			// not rename it when their Go type differs.
			cols[i][1] = ColumnTypeName(cols[i][1], v)
			// A declared binary type marks the column Base64 even before a
			// row is read, but a textual value must clear that marker:
			// PostgreSQL's bit columns are declared BIT and arrive as "101".
			// A NULL row keeps the marker implied by the type.
			if enc := ColumnEncodingWithShape(declared[i], v, c.shape); enc != "" || v != nil {
				encodings[i] = enc
			}
			row[i], encodings[i] = NormalizeColumnValueWithShape(v, declared[i], c.shape, encodings[i])
		}
		res.Rows = append(res.Rows, row)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i, enc := range encodings {
		cols[i][2] = enc
	}
	res.Cols = cols
	return nil
}

// failedResult builds a Result for a statement that failed.
func failedResult(sqlText string, err error) Result {
	code := CodeStatementFailed
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		code = CodeContextCanceled
	}
	return Result{
		Stmt:    sqlText,
		Outcome: OutcomeFailed,
		Cols:    make([][3]string, 0),
		Rows:    make([][]any, 0),
		Error:   &StmtError{Code: code, Message: err.Error()},
	}
}
