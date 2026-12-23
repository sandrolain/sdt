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

	"github.com/sandrolain/sdt/internal/contextteaching"
	"github.com/sandrolain/sdt/internal/contextwiki"
	"github.com/sandrolain/sdt/internal/contextwrite"
	"github.com/sandrolain/sdt/internal/materialbrief"
	"github.com/sandrolain/sdt/internal/materialprofile"
	"github.com/sandrolain/sdt/internal/metacomp"
)

const materialRevisionKey = "revision"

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
		created, reset, err := bindMaterialBrief(args[0], args[1])
		if err != nil {
			exitWithError(cmd, err)
			return
		}
		if created {
			outputString(cmd, "created metadata companion\n")
		}
		if reset {
			outputString(cmd, "review verdicts reset: critic and reader must run again\n")
		}
		outputString(cmd, fmt.Sprintf("bound material %s to brief revision %s\n", args[0], args[1]))
	},
}

// materialBriefLookups gives materialbrief.VerifySources the live wiki and teaching cases.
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
		Case: func(ref string) (materialbrief.CaseFields, bool) {
			c, ok := contextteaching.LookupCase(ref, teachingLintEnv{root: root})
			return materialbrief.CaseFields{Digest: c.Digest, Data: c.Data, Expected: c.Expected}, ok
		},
		Quotations: func(page string) []materialbrief.Quotation {
			if err != nil || wiki == nil {
				return nil
			}
			p := wiki.Resolve(page)
			if p == nil {
				return nil
			}
			return pageQuotations(p.Body, page)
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

func bindMaterialBrief(materialID, revision string) (bool, bool, error) {
	if !materialbrief.ValidMaterialID(materialID) {
		return false, false, fmt.Errorf("invalid material id %q", materialID)
	}
	root := sdtProjectRoot()
	if root == "" {
		root = "."
	}
	brief, err := materialbrief.Read(root, materialID, revision)
	if err != nil {
		return false, false, err
	}
	if brief.Profile != nil {
		if _, err := materialprofile.Read(root, brief.Profile.ID, brief.Profile.Revision); err != nil {
			return false, false, fmt.Errorf("brief profile binding: %w", err)
		}
	}
	guide := filepath.Join(root, "context", "renders", "materials", filepath.FromSlash(materialID)+sdtMarkdownExt)
	guideBytes, err := os.ReadFile(guide) //#nosec G304 -- material id is validated and rooted in the material lane
	if err != nil {
		return false, false, fmt.Errorf("read material %s: %w", materialID, err)
	}
	if text := sectionOf(string(guideBytes), materialbrief.ExerciseSection); strings.TrimSpace(text) != "" {
		if findings := brief.ExerciseFindings(text); len(findings) > 0 {
			return false, false, fmt.Errorf("the exercise of %s goes beyond the data of brief %s@%s: %s", materialID, brief.ID, brief.Revision, strings.Join(findings, "; "))
		}
	}
	first, _, _ := strings.Cut(string(guideBytes), "\n")
	header, err := parseMaterialHeader(first)
	if err != nil {
		return false, false, fmt.Errorf("material %s has no valid header: %w", materialID, err)
	}
	// The guide file is named after the concept's last segment, as materialIDFor
	// derives it from the path (software-architect/bounded-context.it); a layout
	// that keeps the full concept path under the syllabus is accepted as well.
	syllabus := strings.TrimPrefix(header.Syllabus, "syllabi/")
	byBase := syllabus + "/" + path.Base(header.Concept) + "." + header.Lang
	byPath := syllabus + "/" + header.Concept + "." + header.Lang
	if materialID != byBase && materialID != byPath {
		return false, false, fmt.Errorf("material id %q does not match its header identity %q", materialID, byBase)
	}
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return false, false, err
	}
	guideRel, err := filepath.Rel(rootAbs, guide)
	if err != nil {
		return false, false, err
	}
	return bindMaterialBriefDocument(rootAbs, guide, guideBytes, header, brief.ID, brief.Revision, filepath.ToSlash(guideRel))
}

func bindMaterialBriefDocument(root, guide string, guideBytes []byte, header materialHeader, id, revision, guideRel string) (bool, bool, error) {
	fresh, hasDeck, err := newMaterialCompanion(root, guide, guideBytes, header)
	if err != nil {
		return false, false, err
	}
	companionPath := materialMetadataPathOf(guide)
	old, readErr := os.ReadFile(companionPath) //#nosec G304 -- resolved companion beside validated material
	oldDigest := ""
	if readErr == nil {
		oldDigest = contextwrite.Digest(old)
	} else if !os.IsNotExist(readErr) {
		return false, false, readErr
	}
	doc, found, err := metacomp.ReadTargetForRefresh(root, guideRel)
	if err != nil {
		return false, false, err
	}
	if !found {
		legacy := strings.TrimSuffix(guide, sdtMarkdownExt) + ".ledger.json"
		if _, err := os.Stat(legacy); err == nil {
			return false, false, fmt.Errorf("legacy material ledger exists; run sdt context metadata migrate")
		} else if !os.IsNotExist(err) {
			return false, false, err
		}
		return createBoundMaterial(root, companionPath, guideRel, fresh, id, revision)
	}
	reset, err := refreshBoundMaterial(doc, fresh, hasDeck, id, revision)
	if err != nil {
		return false, false, err
	}
	if err := metacomp.ValidateTarget(root, guideRel, doc); err != nil {
		return false, false, err
	}
	proposed, err := metacomp.Encode(doc)
	if err != nil {
		return false, false, err
	}
	if err := contextwrite.Write(root, companionPath, oldDigest, proposed); err != nil {
		return false, false, err
	}
	return false, reset, nil
}

func createBoundMaterial(root, companionPath, guideRel string, doc metacomp.Document, id, revision string) (bool, bool, error) {
	material := metadataMap(doc["material"])
	if material == nil {
		material = map[string]any{}
	}
	material["brief"] = map[string]any{"id": id, materialRevisionKey: revision}
	doc["material"] = material
	resetMaterialReview(doc)
	if err := metacomp.ValidateTarget(root, guideRel, doc); err != nil {
		return false, false, err
	}
	proposed, err := metacomp.Encode(doc)
	if err != nil {
		return false, false, err
	}
	rel, err := filepath.Rel(root, companionPath)
	if err != nil {
		return false, false, err
	}
	if err := contextwrite.Create(root, filepath.ToSlash(rel), proposed, 0o600); err != nil {
		return false, false, err
	}
	return true, false, nil
}

func refreshBoundMaterial(doc, fresh metacomp.Document, hasDeck bool, id, revision string) (bool, error) {
	oldMaterial := metadataMap(doc["material"])
	if oldMaterial == nil {
		return false, fmt.Errorf("material %s companion has no material extension", id)
	}
	newMaterial := metadataMap(fresh["material"])
	oldBrief := metadataMap(oldMaterial["brief"])
	oldArtifacts, newArtifacts := metadataMap(oldMaterial["artifacts"]), metadataMap(newMaterial["artifacts"])
	newGuide, newDeck := metadataMap(newArtifacts[materialArtifactGuide]), metadataMap(newArtifacts[materialArtifactDeck])
	oldRelatedDeck, oldDeckPresent := relatedDeckDigest(doc)
	freshRelatedDeck, freshDeckPresent := relatedDeckDigest(fresh)
	reset := metadataString(metadataMap(doc["target"])["sha256"]) != metadataString(metadataMap(fresh["target"])["sha256"]) ||
		(oldDeckPresent != freshDeckPresent) || (oldDeckPresent && oldRelatedDeck != freshRelatedDeck) ||
		(oldBrief != nil && (metadataString(oldBrief["id"]) != id || metadataString(oldBrief["revision"]) != revision))
	for _, key := range []string{ctxMapPath, "sha256"} {
		metadataMap(doc["target"])[key] = metadataMap(fresh["target"])[key]
	}
	for _, key := range []string{ctxFrontmatterConcept, ctxTypeSyllabus, metadataLangKey, metadataClassificationKey} {
		oldMaterial[key] = newMaterial[key]
	}
	if oldArtifacts == nil {
		oldArtifacts = map[string]any{}
	}
	mergeArtifactClaims(oldArtifacts, materialArtifactGuide, newGuide)
	if hasDeck {
		mergeArtifactClaims(oldArtifacts, materialArtifactDeck, newDeck)
	} else {
		delete(oldArtifacts, materialArtifactDeck)
	}
	oldMaterial["artifacts"] = oldArtifacts
	oldMaterial["brief"] = map[string]any{"id": id, materialRevisionKey: revision}
	if _, ok := oldMaterial[metadataClaimsKey]; ok {
		oldMaterial[metadataClaimsKey] = newGuide[metadataClaimsKey]
	}
	doc["material"] = oldMaterial
	refreshRelatedDeck(doc, fresh, hasDeck)
	if reset {
		resetMaterialReview(doc)
	}
	return reset, nil
}

func relatedDeckDigest(doc metacomp.Document) (string, bool) {
	for _, raw := range metadataSlice(doc["related_artifacts"]) {
		entry := metadataMap(raw)
		if metadataString(entry[metadataRoleKey]) == materialArtifactDeck {
			return metadataString(entry["sha256"]), true
		}
	}
	return "", false
}

func mergeArtifactClaims(artifacts map[string]any, role string, fresh map[string]any) {
	entry := metadataMap(artifacts[role])
	if entry == nil {
		entry = map[string]any{}
	}
	entry[metadataClaimsKey] = fresh[metadataClaimsKey]
	artifacts[role] = entry
}

func refreshRelatedDeck(doc, fresh metacomp.Document, hasDeck bool) {
	items := metadataSlice(doc["related_artifacts"])
	out := make([]any, 0, len(items)+1)
	for _, raw := range items {
		if metadataString(metadataMap(raw)[metadataRoleKey]) != materialArtifactDeck {
			out = append(out, raw)
		}
	}
	if hasDeck {
		out = append(out, metadataSlice(fresh["related_artifacts"])...)
	}
	if len(out) == 0 {
		delete(doc, "related_artifacts")
	} else {
		doc["related_artifacts"] = out
	}
}

const materialReviewPending = "to run"

func resetMaterialReview(doc metacomp.Document) {
	review := metadataMap(doc["review"])
	if review == nil {
		review = map[string]any{}
	}
	cycle := metadataMap(review["cycle"])
	if cycle == nil {
		cycle = map[string]any{}
	}
	for _, role := range []string{materialRoleCritic, materialRoleReader} {
		cycle[role] = materialReviewPending
		for _, suffix := range []string{"_by", "_model", "_at"} {
			delete(cycle, role+suffix)
		}
	}
	delete(cycle, "critic_override")
	review["cycle"] = cycle
	doc["review"] = review
}

func init() {
	materialProfileCmd.AddCommand(materialProfileCreateCmd, materialProfileCheckCmd)
	materialBriefExerciseCheckCmd.Flags().String("section", "Esercizio", "Heading of the guide section that holds the exercise")
	materialBriefCmd.AddCommand(materialBriefCreateCmd, materialBriefCheckCmd, materialBriefBindCmd, materialBriefExerciseCheckCmd)
	materialCmd.AddCommand(materialProfileCmd, materialBriefCmd)
}
