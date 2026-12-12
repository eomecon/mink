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
//
// Two guards keep a broken mirror from filling the install directory: the
// download is capped at maxAssetBytes and any single archive entry at
// maxBinaryBytes. And because the executable may be a symlink into another
// directory (a Homebrew shim, a ~/.local/bin link), the replacement targets
// the link's real file so the link itself survives.
package update

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// DefaultBaseURL is the release root, the same one install.sh uses.
const DefaultBaseURL = "https://github.com/eomecon/mink"

// binaryName is the only file inside a release tarball that gets installed.
const binaryName = "mink"

// maxAssetBytes caps the release tarball as it streams to disk.
const maxAssetBytes = 64 << 20

// maxBinaryBytes caps the binary pulled out of the tarball. It is larger than
// the asset limit because the archive is compressed; a legitimate build is a
// fraction of either bound.
const maxBinaryBytes = 128 << 20

// verifyTimeout bounds the version probe of the staged binary so a stuck
// download cannot hang the update forever.
const verifyTimeout = 30 * time.Second

// ErrChecksum marks a release that does not vouch for its own artifact: either
// checksums.txt carries no line for the asset, or the hash does not match.
var ErrChecksum = errors.New("checksum verification failed")

// ErrDowngrade marks a target older than the running binary. Installing it
// needs an explicit opt-in, so a typo in --version cannot roll a working
// install back.
var ErrDowngrade = errors.New("refusing to downgrade")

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
	// /releases/latest or the Gitee-style v5 API; a plain mirror must be
	// paired with an explicit version.
	Version string
	// Platform selects the asset, formatted "<goos>_<goarch>". Empty means the
	// running binary's platform.
	Platform string
	// Check reports current, latest and the asset name without downloading or
	// writing anything.
	Check bool
	// AllowDowngrade installs a target older than the running version.
	// Without it such a target is refused, so a mistyped --version cannot
	// roll back a working install.
	AllowDowngrade bool
	// NoBackup drops the copy of the replaced binary kept next to it.
	NoBackup bool
}

// Result is what the CLI reports. Installed and Backup stay empty when nothing
// was written.
//
// Installed is the real file that was replaced; Path is the argument the
// caller passed and is set only when it was a symlink to that file, so an
// agent can tell which of the two it should keep pointing at.
type Result struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	Target    string `json:"target"`
	Asset     string `json:"asset"`
	Installed string `json:"installed"`
	Path      string `json:"path,omitempty"`
	Backup    string `json:"backup"`
	UpToDate  bool   `json:"up_to_date"`
	Downgrade bool   `json:"downgrade"`
	Checked   bool   `json:"checked"`
	// Source is the release root this run actually used, after --repo or the
	// region probe picked one. It names the host the build came from, which
	// the other fields do not: the asset name is the same on every mirror.
	Source string `json:"source"`
}

// Run replaces the binary at executable with the released build of the target
// version. current is the version the caller is running, used both to short
// circuit an up-to-date install and to name the backup.
//
// A target older than current is refused unless opts.AllowDowngrade is set;
// without an explicit version the latest release is compared the same way and
// current >= latest reports UpToDate without touching the network twice.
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
	explicit := target != ""
	var latest string
	if target == "" {
		resolved, err := latestTag(ctx, client, base)
		if err != nil {
			return Result{}, err
		}
		latest, target = resolved, resolved
	} else {
		// The caller asked for a specific version; reporting it as latest
		// keeps the field honest instead of leaving an empty string that
		// reads like "no release found".
		latest = target
	}

	res := Result{
		Current: current,
		Latest:  latest,
		Target:  target,
		Asset:   fmt.Sprintf("mink_%s_%s.tar.gz", target, platform),
		Checked: opts.Check,
		Source:  base,
	}
	if cmp, ok := compareVersions(current, target); ok {
		switch {
		case cmp == 0:
			res.UpToDate = true
			return res, nil
		case cmp > 0 && !explicit:
			// The running build is ahead of the newest release. There is
			// nothing to install, and an implicit "latest" must never
			// downgrade.
			res.UpToDate = true
			return res, nil
		case cmp > 0:
			if !opts.AllowDowngrade {
				return Result{}, fmt.Errorf("%w from %s to %s; pass --allow-downgrade",
					ErrDowngrade, current, target)
			}
			res.Downgrade = true
		}
	} else if target == current {
		// A development build may carry a version that does not parse; exact
		// equality is still meaningful, ordering is not.
		res.UpToDate = true
		return res, nil
	}
	if opts.Check {
		return res, nil
	}

	// A Homebrew shim or a ~/.local/bin entry is a symlink; replacing the link
	// with rename would break it. Resolve once and do every write against the
	// real file, reporting both paths so the caller knows what happened. Only
	// a symlink at the path itself is resolved: on macOS /var is a symlink to
	// /private/var, and rewriting every path for that would be noise.
	real := executable
	if info, err := os.Lstat(executable); err == nil && info.Mode()&os.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(executable)
		if err != nil {
			return Result{}, fmt.Errorf("resolve %s: %w", executable, err)
		}
		real = resolved
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Result{}, fmt.Errorf("resolve %s: %w", executable, err)
	}

	dir := filepath.Dir(real)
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
		download.Close()
		return Result{}, err
	}
	if err := download.Close(); err != nil {
		return Result{}, fmt.Errorf("close download file: %w", err)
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
	// Run the staged build before it lands: a package whose own version does
	// not match the release is a broken or mislabeled artifact, and keeping it
	// out means no backup gets written for a binary that never worked.
	if err := verifyStagedVersion(ctx, stagedPath, target); err != nil {
		return Result{}, err
	}

	backup := ""
	if !opts.NoBackup && current != "" {
		backup = real + ".bak-" + current
		if err := copyFile(real, backup); err != nil {
			return Result{}, fmt.Errorf("back up %s: %w", real, err)
		}
	}
	if err := os.Rename(stagedPath, real); err != nil {
		return Result{}, fmt.Errorf("replace %s: %w", real, err)
	}
	res.Installed = real
	if real != executable {
		res.Path = executable
	}
	res.Backup = backup
	return res, nil
}

// latestTag names the newest release of base. Gitee and GitCode publish it in
// their v5 API; every other host, including a custom mirror, is asked for
// /releases/latest and the redirect carries the tag, the same trick install.sh
// uses for GitHub.
func latestTag(ctx context.Context, client *http.Client, base string) (string, error) {
	if api, ok := latestAPI(base); ok {
		return latestFromAPI(ctx, client, api)
	}
	return latestFromRedirect(ctx, client, base)
}

// latestFromRedirect follows the release root's /releases/latest redirect, so a
// plain file mirror does not need an API.
func latestFromRedirect(ctx context.Context, client *http.Client, base string) (string, error) {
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

// downloadAsset streams the asset into w and returns its sha256. The copy stops
// at maxAssetBytes; a mirror that keeps going is aborted and the caller's defer
// removes the partial file.
func downloadAsset(ctx context.Context, client *http.Client, base, version, asset string, w io.Writer) (string, error) {
	url := fmt.Sprintf("%s/releases/download/v%s/%s", base, version, asset)
	body, err := get(ctx, client, url)
	if err != nil {
		return "", err
	}
	defer body.Close()
	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(w, hash), io.LimitReader(body, maxAssetBytes+1))
	if err != nil {
		return "", fmt.Errorf("download %s: %w", url, err)
	}
	if written > maxAssetBytes {
		return "", fmt.Errorf("asset %s exceeds the %d-byte download limit (read %d bytes)",
			asset, int64(maxAssetBytes), written)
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

// extractBinary pulls the single mink binary out of the release tarball. The
// entry is bounded twice: a header that already declares more than
// maxBinaryBytes aborts before anything is written, and the copy itself stops
// at the same bound so a lying header cannot grow the staged file either.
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
		if header.Size > maxBinaryBytes {
			return fmt.Errorf("entry %s declares %d bytes, over the %d-byte binary limit",
				header.Name, header.Size, int64(maxBinaryBytes))
		}
		written, err := io.Copy(out, io.LimitReader(tr, maxBinaryBytes+1))
		if err != nil {
			return fmt.Errorf("extract %s from %s: %w", header.Name, tarball, err)
		}
		if written > maxBinaryBytes {
			return fmt.Errorf("entry %s exceeds the %d-byte binary limit (read %d bytes)",
				header.Name, int64(maxBinaryBytes), written)
		}
		return nil
	}
}

// verifyStagedVersion runs the downloaded build's own "version" command and
// compares what it reports with the release it claims to be. A package that
// cannot run or names a different version is refused before the backup and
// rename steps, so a bad release never replaces a working binary.
func verifyStagedVersion(ctx context.Context, staged, want string) error {
	ctx, cancel := context.WithTimeout(ctx, verifyTimeout)
	defer cancel()
	output, err := exec.CommandContext(ctx, staged, "version").Output()
	if err != nil {
		return fmt.Errorf("run staged binary %s: %w", staged, err)
	}
	var probe struct {
		Success bool `json:"success"`
		Data    struct {
			Version string `json:"version"`
		} `json:"data"`
	}
	if err := json.Unmarshal(output, &probe); err != nil {
		return fmt.Errorf("read staged binary's version from %s: %w", staged, err)
	}
	if !probe.Success || probe.Data.Version != want {
		return fmt.Errorf("staged binary reports version %q, want %s; refusing to install",
			probe.Data.Version, want)
	}
	return nil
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
