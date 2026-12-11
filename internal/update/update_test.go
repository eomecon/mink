package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

const (
	testVersion  = "9.9.9"
	testPlatform = "linux_amd64"
	testAsset    = "mink_9.9.9_linux_amd64.tar.gz"
)

// release is a fake release root: one redirect for "latest", one checksums.txt
// and one tarball. served counts what was fetched so a test can prove a path
// was never taken.
type release struct {
	server *httptest.Server
	served map[string]int
	checks string
	asset  []byte
	latest int
	broken map[string]int
}

func newRelease(t *testing.T, asset []byte, checks string) *release {
	t.Helper()
	r := &release{served: map[string]int{}, broken: map[string]int{}, asset: asset, checks: checks}
	mux := http.NewServeMux()
	mux.HandleFunc("/releases/latest", func(w http.ResponseWriter, req *http.Request) {
		if r.latest != 0 {
			w.WriteHeader(r.latest)
			return
		}
		http.Redirect(w, req, "/releases/tag/v"+testVersion, http.StatusFound)
	})
	mux.HandleFunc("/releases/download/v"+testVersion+"/checksums.txt", func(w http.ResponseWriter, _ *http.Request) {
		r.served["checksums"]++
		if code := r.broken["checksums"]; code != 0 {
			w.WriteHeader(code)
			return
		}
		fmt.Fprint(w, r.checks)
	})
	mux.HandleFunc("/releases/download/v"+testVersion+"/"+testAsset, func(w http.ResponseWriter, _ *http.Request) {
		r.served["asset"]++
		if code := r.broken["asset"]; code != 0 {
			w.WriteHeader(code)
			return
		}
		w.Write(r.asset)
	})
	r.server = httptest.NewServer(mux)
	t.Cleanup(r.server.Close)
	return r
}

func (r *release) options(version string) Options {
	return Options{BaseURL: r.server.URL, Platform: testPlatform, Version: version}
}

// tarball builds a release archive holding one binary with the given content.
func tarball(t *testing.T, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	body := []byte(content)
	if err := tw.WriteHeader(&tar.Header{
		Name: "mink_" + testVersion + "_" + testPlatform + "/" + binaryName,
		Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg,
	}); err != nil {
		t.Fatalf("write tar header: %v", err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatalf("write tar body: %v", err)
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

// checksums renders a checksums.txt naming asset with the hash of body.
func checksums(t *testing.T, asset string, body []byte) string {
	t.Helper()
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]) + "  " + asset + "\n"
}

// fakeBinary writes a stand-in for the installed mink and returns its path.
func fakeBinary(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "mink")
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatalf("write fake binary: %v", err)
	}
	return path
}

func TestRunReplacesBinary(t *testing.T) {
	asset := tarball(t, "new-binary")
	r := newRelease(t, asset, checksums(t, testAsset, asset))
	path := fakeBinary(t, "old-binary")

	res, err := Run(context.Background(), r.options(""), "1.0.0", path)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.UpToDate || res.Checked {
		t.Errorf("flags = up_to_date %v checked %v, want both false", res.UpToDate, res.Checked)
	}
	if res.Target != testVersion || res.Asset != testAsset || res.Installed != path {
		t.Errorf("result = %+v", res)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read installed binary: %v", err)
	}
	if string(got) != "new-binary" {
		t.Errorf("installed = %q, want %q", got, "new-binary")
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat installed: %v", err)
	}
	if info.Mode().Perm() != 0o755 {
		t.Errorf("installed mode = %v, want -rwxr-xr-x", info.Mode().Perm())
	}
	if res.Backup != path+".bak-1.0.0" {
		t.Errorf("backup = %q, want %q", res.Backup, path+".bak-1.0.0")
	}
	old, err := os.ReadFile(res.Backup)
	if err != nil {
		t.Fatalf("read backup: %v", err)
	}
	if string(old) != "old-binary" {
		t.Errorf("backup = %q, want the previous binary", old)
	}
	if leftovers := stagingLeftovers(t, filepath.Dir(path)); len(leftovers) > 0 {
		t.Errorf("staging files left behind: %v", leftovers)
	}
}

func TestRunNoBackupDropsTheCopy(t *testing.T) {
	asset := tarball(t, "new-binary")
	r := newRelease(t, asset, checksums(t, testAsset, asset))
	path := fakeBinary(t, "old-binary")

	opts := r.options("")
	opts.NoBackup = true
	res, err := Run(context.Background(), opts, "1.0.0", path)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Backup != "" {
		t.Errorf("backup = %q, want none", res.Backup)
	}
	if _, err := os.Stat(path + ".bak-1.0.0"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("backup file exists despite --no-backup: %v", err)
	}
}

func TestRunRejectsChecksumMismatch(t *testing.T) {
	asset := tarball(t, "new-binary")
	r := newRelease(t, asset, checksums(t, testAsset, []byte("something else")))
	path := fakeBinary(t, "old-binary")

	_, err := Run(context.Background(), r.options(""), "1.0.0", path)
	if !errors.Is(err, ErrChecksum) {
		t.Fatalf("err = %v, want ErrChecksum", err)
	}
	assertUntouched(t, path, "old-binary")
}

func TestRunRejectsMissingChecksumLine(t *testing.T) {
	asset := tarball(t, "new-binary")
	r := newRelease(t, asset, "0000000000000000000000000000000000000000000000000000000000000000  mink_other_platform.tar.gz\n")
	path := fakeBinary(t, "old-binary")

	_, err := Run(context.Background(), r.options(""), "1.0.0", path)
	if !errors.Is(err, ErrChecksum) {
		t.Fatalf("err = %v, want ErrChecksum", err)
	}
	assertUntouched(t, path, "old-binary")
}

func TestRunUpToDateWritesNothing(t *testing.T) {
	asset := tarball(t, "new-binary")
	r := newRelease(t, asset, checksums(t, testAsset, asset))
	path := fakeBinary(t, "old-binary")

	res, err := Run(context.Background(), r.options(""), testVersion, path)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !res.UpToDate {
		t.Errorf("up_to_date = false, want true")
	}
	if r.served["asset"] != 0 || r.served["checksums"] != 0 {
		t.Errorf("downloaded anyway: %v", r.served)
	}
	assertUntouched(t, path, "old-binary")
}

func TestRunCheckWritesNothing(t *testing.T) {
	asset := tarball(t, "new-binary")
	r := newRelease(t, asset, checksums(t, testAsset, asset))
	path := fakeBinary(t, "old-binary")
	r.broken["asset"] = http.StatusInternalServerError

	opts := r.options("")
	opts.Check = true
	res, err := Run(context.Background(), opts, "1.0.0", path)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !res.Checked || res.Installed != "" || res.Backup != "" {
		t.Errorf("result = %+v, want a report only", res)
	}
	if r.served["asset"] != 0 || r.served["checksums"] != 0 {
		t.Errorf("--check fetched the release anyway: %v", r.served)
	}
	assertUntouched(t, path, "old-binary")
}

func TestRunReportsServerFailures(t *testing.T) {
	asset := tarball(t, "new-binary")
	r := newRelease(t, asset, checksums(t, testAsset, asset))
	r.broken["checksums"] = http.StatusBadGateway
	path := fakeBinary(t, "old-binary")

	_, err := Run(context.Background(), r.options(""), "1.0.0", path)
	if err == nil {
		t.Fatal("err = nil, want the 502 to surface")
	}
	if errors.Is(err, ErrChecksum) {
		t.Errorf("a transport failure must not be reported as a checksum problem: %v", err)
	}
	assertUntouched(t, path, "old-binary")
}

func TestRunUsesExplicitVersion(t *testing.T) {
	asset := tarball(t, "new-binary")
	r := newRelease(t, asset, checksums(t, testAsset, asset))
	r.latest = http.StatusNotFound // a mirror has no "latest" redirect
	path := fakeBinary(t, "old-binary")

	res, err := Run(context.Background(), r.options("v"+testVersion), "1.0.0", path)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if res.Latest != "" {
		t.Errorf("latest = %q, want empty when the version was given", res.Latest)
	}
	if got, _ := os.ReadFile(path); string(got) != "new-binary" {
		t.Errorf("installed = %q, want the explicit version", got)
	}
}

func TestRunRejectsMirrorWithoutVersion(t *testing.T) {
	asset := tarball(t, "new-binary")
	r := newRelease(t, asset, checksums(t, testAsset, asset))
	r.latest = http.StatusNotFound
	path := fakeBinary(t, "old-binary")

	_, err := Run(context.Background(), r.options(""), "1.0.0", path)
	if err == nil {
		t.Fatal("err = nil, want the missing latest redirect to surface")
	}
	assertUntouched(t, path, "old-binary")
}

func TestRunRejectsBrokenArchive(t *testing.T) {
	asset := []byte("this is not gzip")
	r := newRelease(t, asset, checksums(t, testAsset, asset))
	path := fakeBinary(t, "old-binary")

	_, err := Run(context.Background(), r.options(""), "1.0.0", path)
	if err == nil {
		t.Fatal("err = nil, want the unreadable archive to surface")
	}
	assertUntouched(t, path, "old-binary")
}

// assertUntouched proves a failed run left the installed binary as it was.
func assertUntouched(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	if string(got) != want {
		t.Errorf("installed = %q, want it untouched at %q", got, want)
	}
	if leftovers := stagingLeftovers(t, filepath.Dir(path)); len(leftovers) > 0 {
		t.Errorf("staging files left behind: %v", leftovers)
	}
}

// stagingLeftovers lists the temporary files a run may create next to the
// binary; a finished run, successful or not, must leave none of them.
func stagingLeftovers(t *testing.T, dir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, ".mink-*"))
	if err != nil {
		t.Fatalf("glob staging files: %v", err)
	}
	return matches
}
