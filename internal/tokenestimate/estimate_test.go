package tokenestimate

import "testing"

func TestCountFamiliesAndResolveFallback(t *testing.T) {
	text := "Hello, world!"
	cl100k := Count(text, FamilyCL100K)
	if cl100k == 0 {
		t.Fatal("cl100k estimate is empty")
	}
	if Count(text, FamilyP50K) == 0 {
		t.Fatal("p50k estimate is empty")
	}
	if got := Count(text, FamilyLlama); got < cl100k {
		t.Fatalf("llama estimate %d is below cl100k %d", got, cl100k)
	}
	if Count("", FamilyCL100K) != 0 {
		t.Fatal("empty text should have zero tokens")
	}
	if got := ResolveModelFamily("unknown"); got != FamilyCL100K {
		t.Fatalf("unknown model family = %q", got)
	}
}

func TestNoteDisclosesFallback(t *testing.T) {
	if !ModelKnown(DefaultModel) {
		t.Fatal("default model should be registered")
	}
	if got := Note(DefaultModel); got == "" {
		t.Fatal("known model note is empty")
	}
	if got := Note("unknown"); got == "" || got == Note(DefaultModel) {
		t.Fatalf("unknown model note = %q", got)
	}
}
