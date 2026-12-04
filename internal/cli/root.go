// Package cli defines the `bita` root command and its subcommand catalog.
package cli

import "github.com/spf13/cobra"

// Version can be overridden at build time with:
//
//	go build -ldflags "-X github.com/mothylag/bitacora-cli/internal/cli.Version=v0.1.0" ./cmd/bita
var Version = "dev"

// NewRootCmd builds the root command with all subcommands registered.
func NewRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "bita",
		Short: "Bitácora: versionador de contexto para agentes de desarrollo",
		Long: `Bitácora trata el contexto organizacional (convenciones, decisiones técnicas,
arquitectura y reglas de negocio) como un artefacto versionado.

Con bita creas, editas, propones y resuelves cambios de contexto usando
vocabulario de dominio (entradas, propuestas, versiones), sin tocar git.`,
		Version:       Version,
		SilenceUsage:  true,
		SilenceErrors: false,
	}

	// Command catalog: register here every new command defined in commands.go.
	root.AddCommand(
		newInitCmd(),
		newCloneCmd(),
		newSyncCmd(),
		newNewCmd(),
		newSupersedeCmd(),
		newStatusCmd(),
		newDiffCmd(),
		newCheckCmd(),
		newProposeCmd(),
		newResolveCmd(),
		newReviewCmd(),
		newApproveCmd(),
		newHistoryCmd(),
		newServeCmd(),
		newMCPCmd(),
		newTokenCmd(),
		newSessionCmd(),
		newTagsCmd(),
		newConfigCmd(),
		newListCmd(),
		newOpenCmd(),
		newEditorCmd(),
	)

	return root
}

// Execute runs the CLI with the process arguments.
func Execute() error {
	return NewRootCmd().Execute()
}
