package cli

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/eomecon/mink/internal/output"
	"github.com/eomecon/mink/internal/update"

	"github.com/spf13/cobra"
)

// updateCmd replaces the running binary with a released build. Policy lives
// here — flags, the environment fallbacks install.sh also honours, and the
// envelope — while internal/update does the download, verify and replace.
func (a *App) updateCmd() *cobra.Command {
	var (
		check          bool
		noBackup       bool
		allowDowngrade bool
		version        string
		baseURL        string
		repo           string
	)
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Replace this mink binary with a released build",
		Long: `Download a release of mink, verify it against the release's checksums.txt and
replace this binary with it.

--repo picks the release host: github (https://github.com/eomecon/mink), gitee
(https://gitee.com/eomecon/mink) or gitcode (https://gitcode.com/eomecon/mink),
the same three scripts/install.sh installs from. Without --repo the host is
picked like the script picks it: one request to https://ipinfo.io/country
(3-second timeout) answers CN → Gitee, anything else → GitHub, and any failure
of that request silently falls back to GitHub. The choice is reported as
"source" in the result.

--base-url (or MINK_BASE_URL) points at any other release root and outranks
--repo; naming a root and a repo in one run is refused rather than silently
resolved to one of them. The release layout is the one install.sh consumes, so a
mirror works here too, but give the version explicitly because a plain mirror
has neither a "latest" redirect nor the Gitee v5 API.

The target is compared with the running version: a latest release that is not
newer reports up_to_date and downloads nothing, and a --version older than this
binary is refused unless --allow-downgrade is given. Downloads are capped at
64 MiB and the extracted binary at 128 MiB. A symlinked binary is replaced
through the link, so the link itself survives.

The previous binary is kept as "<name>.bak-<old version>" unless --no-backup is
given; these accumulate and are not pruned automatically.

checksums.txt only proves the asset arrived intact; it shares an origin with the
asset and cannot defend against a compromised release host. A plain-http source
is therefore called out on stderr.`,
		Example: `  mink update
  mink update --check
  mink update --repo gitee
  mink update --check --repo gitcode
  mink update --version 0.1.1
  mink update --version 0.0.9 --allow-downgrade
  MINK_BASE_URL=https://mirror.example.com/mink mink update --version 0.1.1`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if version == "" {
				if v, ok := a.lookupEnv("MINK_VERSION"); ok {
					version = v
				}
			}
			source, err := a.releaseBase(baseURL, repo)
			if err != nil {
				return a.fail(output.CodeInvalidArgument, err.Error())
			}
			warnInsecureBaseURL(a.Stderr, source)
			executable := a.ExecutablePath
			if executable == "" {
				found, err := os.Executable()
				if err != nil {
					return a.fail(output.CodeUpdate, "locate this binary: "+err.Error())
				}
				executable = found
			}
			res, err := update.Run(a.ctx(), update.Options{
				Client:         a.httpClient(),
				BaseURL:        source,
				Version:        version,
				Check:          check,
				AllowDowngrade: allowDowngrade,
				NoBackup:       noBackup,
			}, a.Version, executable)
			if err != nil {
				return a.fail(output.CodeUpdate, err.Error())
			}
			return a.emit(output.Success(res))
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "report current and latest without installing")
	cmd.Flags().BoolVar(&noBackup, "no-backup", false, "do not keep the replaced binary as <name>.bak-<version>")
	cmd.Flags().BoolVar(&allowDowngrade, "allow-downgrade", false, "install a version older than this binary")
	cmd.Flags().StringVar(&version, "version", "", "release to install, e.g. 0.1.1 (default: the latest release)")
	cmd.Flags().StringVar(&baseURL, "base-url", "", "release root, outranks --repo (default: picked from the egress region)")
	cmd.Flags().StringVar(&repo, "repo", "", "release source: github, gitee or gitcode (default: picked from the egress region)")
	return cmd
}

// releaseBase decides which release root this run reads from. An explicit root
// wins over --repo, which wins over the region probe; naming a root and a repo
// together is refused, because they spell different hosts and either pick would
// silently ignore what the caller wrote.
//
// The probe is best effort. A machine whose egress cannot reach ipinfo.io — a
// blocked host, a proxy, a slow network — is ordinary, and failing an upgrade
// over it would be worse than downloading from GitHub, which is where this
// command pointed before --repo existed. So every probe error means GitHub and
// is never reported as an update failure.
func (a *App) releaseBase(flagBase, repo string) (string, error) {
	base := strings.TrimSpace(flagBase)
	fromEnv := false
	if base == "" {
		if v, ok := a.lookupEnv("MINK_BASE_URL"); ok && strings.TrimSpace(v) != "" {
			base, fromEnv = strings.TrimSpace(v), true
		}
	}
	if base != "" && repo != "" {
		name := "--base-url"
		if fromEnv {
			name = "MINK_BASE_URL"
		}
		return "", fmt.Errorf("%s and --repo both name a release source; keep one", name)
	}
	if repo != "" {
		resolved, ok := update.BaseURLForRepo(repo)
		if !ok {
			return "", fmt.Errorf("--repo must be one of: %s", strings.Join(update.Repos(), ", "))
		}
		return resolved, nil
	}
	if base != "" {
		return base, nil
	}
	if region, err := update.DetectRegion(a.ctx(), a.httpClient()); err == nil && region == update.RegionChina {
		gitee, _ := update.BaseURLForRepo(update.RepoGitee)
		return gitee, nil
	}
	return update.DefaultBaseURL, nil
}

// httpClient is the client update traffic uses: the region probe and every
// download go through the same one, so a test can answer both from a fake
// release server.
func (a *App) httpClient() *http.Client {
	if a.HTTPClient != nil {
		return a.HTTPClient
	}
	return http.DefaultClient
}

// warnInsecureBaseURL writes one line to stderr when the release root is plain
// http outside the loopback interface. checksums.txt and the asset come from
// that same origin, so anyone on the path can replace both consistently;
// saying so is the only defence the client has. stdout stays a single JSON
// object because this never touches it.
func warnInsecureBaseURL(w io.Writer, base string) {
	if w == nil {
		return
	}
	u, err := url.Parse(base)
	if err != nil || !strings.EqualFold(u.Scheme, "http") {
		return
	}
	host := strings.ToLower(u.Hostname())
	if host == "localhost" || host == "127.0.0.1" || host == "::1" || strings.HasSuffix(host, ".localhost") {
		return
	}
	fmt.Fprintf(w, "mink update: warning: release source %s uses plain http; checksums.txt and the asset share that origin and can be replaced together\n", base)
}
