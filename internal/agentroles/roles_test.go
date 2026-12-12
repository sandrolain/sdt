package agentroles

import "testing"

func TestContains(t *testing.T) {
	for _, slug := range Slugs() {
		if !Contains(slug) {
			t.Errorf("Contains(%q) = false", slug)
		}
	}
	if Contains("unknown") {
		t.Fatal("Contains accepted an unknown role")
	}
}

func TestSlugsReturnsAnIndependentCopy(t *testing.T) {
	slugs := Slugs()
	if len(slugs) == 0 {
		t.Fatal("Slugs() returned no roles")
	}
	slugs[0] = "changed"
	if Slugs()[0] == "changed" {
		t.Fatal("Slugs exposed its internal role list")
	}
}
