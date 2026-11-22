package cli

import (
	"fmt"
	"runtime"

	"github.com/spf13/cobra"
)

var (
	Version   = "v0.1.0"
	Commit    = "none"
	BuildDate = "unknown"
)

func VersionString() string {
	if Commit != "" && Commit != "none" {
		if BuildDate != "" && BuildDate != "unknown" {
			return fmt.Sprintf("%s (%s, built %s, %s/%s)", Version, Commit, BuildDate, runtime.GOOS, runtime.GOARCH)
		}
		return fmt.Sprintf("%s (%s, %s/%s)", Version, Commit, runtime.GOOS, runtime.GOARCH)
	}
	return fmt.Sprintf("%s (%s/%s)", Version, runtime.GOOS, runtime.GOARCH)
}

func newVersionCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print the voyager version information",
		RunE: func(cmd *cobra.Command, _ []string) error {
			info := map[string]string{
				"version":    Version,
				"commit":     Commit,
				"build_date": BuildDate,
				"go_version": runtime.Version(),
				"platform":   fmt.Sprintf("%s/%s", runtime.GOOS, runtime.GOARCH),
			}
			if asJSON {
				return printJSON(cmd, info)
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "%s %s\n", brand("voyager"), hi(Version))
			fmt.Fprintf(out, "%s %s\n", muted("commit    "), Commit)
			fmt.Fprintf(out, "%s %s\n", muted("built     "), BuildDate)
			fmt.Fprintf(out, "%s %s\n", muted("go        "), runtime.Version())
			fmt.Fprintf(out, "%s %s/%s\n", muted("platform  "), runtime.GOOS, runtime.GOARCH)
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "output as JSON")
	return cmd
}
