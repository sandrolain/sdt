package cmd

import (
	"context"
	"io"
	"os"

	"github.com/sandrolain/sdt/internal/projectconfig"
	"github.com/spf13/cobra"
)

type KnowledgeDependencies struct {
	Stdin              io.Reader
	Stdout             io.Writer
	Stderr             io.Writer
	ResolveProjectRoot func() (string, error)
}

const (
	commandLearn  = "learn"
	commandSearch = "search"
)

type knowledgeDependenciesKey struct{}

// NewKnowledgeRoot builds the separately installable knowledge command surface
// from the same registered handlers used by sdt. The cloned nodes keep their
// flag definitions and handler closures; only the Cobra tree is independent.
func NewKnowledgeRoot(deps KnowledgeDependencies) *cobra.Command {
	root := cloneKnowledgeCommand(rootCmd, map[string]bool{
		"chunk": true, commandLearn: true, "material": true, ctxTypeResearch: true, gitIgnoreModeContext: true, "version": true, "schema": true,
	})
	root.Use = "sdtkb"
	root.Short = "Knowledge management and learning workflows"
	root.Long = "Knowledge management, source ingestion, research, learning and material workflows."
	root.SetHelpFunc(func(cmd *cobra.Command, _ []string) { cmd.Print(cmd.UsageString()) })
	if deps.Stdin == nil {
		deps.Stdin = os.Stdin
	}
	if deps.Stdout == nil {
		deps.Stdout = os.Stdout
	}
	if deps.Stderr == nil {
		deps.Stderr = os.Stderr
	}
	if deps.ResolveProjectRoot == nil {
		deps.ResolveProjectRoot = func() (string, error) { return projectconfig.ResolveRoot("") }
	}
	root.SetIn(deps.Stdin)
	root.SetOut(deps.Stdout)
	root.SetErr(deps.Stderr)
	root.SetContext(context.WithValue(context.Background(), knowledgeDependenciesKey{}, deps))

	search := cloneKnowledgeCommand(contextSearchCmd, nil)
	search.Use = "search <query>"
	search.Short = "Search indexed knowledge documents"
	search.Long = "Search wiki, source and learning documents in the shared project index. Use --type to narrow the default knowledge scope."
	search.Run = func(cmd *cobra.Command, args []string) {
		err := cmd.Flags().Set("knowledge-default", "true")
		_ = err
		contextSearchCmd.Run(cmd, args)
	}
	search.Flags().Bool("knowledge-default", false, "")
	err := search.Flags().MarkHidden("knowledge-default")
	_ = err
	root.AddCommand(search)
	return root
}

// cloneKnowledgeCommand copies a command and its selected descendants while
// sharing the existing handler and flag definitions with the legacy tree.
func cloneKnowledgeCommand(source *cobra.Command, allowed map[string]bool) *cobra.Command {
	clone := &cobra.Command{
		Use: source.Use, Aliases: append([]string(nil), source.Aliases...),
		SuggestFor: append([]string(nil), source.SuggestFor...),
		Short:      source.Short, Long: source.Long, Example: source.Example,
		ValidArgs: append([]string(nil), source.ValidArgs...), ValidArgsFunction: source.ValidArgsFunction,
		Args: source.Args, ArgAliases: append([]string(nil), source.ArgAliases...),
		BashCompletionFunction: source.BashCompletionFunction,
		Deprecated:             source.Deprecated, Hidden: source.Hidden,
		Annotations: cloneStringMap(source.Annotations), Version: source.Version,
		PersistentPreRun: source.PersistentPreRun, PersistentPreRunE: source.PersistentPreRunE,
		PreRun: source.PreRun, PreRunE: source.PreRunE,
		Run: source.Run, RunE: source.RunE, PostRun: source.PostRun, PostRunE: source.PostRunE,
		PersistentPostRun: source.PersistentPostRun, PersistentPostRunE: source.PersistentPostRunE,
		FParseErrWhitelist: source.FParseErrWhitelist,
		SilenceErrors:      source.SilenceErrors, SilenceUsage: source.SilenceUsage,
		DisableFlagParsing: source.DisableFlagParsing, DisableAutoGenTag: source.DisableAutoGenTag,
		TraverseChildren: source.TraverseChildren, DisableSuggestions: source.DisableSuggestions,
		SuggestionsMinimumDistance: source.SuggestionsMinimumDistance,
		CompletionOptions:          source.CompletionOptions,
	}
	clone.Flags().AddFlagSet(source.LocalNonPersistentFlags())
	clone.PersistentFlags().AddFlagSet(source.PersistentFlags())
	for _, child := range source.Commands() {
		if source == contextCmd && child != contextIngestCmd && child.Name() != ctxTypeWiki && child.Name() != ctxTypeTeaching {
			continue
		}
		if allowed != nil && !allowed[child.Name()] {
			continue
		}
		clone.AddCommand(cloneKnowledgeCommand(child, nil))
	}
	return clone
}

func cloneStringMap(source map[string]string) map[string]string {
	if source == nil {
		return nil
	}
	clone := make(map[string]string, len(source))
	for key, value := range source {
		clone[key] = value
	}
	return clone
}
