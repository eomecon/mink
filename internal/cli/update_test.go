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
	"runtime"
	"strings"
	"testing"

	"github.com/eomecon/mink/internal/cli"
)

// assetLimit and binaryLimit mirror internal/update's bounds; the CLI keeps
// them unexported, so a test that proves the envelope names the limit spells
// the same numbers out again.
const (
	assetLimit  = 64 << 20
	binaryLimit = 128 << 20
)

// releaseAsset names the tarball for the running platform: the CLI has no
// platform flag, so a fake release must serve what this host asks for.
func releaseAsset() string {
	return "mink_9.9.9_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
}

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
	mux.HandleFunc("/releases/download/v9.9.9/"+releaseAsset(), func(w http.ResponseWriter, _ *http.Request) {
		w.Write(r.asset)
	})
	r.server = httptest.NewServer(mux)
	t.Cleanup(r.server.Close)
	return r
}

// releaseBinary is what a release tarball carries: a script that answers the
// version probe the way mink does.
func releaseBinary(version string) string {
	return "#!/bin/sh\nprintf '%s' '{\"success\":true,\"data\":{\"name\":\"mink\",\"version\":\"" +
		version + "\"}}'\n"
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

// oversizedTarball declares an entry just past the binary limit without writing
// its body, so the check can be exercised cheaply.
func oversizedTarball(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{
		Name: "mink_9.9.9_linux_amd64/mink", Mode: 0o755, Size: binaryLimit + 1, Typeflag: tar.TypeReg,
	}); err != nil {
		t.Fatalf("write tar header: %v", err)
	}
	_ = tw.Close()
	if err := gz.Close(); err != nil {
		t.Fatalf("close gzip: %v", err)
	}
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

// updateApp is the App one update test drives; each call gets its own home so
// a stray write cannot leak between tests.
func updateApp(t *testing.T, version, executable string) (*cli.App, *bytes.Buffer, *bytes.Buffer) {
	t.Helper()
	var out, errBuf bytes.Buffer
	app := cli.New(&out, &errBuf, t.TempDir())
	app.Version = version
	app.ExecutablePath = executable
	return app, &out, &errBuf
}

func TestUpdateCheckReportsWithoutInstalling(t *testing.T) {
	body := releaseBinary("9.9.9")
	asset := releaseTarball(t, body)
	r := newFakeRelease(t, asset, releaseChecksums(releaseAsset(), asset))
	bin := fakeBinary(t)

	app, out, errBuf := updateApp(t, "1.0.0", bin)
	if code := app.Run([]string{"update", "--check", "--base-url", r.server.URL}); code != 0 {
		t.Fatalf("exit = %d\n%s%s", code, out.String(), errBuf.String())
	}
	data := envelope(t, out.String())["data"].(map[string]any)
	if data["checked"] != true || data["up_to_date"] == true {
		t.Errorf("data = %v", data)
	}
	if data["target"] != "9.9.9" || data["asset"] != releaseAsset() {
		t.Errorf("data = %v", data)
	}
	if data["installed"] != "" || data["backup"] != "" {
		t.Errorf("--check reported a write: %v", data)
	}
	if data["downgrade"] != false {
		t.Errorf("downgrade = %v, want false", data["downgrade"])
	}
	if got, _ := os.ReadFile(bin); string(got) != "old" {
		t.Errorf("binary = %q, want it untouched", got)
	}
}

func TestUpdateCheckReportsUpToDate(t *testing.T) {
	body := releaseBinary("9.9.9")
	asset := releaseTarball(t, body)
	r := newFakeRelease(t, asset, releaseChecksums(releaseAsset(), asset))
	bin := fakeBinary(t)

	app, out, errBuf := updateApp(t, "9.9.9", bin)
	if code := app.Run([]string{"update", "--check", "--base-url", r.server.URL}); code != 0 {
		t.Fatalf("exit = %d\n%s%s", code, out.String(), errBuf.String())
	}
	data := envelope(t, out.String())["data"].(map[string]any)
	if data["up_to_date"] != true || data["checked"] != true {
		t.Errorf("data = %v, want an up-to-date report", data)
	}
	if got, _ := os.ReadFile(bin); string(got) != "old" {
		t.Errorf("binary = %q, want it untouched", got)
	}
}

func TestUpdateReplacesTheBinary(t *testing.T) {
	body := releaseBinary("9.9.9")
	asset := releaseTarball(t, body)
	r := newFakeRelease(t, asset, releaseChecksums(releaseAsset(), asset))
	bin := fakeBinary(t)

	app, out, errBuf := updateApp(t, "1.0.0", bin)
	if code := app.Run([]string{"update", "--base-url", r.server.URL}); code != 0 {
		t.Fatalf("exit = %d\n%s%s", code, out.String(), errBuf.String())
	}
	data := envelope(t, out.String())["data"].(map[string]any)
	if data["installed"] != bin {
		t.Errorf("installed = %v, want %s", data["installed"], bin)
	}
	if data["path"] != nil {
		t.Errorf("path = %v, want it omitted for a plain file", data["path"])
	}
	if data["backup"] != bin+".bak-1.0.0" {
		t.Errorf("backup = %v", data["backup"])
	}
	if got, _ := os.ReadFile(bin); string(got) != body {
		t.Errorf("binary = %q, want the release", got)
	}
	if got, _ := os.ReadFile(data["backup"].(string)); string(got) != "old" {
		t.Errorf("backup = %q, want the previous binary", got)
	}
}

func TestUpdateRefusesDowngrade(t *testing.T) {
	body := releaseBinary("9.9.9")
	asset := releaseTarball(t, body)
	r := newFakeRelease(t, asset, releaseChecksums(releaseAsset(), asset))
	bin := fakeBinary(t)

	app, out, errBuf := updateApp(t, "10.0.0", bin)
	if code := app.Run([]string{"update", "--version", "9.9.9", "--base-url", r.server.URL}); code == 0 {
		t.Fatalf("exit = 0, want a refusal\n%s%s", out.String(), errBuf.String())
	}
	env := envelope(t, out.String())
	failure := env["error"].(map[string]any)
	if failure["code"] != "update_failed" {
		t.Errorf("code = %v, want update_failed", failure["code"])
	}
	want := "refusing to downgrade from 10.0.0 to 9.9.9; pass --allow-downgrade"
	if !strings.Contains(failure["message"].(string), want) {
		t.Errorf("message = %q, want it to carry %q", failure["message"], want)
	}
	if got, _ := os.ReadFile(bin); string(got) != "old" {
		t.Errorf("binary = %q, want it untouched", got)
	}
}

func TestUpdateAllowsDowngrade(t *testing.T) {
	body := releaseBinary("9.9.9")
	asset := releaseTarball(t, body)
	r := newFakeRelease(t, asset, releaseChecksums(releaseAsset(), asset))
	bin := fakeBinary(t)

	app, out, errBuf := updateApp(t, "10.0.0", bin)
	if code := app.Run([]string{"update", "--version", "9.9.9", "--allow-downgrade", "--base-url", r.server.URL}); code != 0 {
		t.Fatalf("exit = %d\n%s%s", code, out.String(), errBuf.String())
	}
	data := envelope(t, out.String())["data"].(map[string]any)
	if data["downgrade"] != true || data["up_to_date"] == true {
		t.Errorf("data = %v, want a downgrade", data)
	}
	if data["latest"] != "9.9.9" || data["target"] != "9.9.9" {
		t.Errorf("latest = %v target = %v, want the explicit version in both", data["latest"], data["target"])
	}
	if got, _ := os.ReadFile(bin); string(got) != body {
		t.Errorf("binary = %q, want the release", got)
	}
	if data["backup"] != bin+".bak-10.0.0" {
		t.Errorf("backup = %v", data["backup"])
	}
}

func TestUpdateWarnsOnPlainHTTPSource(t *testing.T) {
	app, out, errBuf := updateApp(t, "1.0.0", fakeBinary(t))
	args := []string{"update", "--check", "--version", "9.9.9", "--base-url", "http://mirror.example.com/mink"}
	if code := app.Run(args); code != 0 {
		t.Fatalf("exit = %d\n%s%s", code, out.String(), errBuf.String())
	}
	// envelope() also proves stdout carries exactly one JSON object.
	if _, ok := envelope(t, out.String())["data"].(map[string]any); !ok {
		t.Fatalf("stdout = %s, want the usual envelope", out.String())
	}
	stderr := errBuf.String()
	if !strings.Contains(stderr, "warning:") || !strings.Contains(stderr, "http://mirror.example.com/mink") {
		t.Errorf("stderr = %q, want a plain-http warning naming the source", stderr)
	}
	if !strings.Contains(stderr, "checksums.txt and the asset share that origin") {
		t.Errorf("stderr = %q, want it to explain the shared origin", stderr)
	}
}

func TestUpdateDoesNotWarnOnLoopbackHTTP(t *testing.T) {
	body := releaseBinary("9.9.9")
	asset := releaseTarball(t, body)
	r := newFakeRelease(t, asset, releaseChecksums(releaseAsset(), asset))

	app, out, errBuf := updateApp(t, "1.0.0", fakeBinary(t))
	if code := app.Run([]string{"update", "--check", "--version", "9.9.9", "--base-url", r.server.URL}); code != 0 {
		t.Fatalf("exit = %d\n%s%s", code, out.String(), errBuf.String())
	}
	if errBuf.Len() != 0 {
		t.Errorf("stderr = %q, want silence for loopback http", errBuf.String())
	}
}

func TestUpdateReportsChecksumMismatchAsFailure(t *testing.T) {
	asset := releaseTarball(t, releaseBinary("9.9.9"))
	r := newFakeRelease(t, asset, releaseChecksums(releaseAsset(), []byte("other")))
	bin := fakeBinary(t)

	app, out, _ := updateApp(t, "1.0.0", bin)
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

func TestUpdateRejectsOversizedAsset(t *testing.T) {
	asset := bytes.Repeat([]byte("a"), assetLimit+1)
	r := newFakeRelease(t, asset, releaseChecksums(releaseAsset(), asset))
	bin := fakeBinary(t)

	app, out, _ := updateApp(t, "1.0.0", bin)
	if code := app.Run([]string{"update", "--base-url", r.server.URL}); code == 0 {
		t.Fatalf("exit = 0, want the oversized asset refused\n%s", out.String())
	}
	t.Logf("failure envelope:\n%s", strings.TrimSpace(out.String()))
	failure := envelope(t, out.String())["error"].(map[string]any)
	if failure["code"] != "update_failed" {
		t.Errorf("code = %v, want update_failed", failure["code"])
	}
	message := failure["message"].(string)
	for _, want := range []string{"67108864", "67108865"} {
		if !strings.Contains(message, want) {
			t.Errorf("message = %q, want it to carry %q", message, want)
		}
	}
	if got, _ := os.ReadFile(bin); string(got) != "old" {
		t.Errorf("binary = %q, want it untouched", got)
	}
}

func TestUpdateRejectsOversizedBinary(t *testing.T) {
	asset := oversizedTarball(t)
	r := newFakeRelease(t, asset, releaseChecksums(releaseAsset(), asset))
	bin := fakeBinary(t)

	app, out, _ := updateApp(t, "1.0.0", bin)
	if code := app.Run([]string{"update", "--base-url", r.server.URL}); code == 0 {
		t.Fatalf("exit = 0, want the oversized entry refused\n%s", out.String())
	}
	t.Logf("failure envelope:\n%s", strings.TrimSpace(out.String()))
	failure := envelope(t, out.String())["error"].(map[string]any)
	if failure["code"] != "update_failed" {
		t.Errorf("code = %v, want update_failed", failure["code"])
	}
	message := failure["message"].(string)
	for _, want := range []string{"134217728", "134217729"} {
		if !strings.Contains(message, want) {
			t.Errorf("message = %q, want it to carry %q", message, want)
		}
	}
	if got, _ := os.ReadFile(bin); string(got) != "old" {
		t.Errorf("binary = %q, want it untouched", got)
	}
}

func TestUpdateKeepsSymlink(t *testing.T) {
	body := releaseBinary("9.9.9")
	asset := releaseTarball(t, body)
	r := newFakeRelease(t, asset, releaseChecksums(releaseAsset(), asset))

	dir := t.TempDir()
	real := filepath.Join(dir, "mink-1.0.0")
	if err := os.WriteFile(real, []byte("old"), 0o755); err != nil {
		t.Fatalf("write real binary: %v", err)
	}
	realPath, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatalf("resolve real binary: %v", err)
	}
	link := filepath.Join(dir, "mink")
	if err := os.Symlink(real, link); err != nil {
		t.Fatalf("symlink: %v", err)
	}

	app, out, errBuf := updateApp(t, "1.0.0", link)
	if code := app.Run([]string{"update", "--base-url", r.server.URL}); code != 0 {
		t.Fatalf("exit = %d\n%s%s", code, out.String(), errBuf.String())
	}
	data := envelope(t, out.String())["data"].(map[string]any)
	if data["installed"] != realPath || data["path"] != link {
		t.Errorf("installed = %v path = %v, want %s and %s", data["installed"], data["path"], realPath, link)
	}
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatalf("lstat link: %v", err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("%s is no longer a symlink", link)
	}
	if target, _ := os.Readlink(link); target != real {
		t.Errorf("link points at %q, want %q", target, real)
	}
	if got, _ := os.ReadFile(real); string(got) != body {
		t.Errorf("real binary = %q, want the release", got)
	}
}

func TestUpdateReadsMirrorAndVersionFromEnvironment(t *testing.T) {
	body := releaseBinary("9.9.9")
	asset := releaseTarball(t, body)
	r := newFakeRelease(t, asset, releaseChecksums(releaseAsset(), asset))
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
	if got, _ := os.ReadFile(bin); string(got) != body {
		t.Errorf("binary = %q, want the release", got)
	}
}
