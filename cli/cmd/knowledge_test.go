package cmd

import (
	"bytes"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestKnowledgeRootInventory(t *testing.T) {
	root := NewKnowledgeRoot(KnowledgeDependencies{})
	if root.Name() != "sdtkb" {
		t.Fatalf("root name = %q", root.Name())
	}
	want := []string{"chunk", "context", "learn", "material", "research", "schema", "search", "version"}
	got := make([]string, 0, len(root.Commands()))
	for _, command := range root.Commands() {
		got = append(got, command.Name())
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("root commands = %v, want %v", got, want)
	}

	context, _, err := root.Find([]string{"context"})
	if err != nil {
		t.Fatal(err)
	}
	got = got[:0]
	for _, command := range context.Commands() {
		got = append(got, command.Name())
	}
	slices.Sort(got)
	if !slices.Equal(got, []string{"ingest", "teaching", "wiki"}) {
		t.Fatalf("context commands = %v, want ingest, teaching and wiki", got)
	}

	research, _, err := root.Find([]string{"research"})
	if err != nil {
		t.Fatal(err)
	}
	got = got[:0]
	for _, command := range research.Commands() {
		got = append(got, command.Name())
	}
	slices.Sort(got)
	want = []string{"archive", "fetch", "init", "inspect", "populate-wiki", "resume", "search", "synthesize", "verify"}
	if !slices.Equal(got, want) {
		t.Fatalf("research commands = %v, want %v", got, want)
	}

	if _, _, err := rootCmd.Find([]string{"context", "ingest"}); err != nil {
		t.Fatalf("legacy ingestion route missing: %v", err)
	}
	if _, _, err := rootCmd.Find([]string{"research", "populate-wiki"}); err != nil {
		t.Fatalf("legacy research route missing: %v", err)
	}

	for _, paths := range [][2][]string{
		{{"chunk"}, {"chunk"}},
		{{"learn"}, {"learn"}},
		{{"material"}, {"material"}},
		{{"research"}, {"research"}},
		{{"context", "wiki"}, {"context", "wiki"}},
		{{"context", "ingest"}, {"context", "ingest"}},
	} {
		legacy, _, legacyErr := rootCmd.Find(paths[0])
		knowledge, _, knowledgeErr := root.Find(paths[1])
		if legacyErr != nil || knowledgeErr != nil {
			t.Fatalf("find command trees %v: legacy=%v knowledge=%v", paths, legacyErr, knowledgeErr)
		}
		if got, want := commandNames(knowledge), commandNames(legacy); !slices.Equal(got, want) {
			t.Errorf("%s child commands = %v, legacy has %v", knowledge.CommandPath(), got, want)
		}
		assertSharedCommandHandlers(t, legacy, knowledge)
	}
}

func TestKnowledgeRootUsesInjectedDependencies(t *testing.T) {
	var stdin bytes.Buffer
	var stdout, stderr bytes.Buffer
	root := NewKnowledgeRoot(KnowledgeDependencies{
		Stdin: &stdin, Stdout: &stdout, Stderr: &stderr,
		ResolveProjectRoot: func() (string, error) { return "/selected/project", nil },
	})
	if root.InOrStdin() != &stdin || root.OutOrStdout() != &stdout || root.ErrOrStderr() != &stderr {
		t.Fatal("knowledge root did not retain injected I/O streams")
	}
	resolved, err := resolveProjectRoot(root)
	if err != nil || resolved != "/selected/project" {
		t.Fatalf("resolved project root = %q, err=%v", resolved, err)
	}
}

func assertSharedCommandHandlers(t *testing.T, legacy, knowledge *cobra.Command) {
	t.Helper()
	if legacy.Run != nil && (knowledge.Run == nil || reflect.ValueOf(legacy.Run).Pointer() != reflect.ValueOf(knowledge.Run).Pointer()) {
		t.Errorf("%s does not share the legacy Run handler", knowledge.CommandPath())
	}
	if legacy.RunE != nil && (knowledge.RunE == nil || reflect.ValueOf(legacy.RunE).Pointer() != reflect.ValueOf(knowledge.RunE).Pointer()) {
		t.Errorf("%s does not share the legacy RunE handler", knowledge.CommandPath())
	}
	for _, child := range legacy.Commands() {
		other, _, err := knowledge.Find([]string{child.Name()})
		if err != nil {
			t.Errorf("%s is missing from knowledge tree: %v", child.Name(), err)
			continue
		}
		assertSharedCommandHandlers(t, child, other)
	}
}

func TestKnowledgeSearchDefaultsToKnowledgeKinds(t *testing.T) {
	want := []string{ctxTypeWiki, ctxTypeSource, ctxTypeLesson, ctxTypeAssessment, ctxTypeTheme, ctxTypeSyllabus}
	got := knowledgeDefaultSearchKinds()
	if !slices.Equal(got, want) {
		t.Fatalf("knowledge search kinds = %v, want %v", got, want)
	}
}

func TestKnowledgeSearchFiltersMixedProjectAndKnowledgeKinds(t *testing.T) {
	runInTempDir(t)
	ensureTestProject(t)
	writeCtxDoc(t, "context/wiki/concept.md", "---\nkind: wiki\nid: concept\ntitle: Concept\nsummary: Knowledge entry\nstatus: active\n---\n\nsdtkbscopetoken\n")
	writeCtxDoc(t, "context/learning/lesson.md", "---\nkind: lesson\ntitle: Lesson\nsummary: Learning entry\nstatus: active\n---\n\nsdtkbscopetoken\n")
	writeCtxDoc(t, "context/wiki/draft.md", "---\nkind: wiki\nid: draft\ntitle: Draft\nsummary: Knowledge draft\nstatus: draft\n---\n\nsdtkbscopetoken\n")
	writeCtxDoc(t, "context/wiki/old.md", "---\nkind: wiki\nid: old\ntitle: Old\nsummary: Knowledge archive\nstatus: archived\n---\n\nsdtkbscopetoken\n")
	writeCtxDoc(t, "context/analysis/project.md", "---\nkind: analysis\ntitle: Project analysis\nsummary: Project entry\nstatus: active\n---\n\nsdtkbscopetoken\n")
	ctxSearchIndex = nil
	root := NewKnowledgeRoot(KnowledgeDependencies{})
	_, _, err := root.Find([]string{"search"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { ctxSearchIndex = nil }()
	got := executeKnowledgeRoot(t, root, "search", "sdtkbscopetoken")
	if !strings.Contains(got, "context/wiki/concept.md") || !strings.Contains(got, "context/learning/lesson.md") {
		t.Fatalf("knowledge search missed knowledge kinds:\n%s", got)
	}
	if !strings.Contains(got, "context/wiki/draft.md") || strings.Contains(got, "context/wiki/old.md") {
		t.Fatalf("knowledge search must find drafts and hide archived pages:\n%s", got)
	}
	if strings.Contains(got, "context/analysis/project.md") {
		t.Fatalf("knowledge search included a project analysis by default:\n%s", got)
	}

	ctxSearchIndex = nil
	explicit := executeKnowledgeRoot(t, root, "search", "sdtkbscopetoken", "--type", "analysis")
	if !strings.Contains(explicit, "context/analysis/project.md") || strings.Contains(explicit, "context/wiki/concept.md") {
		t.Fatalf("explicit --type did not narrow knowledge search:\n%s", explicit)
	}
}

func executeKnowledgeRoot(t *testing.T, root *cobra.Command, args ...string) string {
	t.Helper()
	resetCmdFlags(root)
	var output, stderr bytes.Buffer
	root.SetOut(&output)
	root.SetErr(&stderr)
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		t.Fatalf("knowledge root execute: %v\nstderr: %s", err, stderr.String())
	}
	return output.String()
}

func TestKnowledgeProjectCommandClassification(t *testing.T) {
	for _, command := range []string{"context wiki glossary", "context ingest list", "context search", "learn status", "material status", "research inspect", "search architecture"} {
		if !isKnowledgeProjectCommand(command) {
			t.Errorf("%q is not classified as project-rooted knowledge work", command)
		}
	}
	for _, command := range []string{"chunk search artifact query", "context list", "read", "schema search"} {
		if isKnowledgeProjectCommand(command) {
			t.Errorf("%q should keep its invocation directory", command)
		}
	}
}

func commandNames(command *cobra.Command) []string {
	names := make([]string, 0, len(command.Commands()))
	for _, child := range command.Commands() {
		names = append(names, child.Name())
	}
	slices.Sort(names)
	return names
}
