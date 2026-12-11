package cli

import (
	"fmt"
	"io"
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
	)
	cmd := &cobra.Command{
		Use:   "update",
		Short: "Replace this mink binary with a released build",
		Long: `Download a release of mink, verify it against the release's checksums.txt and
replace this binary with it.

The release layout is the one scripts/install.sh consumes, so a mirror works
here too: point MINK_BASE_URL (or --base-url) at a root serving
"releases/download/v<version>/mink_<version>_<os>_<arch>.tar.gz" and
"releases/download/v<version>/checksums.txt", and give the version explicitly
because a mirror has no "latest" redirect.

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
			if baseURL == "" {
				if v, ok := a.lookupEnv("MINK_BASE_URL"); ok {
					baseURL = v
				}
			}
			if baseURL == "" {
				baseURL = update.DefaultBaseURL
			}
			warnInsecureBaseURL(a.Stderr, baseURL)
			executable := a.ExecutablePath
			if executable == "" {
				found, err := os.Executable()
				if err != nil {
					return a.fail(output.CodeUpdate, "locate this binary: "+err.Error())
				}
				executable = found
			}
			res, err := update.Run(a.ctx(), update.Options{
				BaseURL:        baseURL,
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
	cmd.Flags().StringVar(&baseURL, "base-url", "", "release root (default: "+update.DefaultBaseURL+")")
	return cmd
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
