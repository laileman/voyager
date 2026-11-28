package cli

import (
	"fmt"

	"github.com/spf13/cobra"

	"voyager/pkg/kernel"
)

func newKernelCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "kernel",
		Short: "List and pull public ARM64 / AMD64 Linux kernels for custom VM boot",
		Long: `Manage public ARM64 and AMD64 Linux kernels.

Use 'voyager kernel list [--arch arm64|amd64]' to browse remote public kernels,
and 'voyager kernel pull <alias|url> [--arch arm64|amd64]' to download and unpack
a kernel (and companion initrd) into ~/.voyager/cache/kernels/.`,
	}
	cmd.AddCommand(newKernelListCmd(), newKernelPullCmd())
	return cmd
}

func newKernelListCmd() *cobra.Command {
	var asJSON bool
	var showURL bool
	var archFilter string
	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List public ARM64 and AMD64 Linux kernels available for direct download",
		RunE: func(cmd *cobra.Command, _ []string) error {
			entries := kernel.ListEntries(archFilter)
			if asJSON {
				type row struct {
					kernel.Entry
					Cached     bool   `json:"cached"`
					KernelPath string `json:"kernel_path,omitempty"`
					InitrdPath string `json:"initrd_path,omitempty"`
				}
				rows := make([]row, 0, len(entries))
				for _, e := range entries {
					lp, cached := kernel.IsCached(e.Alias, e.Arch)
					r := row{Entry: e, Cached: cached}
					if cached {
						r.KernelPath = lp.KernelPath
						r.InitrdPath = lp.InitrdPath
					}
					rows = append(rows, r)
				}
				return printJSON(cmd, rows)
			}

			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "%s %s %s %s %s %s\n",
				header("KERNEL", 18),
				header("ARCH", 8),
				header("VERSION", 16),
				header("DISTRO", 14),
				header("STATUS", 12),
				header("DESCRIPTION", 0))
			for _, e := range entries {
				status := "remote"
				statusCol := colGray
				if _, cached := kernel.IsCached(e.Alias, e.Arch); cached {
					status = "cached"
					statusCol = colGreen
				}
				fmt.Fprintf(out, "%s %-8s %-16s %-14s %s %s\n",
					pad(e.Alias, 18, ansiBold),
					e.Arch,
					e.Version,
					e.Distro,
					pad(status, 12, statusCol),
					e.Description)
				if showURL {
					fmt.Fprintf(out, "  %s %s\n", muted("kernel:"), accent(e.KernelURL))
					if e.InitrdURL != "" {
						fmt.Fprintf(out, "  %s %s\n", muted("initrd:"), accent(e.InitrdURL))
					}
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&archFilter, "arch", "", "filter by architecture (arm64, amd64, or all)")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output as JSON")
	cmd.Flags().BoolVar(&showURL, "url", false, "display full remote kernel and initrd URLs")
	return cmd
}

func newKernelPullCmd() *cobra.Command {
	var initrdURL string
	var arch string
	cmd := &cobra.Command{
		Use:   "pull <alias|url>",
		Short: "Download and unpack a remote ARM64 or AMD64 kernel to local cache",
		Example: `  voyager kernel pull ubuntu:6.8 --arch arm64
  voyager kernel pull ubuntu:6.8 --arch amd64
  voyager kernel pull ubuntu:6.8/amd64
  voyager kernel pull https://cloud-images.ubuntu.com/noble/current/unpacked/noble-server-cloudimg-arm64-vmlinuz-generic`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ref := args[0]
			out := cmd.OutOrStdout()
			p := newProgress(out, "pulling kernel "+hi(ref))
			p.Start()
			lp, err := kernel.Pull(ref, initrdURL, func(stage string, done, total int64) {
				p.Set(stage, fraction(done, total), bytesDetail(done, total))
			}, arch)
			if err != nil {
				p.Fail("kernel pull failed")
				return err
			}
			p.Done(fmt.Sprintf("kernel %s (%s) ready", lp.Alias, lp.Arch))
			fmt.Fprintf(out, "  %s %s\n", muted("arch  "), accent(lp.Arch))
			fmt.Fprintf(out, "  %s %s\n", muted("kernel"), accent(lp.KernelPath))
			if lp.InitrdPath != "" {
				fmt.Fprintf(out, "  %s %s\n", muted("initrd"), accent(lp.InitrdPath))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&arch, "arch", "arm64", "target kernel architecture (arm64 or amd64)")
	cmd.Flags().StringVar(&initrdURL, "initrd", "", "optional companion initrd URL or local path")
	return cmd
}
