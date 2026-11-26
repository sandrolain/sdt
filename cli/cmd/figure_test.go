//go:build !wasm

package cmd

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sandrolain/sdt/internal/figure"
)

// The figure verb's cobra layer: the extraction core lives in internal/figure
// with its own tests; here the command resolves paths, writes the tree and
// reports, on a minimal EPUB fixture shaped like the real books.

const figureContainerXML = `<?xml version="1.0" encoding="UTF-8"?>
<container version="1.0" xmlns="urn:oasis:names:tc:opendocument:xmlns:container">
<rootfiles><rootfile full-path="OEBPS/content.opf" media-type="application/oebps-package+xml"/></rootfiles>
</container>`

const figureOPF = `<?xml version="1.0" encoding="UTF-8"?>
<package xmlns="http://www.idpf.org/2007/opf" version="3.0" unique-identifier="id">
<manifest><item id="ch1" href="ch01.xhtml" media-type="application/xhtml+xml"/></manifest>
<spine><itemref idref="ch1"/></spine>
</package>`

func writeFigureFixture(t *testing.T, dir string) (epub, converted string) {
	return writeFigureFixtureContent(t, dir,
		"[Figure 1-1](#a)\n\n###### Figure 1-1. Some diagram\n",
		`<html><body><img src="assets/f1.png" alt="Some diagram"/></body></html>`)
}

func writeFigureFixtureContent(t *testing.T, dir, markdown, chapterXHTML string) (epub, converted string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, f := range []struct{ name, body string }{
		{"META-INF/container.xml", figureContainerXML},
		{"OEBPS/content.opf", figureOPF},
		{"OEBPS/ch01.xhtml", chapterXHTML},
		{"OEBPS/assets/f1.png", "\x89PNG0000"},
		{"OEBPS/assets/f2.png", "\x89PNG0000"},
	} {
		w, err := zw.Create(f.name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(f.body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	epub = filepath.Join(dir, "fixturebook.epub")
	if err := os.WriteFile(epub, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	converted = filepath.Join(dir, "fixturebook.md")
	if err := os.WriteFile(converted, []byte(markdown), 0o644); err != nil {
		t.Fatal(err)
	}
	return epub, converted
}

func TestFigureExtractTextAndJSONAnomalyTotalsAgree(t *testing.T) {
	dir := t.TempDir()
	md := "[Figure 1-1](#a)\n\n###### Figure 1-1. Matched\n\n" +
		"[Figure 1-1](#b)\n\n###### Figure 1-1. Matched\n\n" +
		"[Figure 1-2](#c)\n\n###### Figure 1-2. Empty alt fallback\n"
	epub, converted := writeFigureFixtureContent(t, dir, md,
		`<html><body><img src="assets/f1.png" alt="Matched"/><img src="assets/f2.png" alt=""/></body></html>`)
	want := "source: 2 image(s), 3 caption occurrence(s); anomalies: 1 duplicate caption(s), 1 empty-alt image(s)"

	textOut := execute(t, figureExtractCmd, nil, epub, "--out", filepath.Join(dir, "text"), "--converted", converted)
	if !strings.Contains(string(textOut), want) {
		t.Fatalf("text output missing %q: %s", want, textOut)
	}

	jsonOut := execute(t, figureExtractCmd, nil, epub, "--out", filepath.Join(dir, "json"), "--converted", converted, "--format", "json")
	var result figure.Result
	if err := json.Unmarshal(jsonOut, &result); err != nil {
		t.Fatalf("json output is invalid: %v", err)
	}
	if result.Counts.Images != 2 || result.Counts.CaptionOccurrences != 3 || result.Counts.DuplicateCaptions != 1 || result.Counts.EmptyAltImages != 1 {
		t.Errorf("json input counts = %+v", result.Counts)
	}
}

func TestFigureExtractCommandExtracts(t *testing.T) {
	dir := t.TempDir()
	epub, converted := writeFigureFixture(t, dir)
	out := filepath.Join(dir, "assets")

	got := execute(t, figureExtractCmd, nil, epub, "--out", out, "--converted", converted)
	for _, want := range []string{
		"source: 1 image(s), 1 caption occurrence(s); anomalies: 0 duplicate caption(s), 0 empty-alt image(s)",
		"figures: 1 mapped, 0 unmapped, 0 captions without image",
		"manifest:",
	} {
		if !strings.Contains(string(got), want) {
			t.Errorf("output missing %q: %s", want, got)
		}
	}
	manifest := filepath.Join(out, "fixturebook", "manifest.json")
	data, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatalf("manifest not written: %v", err)
	}
	if !strings.Contains(string(data), `"file": "figure-1-1.png"`) {
		t.Errorf("manifest = %s", data)
	}
	if strings.Contains(string(data), `"counts"`) {
		t.Error("diagnostic counts leaked into the manifest schema")
	}
	if _, err := os.Stat(filepath.Join(out, "fixturebook", "figure-1-1.png")); err != nil {
		t.Errorf("image not written: %v", err)
	}
}

func TestFigureExtractMissingEPUBFails(t *testing.T) {
	captureLogs(t)
	dir := t.TempDir()
	shouldExitWithCode(t, 1, func() string {
		execute(t, figureExtractCmd, nil, filepath.Join(dir, "missing.epub"), "--out", dir)
		return ""
	})
}

func TestFigureExtractJSONReport(t *testing.T) {
	dir := t.TempDir()
	epub, converted := writeFigureFixture(t, dir)
	out := filepath.Join(dir, "assets")

	got := execute(t, figureExtractCmd, nil, epub, "--out", out, "--converted", converted, "--format", "json")
	for _, want := range []string{`"counts"`, `"found": 1`, `"placed": 1`, `"dropped": 0`} {
		if !strings.Contains(string(got), want) {
			t.Errorf("json output missing %s: %s", want, got)
		}
	}
	var result figure.Result
	if err := json.Unmarshal(got, &result); err != nil {
		t.Fatalf("json output is invalid: %v", err)
	}
	if result.Counts.Images != 1 || result.Counts.CaptionOccurrences != 1 || result.Counts.DuplicateCaptions != 0 || result.Counts.EmptyAltImages != 0 {
		t.Errorf("json input counts = %+v", result.Counts)
	}
}
