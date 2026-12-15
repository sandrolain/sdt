package cmd

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/spf13/cobra"

	"github.com/sandrolain/sdt/internal/mdindex"
	"github.com/sandrolain/sdt/internal/tokenestimate"
)

// agent doctor: a report-only health check for the SDT-managed workspace. It
// never mutates anything and never fails the shell: every finding is a report
// line with a severity and a remediation hint.

// doctorCheck is one diagnostic check.
type doctorCheck struct {
	Name   string `json:"name" yaml:"name"`
	Status string `json:"status" yaml:"status"` // ok | warn | fail
	Detail string `json:"detail,omitempty" yaml:"detail,omitempty"`
	Hint   string `json:"hint,omitempty" yaml:"hint,omitempty"`
}

var agentDoctorCmd = &cobra.Command{
	Use:   "doctor",
	Short: "Report the health of the SDT workspace (read-only)",
	Long: `Run a read-only health check over the SDT-managed workspace: AGENTS.md
and its instruction block, the generated instruction files (missing/obsolete),
the working directories, the .sdt.yaml project identity, the config file, the derived search cache and the corpus exclusions.

Unlike 'sdt context verify' (which fails on CRITICAL issues), doctor always exits
0 and prints a per-check report with a remediation hint.

Examples:
  sdt context doctor
  sdt context doctor --format json`,
	Args: cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		checks := agentDoctorChecks()
		switch getFormat(cmd) {
		case fmtJSON:
			out, err := json.MarshalIndent(checks, "", "  ")
			exitWithError(cmd, err)
			outputBytes(cmd, out)
		case fmtYAML:
			out, err := yaml.Marshal(checks)
			exitWithError(cmd, err)
			outputBytes(cmd, out)
		default:
			fails, warns := 0, 0
			for _, c := range checks {
				mark := "ok  "
				switch c.Status {
				case doctorStatusFail:
					mark = "FAIL"
					fails++
				case doctorStatusWarn:
					mark = doctorStatusWarn
					warns++
				}
				line := fmt.Sprintf("[%s] %-22s %s", mark, c.Name, c.Detail)
				if c.Hint != "" {
					line += " — hint: " + c.Hint
				}
				outputString(cmd, line+"\n")
			}
			outputString(cmd, fmt.Sprintf("\n%d ok, %d warn, %d fail\n", len(checks)-fails-warns, warns, fails))
		}
	},
}

// agentDoctorChecks gathers every diagnostic. Checks are ordered and each is
// independent, so a missing prerequisite degrades the others to warnings.
func agentDoctorChecks() []doctorCheck {
	var checks []doctorCheck
	add := func(name, status, detail, hint string) {
		checks = append(checks, doctorCheck{Name: name, Status: status, Detail: detail, Hint: hint})
	}

	// AGENTS.md + instructions block.
	agents, err := os.ReadFile(agentTargetDefault) //#nosec G304 -- fixed repo-path check
	switch {
	case os.IsNotExist(err):
		add("agents.md", doctorStatusFail, "AGENTS.md not found", "run `sdt init`")
	case err != nil:
		add("agents.md", doctorStatusFail, err.Error(), "check file permissions")
	case !hasSection(string(agents), agentSectionNameInstructions):
		add("agents.md", doctorStatusFail, "missing instructions block", "run `sdt init`")
	default:
		add("agents.md", doctorStatusOK, "present with instructions block", "")
	}

	// Generated instruction files: missing and obsolete. Only the selected
	// profiles count: an unselected domain is neither missing nor obsolete.
	profiles := currentProfiles()
	add("profiles", doctorStatusOK, agentProfileSummary(profiles), "add one with `sdt init --with <profile>` or `sdt context refresh --with <profile>`")
	missing, obsolete := 0, 0
	for _, f := range instructionFilesFor(profiles, "", "") {
		if _, err := os.Stat(filepath.Join(sdtInstrDir, f.name)); os.IsNotExist(err) {
			missing++
		}
	}
	for _, name := range obsoleteInstructionFiles(profiles) {
		if _, err := os.Stat(filepath.Join(sdtInstrDir, name)); err == nil {
			obsolete++
		}
	}
	if missing > 0 {
		add("instructions", doctorStatusFail, fmt.Sprintf("%d missing generated file(s)", missing), "run `sdt init --force`")
	} else {
		add("instructions", doctorStatusOK, "all generated files present", "")
	}
	if obsolete > 0 {
		add("obsolete", doctorStatusWarn, fmt.Sprintf("%d obsolete file(s)", obsolete), "run `sdt init --force` to move them to context/.trash/")
	} else {
		add("obsolete", doctorStatusOK, "no obsolete files", "")
	}

	// Role profiles: surface role health from the deterministic checks
	// (read-only; never fails the shell). Roles are opt-in, so a project that
	// did not select the profile has nothing to check.
	checks = append(checks, roleDoctorCheck(profiles))

	// Working directories.
	wd := workDirsDoctorCheck()
	add(wd.Name, wd.Status, wd.Detail, wd.Hint)

	// .sdt.yaml project identity.
	if cfg, err := findProjectConfig(); err != nil || cfg == nil {
		add("project-config", doctorStatusFail, ".sdt.yaml not found", "run `sdt init --project <p> --group <g> --yes`")
	} else if cfg.Project == "" {
		add("project-config", doctorStatusWarn, ".sdt.yaml has no project id", "set `project:` in .sdt.yaml")
	} else {
		add("project-config", doctorStatusOK, "project "+cfg.Project, "")
	}

	// Derived search cache: report-only staleness (missing is fine).
	if _, err := os.Stat(filepath.Join(mdindex.ManifestFile)); os.IsNotExist(err) {
		add("search-cache", doctorStatusOK, "no cache yet (built on first search)", "")
	} else if err != nil {
		add("search-cache", doctorStatusWarn, err.Error(), "delete .sdt/cache to rebuild")
	} else {
		add("search-cache", doctorStatusOK, "manifest present", "")
	}

	// Corpus exclusions parity is enforced in code; surface the corpus size.
	root, err := os.Getwd()
	if err != nil {
		add("corpus", doctorStatusWarn, err.Error(), "check the working directory")
		return checks
	}
	if res, err := mdindex.Scan(root, nil); err == nil {
		add("corpus", doctorStatusOK, fmt.Sprintf("%d document(s) indexed", len(res.Manifest.Entries)), "")
	} else {
		add("corpus", doctorStatusWarn, err.Error(), "check the context/ tree")
	}

	// Context baseline: report-only size/token attribution of the instruction
	// surface (never a gate).
	checks = append(checks, contextBaselineCheck())
	checks = append(checks, sessionStartCheck())

	return checks
}

// workDirsDoctorCheck reports the context/ layout the generated set expects.
func workDirsDoctorCheck() doctorCheck {
	var missing []string
	for _, d := range agentVerifyWorkDirs {
		if fi, err := os.Stat(d); os.IsNotExist(err) || (err == nil && !fi.IsDir()) {
			missing = append(missing, d)
		}
	}
	if len(missing) > 0 {
		return doctorCheck{Name: "work-dirs", Status: doctorStatusWarn, Detail: "missing: " + strings.Join(missing, ", "), Hint: "run `sdt init`"}
	}
	return doctorCheck{Name: "work-dirs", Status: doctorStatusOK, Detail: "all present"}
}

// roleDoctorCheck surfaces role-profile health as a read-only doctor check:
// presence, drift and owned-path overlap mirror `agent roles check` findings
// without ever failing the shell.
func roleDoctorCheck(profiles []string) doctorCheck {
	if !profileSelected(profiles, "roles") {
		return doctorCheck{Name: doctorNameRoles, Status: doctorStatusOK, Detail: "not selected", Hint: "add the profile with `sdt init --with roles`"}
	}
	findings := roleCheckFindings()
	critical, warns := 0, 0
	for _, f := range findings {
		switch f.Priority {
		case ctxLintCritical:
			critical++
		case ctxLintWarning:
			warns++
		}
	}
	switch {
	case critical > 0:
		return doctorCheck{Name: doctorNameRoles, Status: doctorStatusFail, Detail: fmt.Sprintf("%d role check finding(s)", critical), Hint: "run `sdt context roles check` and fix the profile set/drift"}
	case warns > 0:
		return doctorCheck{Name: doctorNameRoles, Status: doctorStatusWarn, Detail: fmt.Sprintf("%d role check warning(s)", warns), Hint: "run `sdt context roles check` and review the flagged profiles"}
	default:
		return doctorCheck{Name: doctorNameRoles, Status: doctorStatusOK, Detail: "profile set, drift and owned paths clean"}
	}
}

// contextBaselineSurface is one measured slice of the always-on/on-demand
// instruction surface: a single file or a directory of markdown files.
type contextBaselineSurface struct {
	name  string
	path  string
	isDir bool
}

// measureContextBaseline returns the file count, bytes, lines and estimated
// tokens for a file or a directory of markdown files. ok is false when the path
// is missing.
func measureContextBaseline(path string, isDir bool) (files, bytes, lines, tokens int, ok bool) {
	measure := func(b []byte) {
		bytes += len(b)
		lines += strings.Count(string(b), "\n")
		tokens += tokenestimate.Count(string(b), tokenestimate.ResolveModelFamily(tokenestimate.DefaultModel))
	}
	if isDir {
		entries, err := os.ReadDir(path)
		if err != nil {
			return 0, 0, 0, 0, false
		}
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".md") {
				continue
			}
			b, err := os.ReadFile(filepath.Join(path, e.Name())) //#nosec G304 -- fixed repo-relative path
			if err != nil {
				continue
			}
			files++
			measure(b)
		}
		return files, bytes, lines, tokens, true
	}
	b, err := os.ReadFile(path) //#nosec G304 -- fixed repo-relative path
	if err != nil {
		return 0, 0, 0, 0, false
	}
	measure(b)
	return 1, bytes, lines, tokens, true
}

// agentSurfaceCheck reports the size and token cost of the agent surface as an
// advisory, report-only check: it never fails the shell and never gates. The two
// halves are named apart — the AGENTS.md block is paid on every turn, while the
// instruction modules, roles and command stubs are read on demand — because a
// single figure that adds them reads as a baseline nobody actually loads.
func contextBaselineCheck() doctorCheck {
	surfaces := []contextBaselineSurface{
		{"agents.md (every turn)", agentTargetDefault, false},
		{"instructions (on demand)", sdtInstrDir, true},
		{"roles (on demand)", sdtRolesDir, true},
	}
	parts := make([]string, 0, len(surfaces))
	missing := false
	for _, s := range surfaces {
		files, bytes, lines, tokens, ok := measureContextBaseline(s.path, s.isDir)
		if !ok {
			missing = true
			parts = append(parts, s.name+" missing")
			continue
		}
		if s.isDir {
			parts = append(parts, fmt.Sprintf("%s %d files %d lines %dB ~%d tok", s.name, files, lines, bytes, tokens))
		} else {
			parts = append(parts, fmt.Sprintf("%s %d lines %dB ~%d tok", s.name, lines, bytes, tokens))
		}
	}
	detail := strings.Join(parts, " · ")
	if missing {
		return doctorCheck{Name: "agent-surface", Status: doctorStatusWarn, Detail: detail, Hint: "run `sdt init` to restore the missing surface"}
	}
	return doctorCheck{Name: "agent-surface", Status: doctorStatusOK, Detail: detail}
}

// sessionStartCheck reports the bounded digest a session begins with. Its
// absence is a warning rather than a failure — a project that has not reindexed
// yet still works — but the size is reported against the cap that makes the read
// predictable.
func sessionStartCheck() doctorCheck {
	data, err := os.ReadFile(sdtEssentialsFile) //#nosec G304 -- fixed corpus path
	if err != nil {
		return doctorCheck{
			Name:   "session-start",
			Status: doctorStatusWarn,
			Detail: sdtEssentialsFile + " missing",
			Hint:   "run `sdt context reindex` (or `sdt init`)",
		}
	}
	words := len(strings.Fields(string(data)))
	status, hint := doctorStatusOK, ""
	if words > ctxEssentialsWordBudget {
		status = doctorStatusWarn
		hint = "the digest is over its cap: split it or raise the cap deliberately"
	}
	return doctorCheck{Name: "session-start", Status: status, Detail: fmt.Sprintf("%s %d words (cap %d)", sdtEssentialsFile, words, ctxEssentialsWordBudget), Hint: hint}
}

// doctor status + check-name vocabulary shared by agentDoctorChecks and
// roleDoctorCheck (goconst: keep the literals centralized).
const (
	doctorStatusOK   = "ok"
	doctorStatusWarn = "warn"
	doctorStatusFail = "fail"
	doctorStatusPass = "pass"
	doctorNameRoles  = "roles"
)

func init() {
	contextCmd.AddCommand(agentDoctorCmd)
}
