//go:build unix

package agentcli

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/sandrolain/sdt/internal/agentconfig"
)

func TestCoordinatorScopeFromPlanSnapshotUsesFirstPendingPhase(t *testing.T) {
	snapshot := planSnapshotFixture("ignored", "ignored")
	snapshot.Items = []agentconfig.PlanSnapshotItem{
		{ID: agentconfig.PlanSnapshotItemID("project-a", "group-a", "context/plan/p.md", "c1"), Source: "context/plan/p.md", ChecklistID: "c1", Phase: "1", Text: "First pending", Status: "todo"},
		{ID: agentconfig.PlanSnapshotItemID("project-a", "group-a", "context/plan/p.md", "c2"), Source: "context/plan/p.md", ChecklistID: "c2", Phase: "1", Text: "Already active", Status: "wip"},
		{ID: agentconfig.PlanSnapshotItemID("project-a", "group-a", "context/plan/p.md", "c3"), Source: "context/plan/p.md", ChecklistID: "c3", Phase: "2", Text: "Later phase", Status: "todo"},
	}
	scope, err := CoordinatorScopeFromPlanSnapshot(snapshot, []string{"backend"})
	if err != nil {
		t.Fatal(err)
	}
	if scope.Plan != snapshot.Source.Plan || scope.Phase != "Phase 1" || scope.Revision != snapshot.Source.Revision {
		t.Fatalf("unexpected scope identity: %+v", scope)
	}
	if len(scope.Items) != 1 || scope.Items["c1"].Brief != "First pending" || len(scope.Items["c1"].Roles) != 1 || scope.Items["c1"].Roles[0] != "backend" {
		t.Fatalf("unexpected first-phase items: %+v", scope.Items)
	}
}

func TestMaterializeCoordinatorSnapshotBindsReadOnlyContextToRevision(t *testing.T) {
	root := t.TempDir()
	snapshot := planSnapshotFixture("approved plan", "ignored")
	for _, entry := range []struct{ path, text string }{
		{"context/instructions/development.md", "development instructions"},
		{".agents/skills/reviewer/SKILL.md", "review skill"},
	} {
		content := []byte(entry.text)
		digest := sha256.Sum256(content)
		snapshot.GuidanceFiles = append(snapshot.GuidanceFiles, agentconfig.PlanSnapshotFile{Path: entry.path, SHA256: hex.EncodeToString(digest[:]), Content: content})
	}
	snapshot.Source.Revision = agentconfig.PlanSnapshotRevision(snapshot.Source.Project, snapshot.Source.Group, snapshot.Source.Plan, snapshot.Files, snapshot.GuidanceFiles)
	path, err := MaterializeCoordinatorSnapshot(root, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := removeCoordinatorSnapshotStaging(path); err != nil {
			t.Error(err)
		}
	})
	if filepath.Base(path) == "" {
		t.Fatal("snapshot path has no revision")
	}
	for _, relative := range []string{"context/plan/p.md", "AGENTS.md", "context/instructions/development.md", ".agents/skills/reviewer/SKILL.md"} {
		info, err := os.Stat(filepath.Join(path, filepath.FromSlash(relative)))
		if err != nil {
			t.Fatalf("snapshot file %s: %v", relative, err)
		}
		if info.Mode().Perm()&0o222 != 0 {
			t.Fatalf("snapshot file %s is writable: %v", relative, info.Mode().Perm())
		}
	}
	second, err := MaterializeCoordinatorSnapshot(root, snapshot)
	if err != nil || second != path {
		t.Fatalf("repeat materialization = %q, %v; want %q", second, err, path)
	}
	file := filepath.Join(path, "AGENTS.md")
	if err := os.Chmod(file, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := MaterializeCoordinatorSnapshot(root, snapshot); err == nil {
		t.Fatal("expected modified approved context to be rejected")
	}
}

func TestCoordinatorScopeFromPlanSnapshotRequiresRolesAndRejectsDuplicateIDs(t *testing.T) {
	snapshot := planSnapshotFixture("ignored", "ignored")
	empty, err := CoordinatorScopeFromPlanSnapshot(snapshot, nil)
	if err != nil || len(empty.Items) != 0 {
		t.Fatalf("scope without roles = %+v, %v", empty, err)
	}
	snapshot.Items = append(snapshot.Items, snapshot.Items[0])
	if _, err := CoordinatorScopeFromPlanSnapshot(snapshot, []string{"backend"}); err == nil {
		t.Fatal("expected duplicate checklist IDs to be rejected")
	}
}
