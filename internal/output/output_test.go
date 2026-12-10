package output_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/eomecon/mink"
	"github.com/eomecon/mink/internal/output"
)

// TestWriteProducesOneIndentedObject pins the stdout contract.
func TestWriteProducesOneIndentedObject(t *testing.T) {
	var buf bytes.Buffer
	err := output.Write(&buf, output.Success(map[string]any{"version": "0.1.0"}))
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	text := buf.String()
	if !strings.HasPrefix(text, "{\n  \"success\": true,\n  \"data\": {") {
		t.Errorf("not two-space indented:\n%s", text)
	}
	if !strings.HasSuffix(text, "}\n") {
		t.Errorf("missing trailing newline:\n%q", text)
	}
	dec := json.NewDecoder(strings.NewReader(text))
	var first map[string]any
	if err := dec.Decode(&first); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if dec.More() {
		t.Errorf("stdout carries more than one JSON value:\n%s", text)
	}
	if first["success"] != true {
		t.Errorf("success = %v", first["success"])
	}
}

// TestBatchMapsStatementRun covers both success and failure envelopes.
func TestBatchMapsStatementRun(t *testing.T) {
	ok := output.Batch(mink.Batch{
		Version: mink.SchemaVersion,
		Success: true,
		Results: []mink.Result{{
			Stmt:    "select 1",
			Outcome: mink.OutcomeRows,
			Cols:    [][3]string{{"1", "", ""}},
			Rows:    [][]any{{"1"}},
			Count:   1,
		}},
		Skipped: []mink.Skipped{},
	})
	if !ok.Success || ok.Version != mink.SchemaVersion || len(ok.Results) != 1 || ok.Error != nil {
		t.Errorf("envelope = %+v", ok)
	}

	bad := output.Batch(mink.Batch{
		Version: mink.SchemaVersion,
		Success: false,
		Results: []mink.Result{{
			Stmt:    "insert into missing values (1)",
			Outcome: mink.OutcomeFailed,
			Cols:    [][3]string{},
			Rows:    [][]any{},
			Error:   &mink.StmtError{Code: mink.CodeStatementFailed, Message: "no such table: missing"},
		}},
		Skipped: []mink.Skipped{{Stmt: "select 1", Reason: "not executed: an earlier statement failed"}},
	})
	if bad.Success || bad.Error == nil {
		t.Fatalf("envelope = %+v", bad)
	}
	if bad.Error.Code != mink.CodeStatementFailed {
		t.Errorf("code = %q", bad.Error.Code)
	}
	if !strings.Contains(bad.Error.Message, "statement 1 failed") {
		t.Errorf("message = %q, want statement position", bad.Error.Message)
	}
	if len(bad.Skipped) != 1 {
		t.Errorf("skipped = %+v", bad.Skipped)
	}
}

// TestFailureEnvelopeHasCode keeps coded failures uniform.
func TestFailureEnvelopeHasCode(t *testing.T) {
	env := output.Failure(output.CodeNotFound, `datasource "x" not found`)
	if env.Success || env.Error == nil || env.Error.Code != output.CodeNotFound {
		t.Fatalf("envelope = %+v", env)
	}
	if env.Version != 0 {
		t.Errorf("version = %d, want omitted", env.Version)
	}
}
