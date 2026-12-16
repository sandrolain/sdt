//go:build !wasm

package cmd

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sandrolain/sdt/internal/learn"
	"github.com/sandrolain/sdt/internal/materialpackage"
)

func TestKnowledgeMutationParity(t *testing.T) {
	base := runInTempDir(t)
	originalExit := exit
	t.Cleanup(func() { exit = originalExit })
	stubContextNow(t, time.Date(2026, 10, 13, 9, 0, 0, 0, time.UTC))
	t.Cleanup(func() {
		rootCmd.SetOut(nil)
		rootCmd.SetErr(nil)
	})
	type result struct {
		ingestOutput, manifest, recordOutput, state string
		packageFiles                                map[string]string
		packageExit                                 int
	}
	var results []result
	for _, name := range []string{"legacy", "knowledge"} {
		dir := filepath.Join(base, name)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chdir(dir); err != nil {
			t.Fatal(err)
		}
		ensureTestProject(t)
		root := rootCmd
		if name == "knowledge" {
			root = NewKnowledgeRoot(KnowledgeDependencies{})
		}
		writeCtxDoc(t, "context/ingestion/paper.md", "# Paper\n")
		r := result{}
		r.ingestOutput = executeKnowledgeRoot(t, root, "context", "ingest", "list", "--write", "--format", "json")
		data, err := os.ReadFile(filepath.Join("context/ingestion", ingestManifestName))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(string(data), "\n") {
			if !strings.HasPrefix(line, "generated:") {
				r.manifest += line + "\n"
			}
		}

		learnV2Fixture(t)
		r.recordOutput = executeKnowledgeRoot(t, root, "learn", "record", "--concept", "architecture/v2", "--item", "v-1", "--grade", "correct", "--format", "json")
		data, err = os.ReadFile(learn.Path("."))
		if err != nil {
			t.Fatal(err)
		}
		r.state = string(data)

		writeCourseConcept(t, "architecture/a")
		theme := writeCourseLevel(t, learnCourseTheme, "themes/metrics", []string{"architecture/a"})
		syllabus := writeCourseLevel(t, learnCourseSyllabus, "syllabi/course", []string{"themes/metrics"})
		for _, path := range []string{theme, syllabus, learnLessonPath("architecture/a"), learnAssessmentPath("architecture/a")} {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			data = bytes.Replace(data, []byte("---\n"), []byte("---\nprivacy: none\n"), 1)
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		oldExit := exit
		exit = func(code int) { r.packageExit = code }
		archive := executeKnowledgeRoot(t, root, "material", "package", "export", "syllabi/course", "--target", "personal", "--include-decks=false")
		exit = oldExit
		r.packageFiles = knowledgePackageContents(t, []byte(archive))
		results = append(results, r)
	}
	if !reflect.DeepEqual(results[0], results[1]) {
		t.Fatalf("legacy and knowledge mutations differ: ingest=%t manifest=%t record=%t state=%t package=%t exit=%v",
			results[0].ingestOutput == results[1].ingestOutput, results[0].manifest == results[1].manifest,
			results[0].recordOutput == results[1].recordOutput, results[0].state == results[1].state,
			reflect.DeepEqual(results[0].packageFiles, results[1].packageFiles), []int{results[0].packageExit, results[1].packageExit})
	}
}

func knowledgePackageContents(t *testing.T, data []byte) map[string]string {
	t.Helper()
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("read exported package: %v", err)
	}
	files := make(map[string]string)
	for _, file := range z.File {
		reader, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(reader)
		_ = reader.Close()
		if err != nil {
			t.Fatal(err)
		}
		if file.Name == materialpackage.ManifestPath {
			var manifest map[string]any
			if err := json.Unmarshal(content, &manifest); err != nil {
				t.Fatal(err)
			}
			delete(manifest, "generated_at")
			content, err = json.Marshal(manifest)
			if err != nil {
				t.Fatal(err)
			}
		}
		files[file.Name] = string(content)
	}
	return files
}
