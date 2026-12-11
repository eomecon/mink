package cli

import (
	"os"

	"github.com/eomecon/mink/internal/output"
	"github.com/eomecon/mink/internal/update"

	"github.com/spf13/cobra"
)

// updateCmd replaces the running binary with a released build. Policy lives
// here — flags, the environment fallbacks install.sh also honours, and the
// envelope — while internal/update does the download, verify and replace.
func (a *App) updateCmd() *cobra.Command {
	var (
		check    bool
		noBackup bool
		version  string
		baseURL  string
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

The previous binary is kept as "<name>.bak-<old version>" unless --no-backup is
given.`,
		Example: `  mink update
  mink update --check
  mink update --version 0.1.1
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
			executable := a.ExecutablePath
			if executable == "" {
				found, err := os.Executable()
				if err != nil {
					return a.fail(output.CodeUpdate, "locate this binary: "+err.Error())
				}
				executable = found
			}
			res, err := update.Run(a.ctx(), update.Options{
				BaseURL:  baseURL,
				Version:  version,
				Check:    check,
				NoBackup: noBackup,
			}, a.Version, executable)
			if err != nil {
				return a.fail(output.CodeUpdate, err.Error())
			}
			return a.emit(output.Success(res))
		},
	}
	cmd.Flags().BoolVar(&check, "check", false, "report current and latest without installing")
	cmd.Flags().BoolVar(&noBackup, "no-backup", false, "do not keep the replaced binary as <name>.bak-<version>")
	cmd.Flags().StringVar(&version, "version", "", "release to install, e.g. 0.1.1 (default: the latest release)")
	cmd.Flags().StringVar(&baseURL, "base-url", "", "release root (default: "+update.DefaultBaseURL+")")
	return cmd
}
