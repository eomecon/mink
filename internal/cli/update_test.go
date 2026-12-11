package cli_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/eomecon/mink/internal/cli"
)

// fakeRelease serves the layout scripts/install.sh and `mink update` share.
type fakeRelease struct {
	server *httptest.Server
	checks string
	asset  []byte
}

func newFakeRelease(t *testing.T, asset []byte, checks string) *fakeRelease {
	t.Helper()
	r := &fakeRelease{asset: asset, checks: checks}
	mux := http.NewServeMux()
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, "/releases/tag/v9.9.9", http.StatusFound)
	})
	mux.HandleFunc("/releases/download/v9.9.9/checksums.txt", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, r.checks)
	})
	mux.HandleFunc("/releases/download/v9.9.9/mink_9.9.9_linux_amd64.tar.gz", func(w http.ResponseWriter, _ *http.Request) {
		w.Write(r.asset)
	})
	r.server = httptest.NewServer(mux)
	t.Cleanup(r.server.Close)
	return r
}

func releaseTarball(t *testing.T, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	body := []byte(content)
	if err := tw.WriteHeader(&tar.Header{
		Name: "mink_9.9.9_linux_amd64/mink", Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg,
	}); err != nil {
		t.Fatalf("write tar header: %v", err)
	}
	tw.Write(body)
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func releaseChecksums(asset string, body []byte) string {
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]) + "  " + asset + "\n"
}

func fakeBinary(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mink")
	if err := os.WriteFile(path, []byte("old"), 0o755); err != nil {
		t.Fatalf("write fake binary: %v", err)
	}
	return path
}

func TestUpdateCheckReportsWithoutInstalling(t *testing.T) {
	asset := releaseTarball(t, "new")
	r := newFakeRelease(t, asset, releaseChecksums("mink_9.9.9_linux_amd64.tar.gz", asset))
	bin := fakeBinary(t)

	var out, errBuf bytes.Buffer
	app := cli.New(&out, &errBuf, t.TempDir())
	app.Version = "1.0.0"
	app.ExecutablePath = bin
	if code := app.Run([]string{"update", "--check", "--base-url", r.server.URL}); code != 0 {
		t.Fatalf("exit = %d\n%s%s", code, out.String(), errBuf.String())
	}
	data := envelope(t, out.String())["data"].(map[string]any)
	if data["checked"] != true || data["up_to_date"] == true {
		t.Errorf("data = %v", data)
	}
	if data["target"] != "9.9.9" || data["asset"] != "mink_9.9.9_linux_amd64.tar.gz" {
		t.Errorf("data = %v", data)
	}
	if data["installed"] != "" || data["backup"] != "" {
		t.Errorf("--check reported a write: %v", data)
	}
	if got, _ := os.ReadFile(bin); string(got) != "old" {
		t.Errorf("binary = %q, want it untouched", got)
	}
}

func TestUpdateReplacesTheBinary(t *testing.T) {
	asset := releaseTarball(t, "new")
	r := newFakeRelease(t, asset, releaseChecksums("mink_9.9.9_linux_amd64.tar.gz", asset))
	bin := fakeBinary(t)

	var out, errBuf bytes.Buffer
	app := cli.New(&out, &errBuf, t.TempDir())
	app.Version = "1.0.0"
	app.ExecutablePath = bin
	if code := app.Run([]string{"update", "--base-url", r.server.URL}); code != 0 {
		t.Fatalf("exit = %d\n%s%s", code, out.String(), errBuf.String())
	}
	data := envelope(t, out.String())["data"].(map[string]any)
	if data["installed"] != bin {
		t.Errorf("installed = %v, want %s", data["installed"], bin)
	}
	if data["backup"] != bin+".bak-1.0.0" {
		t.Errorf("backup = %v", data["backup"])
	}
	if got, _ := os.ReadFile(bin); string(got) != "new" {
		t.Errorf("binary = %q, want the release", got)
	}
	if got, _ := os.ReadFile(data["backup"].(string)); string(got) != "old" {
		t.Errorf("backup = %q, want the previous binary", got)
	}
}

func TestUpdateReportsChecksumMismatchAsFailure(t *testing.T) {
	asset := releaseTarball(t, "new")
	r := newFakeRelease(t, asset, releaseChecksums("mink_9.9.9_linux_amd64.tar.gz", []byte("other")))
	bin := fakeBinary(t)

	var out, errBuf bytes.Buffer
	app := cli.New(&out, &errBuf, t.TempDir())
	app.Version = "1.0.0"
	app.ExecutablePath = bin
	if code := app.Run([]string{"update", "--base-url", r.server.URL}); code == 0 {
		t.Fatalf("exit = 0, want failure\n%s", out.String())
	}
	env := envelope(t, out.String())
	if env["success"] != false {
		t.Errorf("success = %v", env["success"])
	}
	failure := env["error"].(map[string]any)
	if failure["code"] != "update_failed" {
		t.Errorf("code = %v, want update_failed", failure["code"])
	}
	if got, _ := os.ReadFile(bin); string(got) != "old" {
		t.Errorf("binary = %q, want it untouched", got)
	}
}

func TestUpdateReadsMirrorAndVersionFromEnvironment(t *testing.T) {
	asset := releaseTarball(t, "new")
	r := newFakeRelease(t, asset, releaseChecksums("mink_9.9.9_linux_amd64.tar.gz", asset))
	bin := fakeBinary(t)

	var out, errBuf bytes.Buffer
	app := cli.New(&out, &errBuf, t.TempDir())
	app.Version = "1.0.0"
	app.ExecutablePath = bin
	env := map[string]string{"MINK_BASE_URL": r.server.URL, "MINK_VERSION": "v9.9.9"}
	app.LookupEnv = func(name string) (string, bool) {
		v, ok := env[name]
		return v, ok
	}
	if code := app.Run([]string{"update"}); code != 0 {
		t.Fatalf("exit = %d\n%s%s", code, out.String(), errBuf.String())
	}
	if got, _ := os.ReadFile(bin); string(got) != "new" {
		t.Errorf("binary = %q, want the release", got)
	}
}
