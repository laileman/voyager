package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

var rootCmd = &cobra.Command{
	Use:   "voyager",
	Short: "Lightweight Linux VMs on Apple silicon (a headless OrbStack, VMs only)",
	Long: `voyager runs lightweight ARM64 Linux virtual machines on macOS via
Apple Virtualization.framework, with OrbStack-style image templates,
layer-2 networking shared with the Mac, and VirtioFS host mounts.`,
	SilenceUsage:  true,
	SilenceErrors: true,
	CompletionOptions: cobra.CompletionOptions{
		DisableDefaultCmd: true,
	},
}

func init() {
	cobra.AddTemplateFunc("cAccent", accent)
	cobra.AddTemplateFunc("cMuted", muted)
	cobra.AddTemplateFunc("cBrand", brand)
	cobra.AddTemplateFunc("cBold", hi)
	rootCmd.SetUsageTemplate(usageTemplate)
	rootCmd.SetHelpTemplate(helpTemplate)
	rootCmd.Version = VersionString()
	rootCmd.SetVersionTemplate(fmt.Sprintf("%s %s\n", brand("voyager"), VersionString()))

	rootCmd.AddCommand(
		newCreateCmd(),
		newListCmd(),
		newSSHCmd(),
		newStartCmd(),
		newStopCmd(),
		newDeleteCmd(),
		newImagesCmd(),
		newKernelCmd(),
		newNetCmd(),
		newValidateCmd(),
		newSocketCmd(),
		newVersionCmd(),
	)
}

const usageTemplate = `{{cMuted "Usage:"}}{{if .Runnable}}
  {{cAccent .UseLine}}{{end}}{{if .HasAvailableSubCommands}}
  {{cAccent .CommandPath}} {{cMuted "[command]"}}{{end}}{{if gt (len .Aliases) 0}}

{{cMuted "Aliases:"}}
  {{cAccent .NameAndAliases}}{{end}}{{if .HasExample}}

{{cMuted "Examples:"}}
{{.Example}}{{end}}{{if .HasAvailableSubCommands}}

{{cMuted "Available Commands:"}}{{range .Commands}}{{if (or .IsAvailableCommand (eq .Name "help"))}}
  {{cAccent (rpad .Name .NamePadding)}} {{.Short}}{{end}}{{end}}{{end}}{{if .HasAvailableLocalFlags}}

{{cMuted "Flags:"}}
{{.LocalFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableInheritedFlags}}

{{cMuted "Global Flags:"}}
{{.InheritedFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasHelpSubCommands}}

{{cMuted "Additional help topics:"}}{{range .Commands}}{{if .IsAdditionalHelpTopicCommand}}
  {{rpad .CommandPath .CommandPathPadding}} {{.Short}}{{end}}{{end}}{{end}}{{if .HasAvailableSubCommands}}

{{cMuted (printf "Use \"%s [command] --help\" for more information about a command." .CommandPath)}}{{end}}
`

const helpTemplate = `{{with (or .Long .Short)}}{{. | trimTrailingWhitespaces}}

{{end}}{{if or .Runnable .HasSubCommands}}{{.UsageString}}{{end}}`

func Execute() {
	if err := rootCmd.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "%s %v\n", fail("error:"), err)
		os.Exit(1)
	}
}
