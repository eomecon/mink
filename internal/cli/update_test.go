package cli_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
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

// rewriteTransport sends every request to target's address, keeping the path
// and query. `mink update` derives hosts from --repo and from the region probe,
// so a test answers those hosts from a local server instead of asking the CLI
// to take a base URL it does not need.
type rewriteTransport struct{ target *url.URL }

func (t rewriteTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	clone := req.Clone(req.Context())
	clone.URL.Scheme = t.target.Scheme
	clone.URL.Host = t.target.Host
	clone.Host = t.target.Host
	return http.DefaultTransport.RoundTrip(clone)
}

// probeFailingTransport refuses the region probe at the transport level — the
// blocked-host case — and forwards everything else.
type probeFailingTransport struct{ target *url.URL }

func (t probeFailingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Hostname() == "ipinfo.io" {
		return nil, errors.New("ipinfo.io is unreachable")
	}
	return rewriteTransport{target: t.target}.RoundTrip(req)
}

// sourceRelease is a release root that also answers the region probe, so a run
// with no flags can be driven end to end. With api set it serves the Gitee v5
// shape; otherwise the GitHub redirect.
type sourceRelease struct {
	server        *httptest.Server
	api           bool
	country       string
	countryStatus int
	mu            sync.Mutex
	hits          map[string]int
}

func newSourceRelease(t *testing.T, api bool, country string, countryStatus int) *sourceRelease {
	t.Helper()
	asset := releaseTarball(t, releaseBinary("9.9.9"))
	checks := releaseChecksums(releaseAsset(), asset)
	r := &sourceRelease{api: api, country: country, countryStatus: countryStatus, hits: map[string]int{}}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		r.mu.Lock()
		r.hits[req.URL.Path]++
		r.mu.Unlock()
		switch req.URL.Path {
		case "/country":
			if r.countryStatus != 0 {
				w.WriteHeader(r.countryStatus)
				return
			}
			fmt.Fprint(w, r.country)
		case "/api/v5/repos/eomecon/mink/releases/latest":
			if !r.api {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			fmt.Fprint(w, `{"name":"v9.9.9","tag_name":"v9.9.9"}`)
		case "/eomecon/mink/releases/latest":
			http.Redirect(w, req, "/eomecon/mink/releases/tag/v9.9.9", http.StatusFound)
		case "/eomecon/mink/releases/download/v9.9.9/checksums.txt":
			fmt.Fprint(w, checks)
		case "/eomecon/mink/releases/download/v9.9.9/" + releaseAsset():
			w.Write(asset)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	r.server = httptest.NewServer(mux)
	t.Cleanup(r.server.Close)
	return r
}

// client is a client whose traffic lands on the fake server.
func (r *sourceRelease) client(t *testing.T) *http.Client {
	t.Helper()
	target, err := url.Parse(r.server.URL)
	if err != nil {
		t.Fatalf("parse %s: %v", r.server.URL, err)
	}
	return &http.Client{Transport: rewriteTransport{target: target}}
}

func (r *sourceRelease) hit(path string) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.hits[path]
}

func TestUpdateRejectsUnknownRepo(t *testing.T) {
	// No server is injected: an unknown --repo must be refused before anything
	// is fetched, so this test stays offline even without a fake.
	app, out, _ := updateApp(t, "1.0.0", fakeBinary(t))
	if code := app.Run([]string{"update", "--check", "--repo", "svn"}); code == 0 {
		t.Fatalf("exit = 0, want the unknown repo refused\n%s", out.String())
	}
	failure := envelope(t, out.String())["error"].(map[string]any)
	if failure["code"] != "invalid_argument" {
		t.Errorf("code = %v, want invalid_argument", failure["code"])
	}
	message := failure["message"].(string)
	for _, want := range []string{"github, gitee, gitcode"} {
		if !strings.Contains(message, want) {
			t.Errorf("message = %q, want it to list %q", message, want)
		}
	}
}

func TestUpdateRejectsRepoWithBaseURL(t *testing.T) {
	app, out, _ := updateApp(t, "1.0.0", fakeBinary(t))
	args := []string{"update", "--check", "--repo", "gitee", "--base-url", "https://mirror.example.com/mink"}
	if code := app.Run(args); code == 0 {
		t.Fatalf("exit = 0, want the conflict refused\n%s", out.String())
	}
	failure := envelope(t, out.String())["error"].(map[string]any)
	if failure["code"] != "invalid_argument" {
		t.Errorf("code = %v, want invalid_argument", failure["code"])
	}
	message := failure["message"].(string)
	for _, want := range []string{"--base-url", "--repo", "keep one"} {
		if !strings.Contains(message, want) {
			t.Errorf("message = %q, want it to carry %q", message, want)
		}
	}
}

func TestUpdateRejectsRepoWithBaseURLFromEnvironment(t *testing.T) {
	app, out, _ := updateApp(t, "1.0.0", fakeBinary(t))
	app.LookupEnv = func(name string) (string, bool) {
		if name == "MINK_BASE_URL" {
			return "https://mirror.example.com/mink", true
		}
		return "", false
	}
	if code := app.Run([]string{"update", "--check", "--repo", "gitee"}); code == 0 {
		t.Fatalf("exit = 0, want the conflict refused\n%s", out.String())
	}
	failure := envelope(t, out.String())["error"].(map[string]any)
	if failure["code"] != "invalid_argument" {
		t.Errorf("code = %v, want invalid_argument", failure["code"])
	}
	if message := failure["message"].(string); !strings.Contains(message, "MINK_BASE_URL") || !strings.Contains(message, "--repo") {
		t.Errorf("message = %q, want it to name both sources", message)
	}
}

func TestUpdateInstallsFromNamedRepo(t *testing.T) {
	r := newSourceRelease(t, true, "US", 0)
	bin := fakeBinary(t)

	app, out, errBuf := updateApp(t, "1.0.0", bin)
	app.HTTPClient = r.client(t)
	if code := app.Run([]string{"update", "--repo", "gitee"}); code != 0 {
		t.Fatalf("exit = %d\n%s%s", code, out.String(), errBuf.String())
	}
	data := envelope(t, out.String())["data"].(map[string]any)
	want := "https://gitee.com/eomecon/mink"
	if data["source"] != want {
		t.Errorf("source = %v, want %s", data["source"], want)
	}
	if data["target"] != "9.9.9" || data["asset"] != releaseAsset() {
		t.Errorf("data = %v", data)
	}
	if data["installed"] != bin {
		t.Errorf("installed = %v, want %s", data["installed"], bin)
	}
	if got, _ := os.ReadFile(bin); string(got) != releaseBinary("9.9.9") {
		t.Errorf("binary = %q, want the release", got)
	}
	// The asset really came from the path source names, through the Gitee v5
	// API: the probe was skipped and no redirect was asked for.
	assetPath := strings.TrimPrefix(want, "https://gitee.com") +
		"/releases/download/v9.9.9/" + releaseAsset()
	if r.hit(assetPath) != 1 {
		t.Errorf("asset fetched %d times from %s, want once", r.hit(assetPath), assetPath)
	}
	if r.hit("/api/v5/repos/eomecon/mink/releases/latest") != 1 {
		t.Errorf("v5 API hit %d times, want once", r.hit("/api/v5/repos/eomecon/mink/releases/latest"))
	}
	if r.hit("/country") != 0 {
		t.Errorf("region probed %d times despite --repo, want none", r.hit("/country"))
	}
}

func TestUpdateCheckProbesRegionOnce(t *testing.T) {
	r := newSourceRelease(t, true, "CN", 0)

	app, out, errBuf := updateApp(t, "1.0.0", fakeBinary(t))
	app.HTTPClient = r.client(t)
	if code := app.Run([]string{"update", "--check"}); code != 0 {
		t.Fatalf("exit = %d\n%s%s", code, out.String(), errBuf.String())
	}
	data := envelope(t, out.String())["data"].(map[string]any)
	if data["source"] != "https://gitee.com/eomecon/mink" {
		t.Errorf("source = %v, want the Gitee root", data["source"])
	}
	if data["checked"] != true || data["installed"] != "" {
		t.Errorf("data = %v, want a report only", data)
	}
	if r.hit("/country") != 1 {
		t.Errorf("region probed %d times, want exactly one", r.hit("/country"))
	}
	assetPath := "/eomecon/mink/releases/download/v9.9.9/" + releaseAsset()
	if r.hit(assetPath) != 0 {
		t.Errorf("--check fetched the asset %d times, want none", r.hit(assetPath))
	}
}

func TestUpdatePicksGiteeInChina(t *testing.T) {
	r := newSourceRelease(t, true, "CN", 0)
	bin := fakeBinary(t)

	app, out, errBuf := updateApp(t, "1.0.0", bin)
	app.HTTPClient = r.client(t)
	if code := app.Run([]string{"update"}); code != 0 {
		t.Fatalf("exit = %d\n%s%s", code, out.String(), errBuf.String())
	}
	data := envelope(t, out.String())["data"].(map[string]any)
	if data["source"] != "https://gitee.com/eomecon/mink" {
		t.Errorf("source = %v, want the Gitee root", data["source"])
	}
	if r.hit("/country") != 1 {
		t.Errorf("region probed %d times, want exactly one", r.hit("/country"))
	}
	if r.hit("/api/v5/repos/eomecon/mink/releases/latest") != 1 {
		t.Errorf("v5 API hit %d times, want once", r.hit("/api/v5/repos/eomecon/mink/releases/latest"))
	}
}

func TestUpdateFallsBackToGitHubWhenRegionIsUnknown(t *testing.T) {
	cases := []struct {
		name          string
		country       string
		countryStatus int
		probeFails    bool
	}{
		{name: "server error", countryStatus: http.StatusServiceUnavailable},
		{name: "empty body", country: "  \n"},
		{name: "unreachable", probeFails: true},
		{name: "outside China", country: "US"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newSourceRelease(t, false, c.country, c.countryStatus)
			bin := fakeBinary(t)

			app, out, errBuf := updateApp(t, "1.0.0", bin)
			if c.probeFails {
				target, err := url.Parse(r.server.URL)
				if err != nil {
					t.Fatalf("parse %s: %v", r.server.URL, err)
				}
				app.HTTPClient = &http.Client{Transport: probeFailingTransport{target: target}}
			} else {
				app.HTTPClient = r.client(t)
			}
			if code := app.Run([]string{"update"}); code != 0 {
				t.Fatalf("exit = %d\n%s%s", code, out.String(), errBuf.String())
			}
			data := envelope(t, out.String())["data"].(map[string]any)
			if data["source"] != "https://github.com/eomecon/mink" {
				t.Errorf("source = %v, want the GitHub root", data["source"])
			}
			if got, _ := os.ReadFile(bin); string(got) != releaseBinary("9.9.9") {
				t.Errorf("binary = %q, want the release", got)
			}
			if errBuf.Len() != 0 {
				t.Errorf("stderr = %q, want a silent fallback", errBuf.String())
			}
		})
	}
}
