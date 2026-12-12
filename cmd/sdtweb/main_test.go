package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

func TestMainUsesBuildMetadataAndPropagatesExitCode(t *testing.T) {
	oldArgs, oldStdout, oldExit := os.Args, os.Stdout, exit
	t.Cleanup(func() {
		os.Args, os.Stdout, exit = oldArgs, oldStdout, oldExit
	})

	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = writer
	os.Args = []string{"sdtweb", "--version"}
	exitCode := -1
	exit = func(code int) { exitCode = code }

	main()
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	os.Stdout = oldStdout
	output, err := io.ReadAll(reader)
	if err != nil {
		t.Fatal(err)
	}
	if err := reader.Close(); err != nil {
		t.Fatal(err)
	}
	if exitCode != 0 {
		t.Fatalf("exit code = %d, want 0", exitCode)
	}
	if !strings.Contains(string(output), "sdtweb version dev") {
		t.Fatalf("version output = %q", output)
	}
}
