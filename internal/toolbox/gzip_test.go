package toolbox

import (
	"bytes"
	"compress/gzip"
	"io"
	"testing"
)

func TestGzipRoundTrip(t *testing.T) {
	input := []byte("standalone gzip input")
	compressed := execute(t, gzipCmd, input)
	r, err := gzip.NewReader(bytes.NewReader(compressed))
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, input) {
		t.Fatalf("round trip = %q, want %q", got, input)
	}
	if got := execute(t, gunzipCmd, compressed); !bytes.Equal(got, input) {
		t.Fatalf("gunzip = %q, want %q", got, input)
	}
}
