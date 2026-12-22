package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

func TestRunExecutesKnowledgeVersionCommand(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("HOME", t.TempDir())
	oldArgs, oldStdout := os.Args, os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Args = []string{"sdtkb", "version"}
	os.Stdout = writer
	t.Cleanup(func() { os.Args, os.Stdout = oldArgs, oldStdout })
	main()
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	output, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	_ = reader.Close()
	if !strings.Contains(string(output), "dev") || !strings.Contains(string(output), "version") {
		t.Fatalf("version output = %q", output)
	}
}
