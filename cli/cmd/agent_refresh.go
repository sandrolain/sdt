// Agent refresh: re-render the generated surfaces without a full `agent init`.
package cmd

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

var agentRefreshCmd = &cobra.Command{
	Use:   "refresh",
	Short: "Re-render the generated instruction surfaces",
	Long: `Re-render the generated surfaces from the embedded templates.

  agent refresh    refresh context/instructions/, .agents/skills/ and the
                   AGENTS.md instructions block

It is the narrow alternative to ` + "`sdt agent init --force`" + `: it never asks
questions or rewrites the project identity. When an SDT-managed .gitignore block
exists, it refreshes that block's generated-file entries while preserving the
stored scope and all content outside the block. It never creates an ignore block
for a project that has none. It does not touch the write-once
` + "`<!-- sdt:begin:project -->`" + ` block or the create-only seed files
(context/README.md, topics.yaml, categories.yaml, memo.yaml, todo.yaml,
briefing/onboarding.md). The one key it writes is ` + "`instructions.profiles`" + `, and only
when ` + "`--with`" + ` names a selection to store.

Like ` + "`sdt agent init`" + `, it acts on the **current directory**: identity comes
from the .sdt.yaml there, and it does not walk up to a parent project. Run
` + "`sdt agent init`" + ` in a directory that has none.`,
	Run: func(cmd *cobra.Command, args []string) {
		cfg := loadProjectConfig(sdtConfigFile)
		if cfg == nil {
			exitWithError(cmd, fmt.Errorf("no %s in this directory: run `sdt agent init` first", sdtConfigFile))
			return
		}
		if err := validateFrontmatterFamilies(cfg.Instructions.Frontmatter); err != nil {
			exitWithError(cmd, err)
			return
		}
		var results []FileResult
		if ignoreResult := refreshManagedGitIgnore(); ignoreResult != nil {
			if ignoreResult.Status == statusError {
				exitWithError(cmd, fmt.Errorf("refresh .gitignore: %s", ignoreResult.Reason))
				return
			}
			results = append(results, *ignoreResult)
		}
		if with := getStringArrayFlag(cmd, "with", false); len(with) > 0 {
			resolved, err := resolveProfiles(with)
			if err != nil {
				exitWithError(cmd, err)
				return
			}
			cfg.Instructions.Profiles = resolved
			content := buildProjectConfigContent(cfg, "")
			if err := os.WriteFile(sdtConfigFile, []byte(content), 0o600); err != nil { //#nosec G306 -- user project config
				exitWithError(cmd, err)
				return
			}
		}
		generatedResults, err := agentRefreshGenerated(cfg, agentTargetPath(cmd), true, false)
		if err != nil {
			exitWithError(cmd, err)
			return
		}
		results = append(results, generatedResults...)
		if fi, statErr := os.Stat(sdtWorkDir); statErr == nil && fi.IsDir() {
			entryResults, entryErr := regenerateCorpusEntry()
			if entryErr != nil {
				exitWithError(cmd, entryErr)
			}
			results = append(results, entryResults...)
		}
		outputFileResults(cmd, results)
	},
}

func init() {
	agentRefreshCmd.Flags().String("target", agentTargetDefault, "Output instruction file")
	agentRefreshCmd.Flags().StringArray("with", nil, "Optional generation profile to add (repeatable): "+strings.Join(agentProfileSlugs()[1:], ", "))
	agentCmd.AddCommand(agentRefreshCmd)
}
