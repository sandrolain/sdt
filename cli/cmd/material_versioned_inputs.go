//go:build !wasm

package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/spf13/cobra"

	"github.com/sandrolain/sdt/internal/contextwiki"
	"github.com/sandrolain/sdt/internal/contextwrite"
	"github.com/sandrolain/sdt/internal/materialbrief"
	"github.com/sandrolain/sdt/internal/materialprofile"
	"github.com/sandrolain/sdt/internal/metacomp"
)

var materialProfileCmd = &cobra.Command{
	Use:   "profile",
	Short: "Manage reusable versioned recipient profiles",
}

var materialProfileCreateCmd = &cobra.Command{
	Use:   "create <profile-id> <revision>",
	Short: "Create an immutable recipient profile revision from YAML input",
	Args:  cobra.ExactArgs(2),
	Run: func(cmd *cobra.Command, args []string) {
		profile, err := materialprofile.Decode(getInputBytes(cmd, nil), args[0], args[1])
		if err != nil {
			exitWithError(cmd, err)
			return
		}
		data, err := materialprofile.Encode(profile)
		exitWithError(cmd, err)
		if err != nil {
			return
		}
		root := sdtProjectRoot()
		if root == "" {
			root = "."
		}
		path := filepath.Join("context", "learning", "profiles", profile.ID, profile.Revision+".yaml")
		if err := contextwrite.Create(root, path, data, 0o644); err != nil {
			exitWithError(cmd, err)
			return
		}
		outputString(cmd, fmt.Sprintf("created recipient profile %s@%s\n", profile.ID, profile.Revision))
	},
}

var materialProfileCheckCmd = &cobra.Command{
	Use:   "check <profile-id> <revision>",
	Short: "Validate one immutable recipient profile revision",
	Args:  cobra.ExactArgs(2),
	Run: func(cmd *cobra.Command, args []string) {
		root := sdtProjectRoot()
		if root == "" {
			root = "."
		}
		profile, err := materialprofile.Read(root, args[0], args[1])
		exitWithError(cmd, err)
		if err != nil {
			return
		}
		switch getFormat(cmd) {
		case fmtJSON:
			data, err := json.MarshalIndent(profile, "", "  ")
			exitWithError(cmd, err)
			if err == nil {
				outputBytes(cmd, data)
			}
		case fmtYAML:
			data, err := yaml.Marshal(profile)
			exitWithError(cmd, err)
			if err == nil {
				outputBytes(cmd, data)
			}
		default:
			outputString(cmd, fmt.Sprintf("valid recipient profile %s@%s — %s\n", profile.ID, profile.Revision, profile.Title))
		}
	},
}

var materialBriefCmd = &cobra.Command{
	Use:   "brief",
	Short: "Manage immutable, source-linked material composition briefs",
}

var materialBriefCreateCmd = &cobra.Command{
	Use:   "create <material-id> <revision>",
	Short: "Create an immutable material brief revision from YAML input",
	Args:  cobra.ExactArgs(2),
	Run: func(cmd *cobra.Command, args []string) {
		brief, err := materialbrief.Decode(getInputBytes(cmd, nil), args[0], args[1])
		if err != nil {
			exitWithError(cmd, err)
			return
		}
		root := sdtProjectRoot()
		if root == "" {
			root = "."
		}
		if brief.Profile != nil {
			if _, err := materialprofile.Read(root, brief.Profile.ID, brief.Profile.Revision); err != nil {
				exitWithError(cmd, fmt.Errorf("brief profile binding: %w", err))
				return
			}
		}
		data, err := materialbrief.Encode(brief)
		exitWithError(cmd, err)
		if err != nil {
			return
		}
		path := filepath.Join("context", "learning", "briefs", filepath.FromSlash(brief.ID), brief.Revision+".yaml")
		if err := contextwrite.Create(root, path, data, 0o644); err != nil {
			exitWithError(cmd, err)
			return
		}
		outputString(cmd, fmt.Sprintf("created material brief %s@%s\n", brief.ID, brief.Revision))
	},
}

var materialBriefCheckCmd = &cobra.Command{
	Use:   "check <material-id> <revision>",
	Short: "Validate one immutable material brief and its profile binding",
	Args:  cobra.ExactArgs(2),
	Run: func(cmd *cobra.Command, args []string) {
		root := sdtProjectRoot()
		if root == "" {
			root = "."
		}
		brief, err := materialbrief.Read(root, args[0], args[1])
		if err != nil {
			exitWithError(cmd, err)
			return
		}
		if brief.Profile != nil {
			if _, err := materialprofile.Read(root, brief.Profile.ID, brief.Profile.Revision); err != nil {
				exitWithError(cmd, fmt.Errorf("brief profile binding: %w", err))
				return
			}
		}
		if findings := brief.VerifySources(materialBriefLookups(root)); len(findings) > 0 {
			for _, f := range findings {
				outputString(cmd, "- "+f+"\n")
			}
			exitWithError(cmd, fmt.Errorf("%d source finding(s): brief %s@%s no longer rests on the live corpus", len(findings), brief.ID, brief.Revision))
			return
		}
		switch getFormat(cmd) {
		case fmtJSON:
			data, err := json.MarshalIndent(brief, "", "  ")
			exitWithError(cmd, err)
			if err == nil {
				outputBytes(cmd, data)
			}
		case fmtYAML:
			data, err := yaml.Marshal(brief)
			exitWithError(cmd, err)
			if err == nil {
				outputBytes(cmd, data)
			}
		default:
			outputString(cmd, fmt.Sprintf("valid material brief %s@%s — %s\n", brief.ID, brief.Revision, brief.Title))
		}
	},
}

var materialBriefBindCmd = &cobra.Command{
	Use:   "bind <material-id> <revision>",
	Short: "Bind a guide companion to an exact immutable brief revision",
	Args:  cobra.ExactArgs(2),
	Run: func(cmd *cobra.Command, args []string) {
		if err := bindMaterialBrief(args[0], args[1]); err != nil {
			exitWithError(cmd, err)
			return
		}
		outputString(cmd, fmt.Sprintf("bound material %s to brief revision %s\n", args[0], args[1]))
	},
}

// materialBriefLookups gives materialbrief.VerifySources the live wiki and the practice notes.
func materialBriefLookups(root string) materialbrief.Lookups {
	wiki, _, err := contextwiki.LoadWiki(filepath.Join(root, filepath.FromSlash(sdtWikiDir)))
	return materialbrief.Lookups{
		Claim: func(page, claimID string) (materialbrief.ClaimFields, bool) {
			if err != nil || wiki == nil {
				return materialbrief.ClaimFields{}, false
			}
			p := wiki.Resolve(page)
			if p == nil {
				return materialbrief.ClaimFields{}, false
			}
			for _, c := range p.Claims() {
				if c.ID == claimID {
					return materialbrief.ClaimFields{Digest: c.Digest, MechanismDigest: c.MechanismDigest, CounterCaseDigest: c.CounterCaseDigest}, true
				}
			}
			return materialbrief.ClaimFields{}, false
		},
		Practice: func(ref string) (string, error) {
			name, ok := strings.CutPrefix(ref, "practice/")
			if !ok || name == "" || strings.ContainsAny(name, "/\\") || strings.Contains(name, "..") {
				return "", fmt.Errorf("case source %q is not a practice note reference", ref)
			}
			data, readErr := os.ReadFile(filepath.Join(root, "context", "learning", "practice", name+".practice.md")) //#nosec G304 -- name is validated above
			if readErr != nil {
				return "", fmt.Errorf("read practice note %s: %w", ref, readErr)
			}
			return string(data), nil
		},
	}
}

var materialBriefExerciseCheckCmd = &cobra.Command{
	Use:   "exercise-check <material-id> <revision>",
	Short: "Check that the guide's exercise uses only the data of the brief and does not give its answer",
	Args:  cobra.ExactArgs(2),
	Run: func(cmd *cobra.Command, args []string) {
		findings, err := materialExerciseFindings(args[0], args[1], getStringFlag(cmd, "section", false))
		if err != nil {
			exitWithError(cmd, err)
			return
		}
		if len(findings) > 0 {
			for _, f := range findings {
				outputString(cmd, "- "+f+"\n")
			}
			exitWithError(cmd, fmt.Errorf("%d exercise finding(s): the exercise does not rest on the brief's data", len(findings)))
			return
		}
		outputString(cmd, fmt.Sprintf("exercise of %s rests on the data of brief %s\n", args[0], args[1]))
	},
}

// materialExerciseFindings reads the brief and the guide's exercise section and returns what the
// exercise does beyond the brief's data (materialbrief.ExerciseFindings). The guide is the file the
// material lane keeps for the material id; the section is the heading the exercise sits under.
func materialExerciseFindings(materialID, revision, section string) ([]string, error) {
	if !materialbrief.ValidMaterialID(materialID) {
		return nil, fmt.Errorf("invalid material id %q", materialID)
	}
	root := sdtProjectRoot()
	if root == "" {
		root = "."
	}
	brief, err := materialbrief.Read(root, materialID, revision)
	if err != nil {
		return nil, err
	}
	guide := filepath.Join(root, "context", "renders", "materials", filepath.FromSlash(materialID)+sdtMarkdownExt)
	data, err := os.ReadFile(guide) //#nosec G304 -- material id is validated and rooted in the material lane
	if err != nil {
		return nil, fmt.Errorf("read material %s: %w", materialID, err)
	}
	text := sectionOf(string(data), section)
	if strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("material %s has no %q section to check", materialID, section)
	}
	return brief.ExerciseFindings(text), nil
}

func bindMaterialBrief(materialID, revision string) error {
	if !materialbrief.ValidMaterialID(materialID) {
		return fmt.Errorf("invalid material id %q", materialID)
	}
	root := sdtProjectRoot()
	if root == "" {
		root = "."
	}
	brief, err := materialbrief.Read(root, materialID, revision)
	if err != nil {
		return err
	}
	if brief.Profile != nil {
		if _, err := materialprofile.Read(root, brief.Profile.ID, brief.Profile.Revision); err != nil {
			return fmt.Errorf("brief profile binding: %w", err)
		}
	}
	guide := filepath.Join(root, "context", "renders", "materials", filepath.FromSlash(materialID)+sdtMarkdownExt)
	guideBytes, err := os.ReadFile(guide) //#nosec G304 -- material id is validated and rooted in the material lane
	if err != nil {
		return fmt.Errorf("read material %s: %w", materialID, err)
	}
	if brief.GatesExercise() {
		if text := sectionOf(string(guideBytes), materialbrief.ExerciseSection); strings.TrimSpace(text) != "" {
			if findings := brief.ExerciseFindings(text); len(findings) > 0 {
				return fmt.Errorf("the exercise of %s goes beyond the data of brief %s@%s: %s", materialID, brief.ID, brief.Revision, strings.Join(findings, "; "))
			}
		}
	}
	first, _, _ := strings.Cut(string(guideBytes), "\n")
	header, err := parseMaterialHeader(first)
	if err != nil {
		return fmt.Errorf("material %s has no valid header: %w", materialID, err)
	}
	// The guide file is named after the concept's last segment, as materialIDFor
	// derives it from the path (software-architect/bounded-context.it); a layout
	// that keeps the full concept path under the syllabus is accepted as well.
	syllabus := strings.TrimPrefix(header.Syllabus, "syllabi/")
	byBase := syllabus + "/" + path.Base(header.Concept) + "." + header.Lang
	byPath := syllabus + "/" + header.Concept + "." + header.Lang
	if materialID != byBase && materialID != byPath {
		return fmt.Errorf("material id %q does not match its header identity %q", materialID, byBase)
	}
	_, found, err := readMaterialMetadata(guide, header)
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("material %s has no canonical metadata companion", materialID)
	}
	companionPath := materialMetadataPathOf(guide)
	companionBytes, err := os.ReadFile(companionPath) //#nosec G304 -- companion path is derived beside the validated material
	if err != nil {
		return err
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return err
	}
	guideRel, err := filepath.Rel(rootAbs, guide)
	if err != nil {
		return err
	}
	doc, found, err := metacomp.ReadTarget(rootAbs, filepath.ToSlash(guideRel))
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("material %s companion disappeared while binding", materialID)
	}
	material := metadataMap(doc["material"])
	if material == nil {
		return fmt.Errorf("material %s companion has no material extension", materialID)
	}
	material["brief"] = map[string]any{"id": brief.ID, "revision": brief.Revision}
	doc["material"] = material
	proposed, err := metacomp.Encode(doc)
	if err != nil {
		return err
	}
	if err := contextwrite.Write(rootAbs, companionPath, contextwrite.Digest(companionBytes), proposed); err != nil {
		return err
	}
	return nil
}

func init() {
	materialProfileCmd.AddCommand(materialProfileCreateCmd, materialProfileCheckCmd)
	materialBriefExerciseCheckCmd.Flags().String("section", "Esercizio", "Heading of the guide section that holds the exercise")
	materialBriefCmd.AddCommand(materialBriefCreateCmd, materialBriefCheckCmd, materialBriefBindCmd, materialBriefExerciseCheckCmd)
	materialCmd.AddCommand(materialProfileCmd, materialBriefCmd)
}
