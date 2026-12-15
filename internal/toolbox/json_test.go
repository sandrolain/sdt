package toolbox

import (
	"bytes"
	"testing"
)

func TestJSONCommands(t *testing.T) {
	if got := execute(t, jsonPrettyCmd, []byte(`{"a":1}`)); !bytes.Equal(got, []byte("{\n  \"a\": 1\n}")) {
		t.Fatalf("pretty = %q", got)
	}
	if got := execute(t, jsonMinifyCmd, []byte("{ \"a\" : 1 }")); string(got) != `{"a":1}` {
		t.Fatalf("minify = %q", got)
	}
	if got := execute(t, jsonValidCmd, []byte(`{"a":1}`)); string(got) != `{"a":1}` {
		t.Fatalf("valid = %q", got)
	}
}
