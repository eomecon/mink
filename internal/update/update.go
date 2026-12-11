// Package update replaces the running mink binary with a released build.
//
// The package does no I/O of its own choosing: the HTTP client, the release
// root, the target version and the path to replace are all passed in by the
// caller, and nothing here reads environment variables or prints. That keeps
// the download/verify/replace sequence testable against an httptest server and
// leaves policy (flags, env fallbacks, the JSON envelope) in internal/cli.
//
// The release layout is the one scripts/install.sh already consumes, so the
// two never drift:
//
//	<base>/releases/latest                     redirects to .../releases/tag/v1.2.3
//	<base>/releases/download/v1.2.3/mink_1.2.3_linux_amd64.tar.gz
//	<base>/releases/download/v1.2.3/checksums.txt
//
// checksums.txt is authoritative: the asset is hashed while it streams to disk
// and is compared against the line naming that exact asset before anything is
// extracted. A missing line or a mismatch aborts with nothing written.
package update

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
)

// DefaultBaseURL is the release root, the same one install.sh uses.
const DefaultBaseURL = "https://github.com/eomecon/mink"

// binaryName is the only file inside a release tarball that gets installed.
const binaryName = "mink"

// ErrChecksum marks a release that does not vouch for its own artifact: either
// checksums.txt carries no line for the asset, or the hash does not match.
var ErrChecksum = errors.New("checksum verification failed")

// ErrUnsupportedPlatform marks a target we cannot replace in place, such as a
// running Windows executable, where the rename would fail with the file locked.
var ErrUnsupportedPlatform = errors.New("self-update is not supported on this platform")

// Options configures one run.
type Options struct {
	// Client performs the downloads. Empty means http.DefaultClient.
	Client *http.Client
	// BaseURL is the release root. Empty means DefaultBaseURL.
	BaseURL string
	// Version is the target version without the leading "v". Empty means the
	// latest release, which only works against a release root that serves
	// /releases/latest; a mirror must be paired with an explicit version.
	Version string
	// Platform selects the asset, formatted "<goos>_<goarch>". Empty means the
	// running binary's platform.
	Platform string
	// Check reports current, latest and the asset name without downloading or
	// writing anything.
	Check bool
	// NoBackup drops the copy of the replaced binary kept next to it.
	NoBackup bool
}

// Result is what the CLI reports. Installed and Backup stay empty when nothing
// was written.
type Result struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	Target    string `json:"target"`
	Asset     string `json:"asset"`
	Installed string `json:"installed"`
	Backup    string `json:"backup"`
	UpToDate  bool   `json:"up_to_date"`
	Checked   bool   `json:"checked"`
}

// Run replaces the binary at executable with the released build of the target
// version. current is the version the caller is running, used both to short
// circuit an up-to-date install and to name the backup.
func Run(ctx context.Context, opts Options, current, executable string) (Result, error) {
	base := strings.TrimRight(opts.BaseURL, "/")
	if base == "" {
		base = DefaultBaseURL
	}
	client := opts.Client
	if client == nil {
		client = http.DefaultClient
	}
	platform := opts.Platform
	if platform == "" {
		platform = runtime.GOOS + "_" + runtime.GOARCH
	}
	if runtime.GOOS == "windows" {
		return Result{}, ErrUnsupportedPlatform
	}

	target := strings.TrimPrefix(strings.TrimSpace(opts.Version), "v")
	var latest string
	if target == "" {
		resolved, err := latestTag(ctx, client, base)
		if err != nil {
			return Result{}, err
		}
		latest, target = resolved, resolved
	}

	res := Result{
		Current: current,
		Latest:  latest,
		Target:  target,
		Asset:   fmt.Sprintf("mink_%s_%s.tar.gz", target, platform),
		Checked: opts.Check,
	}
	if target == current {
		res.UpToDate = true
		return res, nil
	}
	if opts.Check {
		return res, nil
	}

	dir := filepath.Dir(executable)
	download, err := os.CreateTemp(dir, ".mink-download-*")
	if err != nil {
		return Result{}, fmt.Errorf("create download file in %s: %w", dir, err)
	}
	downloadPath := download.Name()
	defer os.Remove(downloadPath)

	want, err := fetchChecksum(ctx, client, base, target, res.Asset)
	if err != nil {
		return Result{}, err
	}
	got, err := downloadAsset(ctx, client, base, target, res.Asset, download)
	if err != nil {
		return Result{}, err
	}
	if got != want {
		return Result{}, fmt.Errorf("%w: asset %s hashes to %s, checksums.txt says %s",
			ErrChecksum, res.Asset, got, want)
	}

	stagedFile, err := os.CreateTemp(dir, ".mink-staged-*")
	if err != nil {
		return Result{}, fmt.Errorf("create staged binary in %s: %w", dir, err)
	}
	stagedPath := stagedFile.Name()
	defer os.Remove(stagedPath)

	if err := extractBinary(downloadPath, stagedFile); err != nil {
		stagedFile.Close()
		return Result{}, err
	}
	if err := stagedFile.Sync(); err != nil {
		stagedFile.Close()
		return Result{}, fmt.Errorf("flush staged binary: %w", err)
	}
	if err := stagedFile.Close(); err != nil {
		return Result{}, fmt.Errorf("close staged binary: %w", err)
	}
	if err := os.Chmod(stagedPath, 0o755); err != nil {
		return Result{}, fmt.Errorf("chmod staged binary: %w", err)
	}

	backup := ""
	if !opts.NoBackup && current != "" {
		backup = executable + ".bak-" + current
		if err := copyFile(executable, backup); err != nil {
			return Result{}, fmt.Errorf("back up %s: %w", executable, err)
		}
	}
	if err := os.Rename(stagedPath, executable); err != nil {
		return Result{}, fmt.Errorf("replace %s: %w", executable, err)
	}
	res.Installed = executable
	res.Backup = backup
	return res, nil
}

// latestTag follows the release root's /releases/latest redirect, the same
// trick install.sh uses, so a plain file mirror does not need an API.
func latestTag(ctx context.Context, client *http.Client, base string) (string, error) {
	noRedirect := *client
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}
	url := base + "/releases/latest"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	resp, err := noRedirect.Do(req)
	if err != nil {
		return "", fmt.Errorf("resolve latest release from %s: %w", url, err)
	}
	defer resp.Body.Close()
	io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
	if resp.StatusCode < 300 || resp.StatusCode >= 400 {
		return "", fmt.Errorf("resolve latest release from %s: status %d (a mirror needs an explicit version)",
			url, resp.StatusCode)
	}
	loc := resp.Header.Get("Location")
	tag := ""
	if i := strings.LastIndex(loc, "/tag/"); i >= 0 {
		tag = strings.TrimSpace(loc[i+len("/tag/"):])
	}
	tag = strings.TrimPrefix(tag, "v")
	if tag == "" {
		return "", fmt.Errorf("resolve latest release from %s: no tag in redirect %q", url, loc)
	}
	return tag, nil
}

// fetchChecksum reads checksums.txt and returns the hash recorded for asset.
func fetchChecksum(ctx context.Context, client *http.Client, base, version, asset string) (string, error) {
	url := fmt.Sprintf("%s/releases/download/v%s/checksums.txt", base, version)
	body, err := get(ctx, client, url)
	if err != nil {
		return "", err
	}
	defer body.Close()
	text, err := io.ReadAll(io.LimitReader(body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("read %s: %w", url, err)
	}
	for _, line := range strings.Split(string(text), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		if path.Clean(fields[1]) != asset {
			continue
		}
		sum := strings.ToLower(fields[0])
		if len(sum) != sha256.Size*2 {
			return "", fmt.Errorf("%w: %s records a %d-character hash for %s, want %d hex characters",
				ErrChecksum, url, len(sum), asset, sha256.Size*2)
		}
		return sum, nil
	}
	return "", fmt.Errorf("%w: %s has no line for %s", ErrChecksum, url, asset)
}

// downloadAsset streams the asset into w and returns its sha256.
func downloadAsset(ctx context.Context, client *http.Client, base, version, asset string, w io.Writer) (string, error) {
	url := fmt.Sprintf("%s/releases/download/v%s/%s", base, version, asset)
	body, err := get(ctx, client, url)
	if err != nil {
		return "", err
	}
	defer body.Close()
	hash := sha256.New()
	if _, err := io.Copy(io.MultiWriter(w, hash), body); err != nil {
		return "", fmt.Errorf("download %s: %w", url, err)
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// get performs one request and turns a non-2xx status into an error.
func get(ctx context.Context, client *http.Client, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("get %s: %w", url, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, fmt.Errorf("get %s: status %d", url, resp.StatusCode)
	}
	return resp.Body, nil
}

// extractBinary pulls the single mink binary out of the release tarball.
func extractBinary(tarball string, out io.Writer) error {
	file, err := os.Open(tarball)
	if err != nil {
		return fmt.Errorf("open %s: %w", tarball, err)
	}
	defer file.Close()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return fmt.Errorf("read %s as gzip: %w", tarball, err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("%s carries no %s entry", tarball, binaryName)
		}
		if err != nil {
			return fmt.Errorf("read %s as tar: %w", tarball, err)
		}
		if header.Typeflag != tar.TypeReg || path.Base(header.Name) != binaryName {
			continue
		}
		if _, err := io.Copy(out, tr); err != nil {
			return fmt.Errorf("extract %s from %s: %w", header.Name, tarball, err)
		}
		return nil
	}
}

// copyFile copies src over dst with src's permission bits.
func copyFile(src, dst string) error {
	body, err := os.Open(src)
	if err != nil {
		return err
	}
	defer body.Close()
	info, err := body.Stat()
	if err != nil {
		return err
	}
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, body); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}
