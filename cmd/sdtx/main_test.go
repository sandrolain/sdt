package main

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

func TestRunExecutesStandaloneVersionCommand(t *testing.T) {
	t.Chdir(t.TempDir())
	t.Setenv("HOME", t.TempDir())
	oldArgs, oldStdout := os.Args, os.Stdout
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Args = []string{"sdtx", "version"}
	os.Stdout = writer
	t.Cleanup(func() {
		os.Args, os.Stdout = oldArgs, oldStdout
	})
	main()
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	output, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	_ = reader.Close()
	if !bytes.Contains(output, []byte("dev")) || !strings.Contains(string(output), "version") {
		t.Fatalf("version output = %q", output)
	}
}
