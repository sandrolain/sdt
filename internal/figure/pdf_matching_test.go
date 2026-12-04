package figure

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestPDFContiguousPagesUsesDecreasingCaptionPrefixes(t *testing.T) {
	caption := strings.Repeat("a", 50)
	for _, cut := range []int{50, 40, 24, 12} {
		t.Run(fmt.Sprintf("prefix-%d", cut), func(t *testing.T) {
			pages := pdfContiguousPages(caption, []int{1}, map[int]string{1: strings.Repeat("a", cut)})
			if !reflect.DeepEqual(pages, []int{1}) {
				t.Fatalf("matched pages = %v, want [1] for prefix length %d", pages, cut)
			}
		})
	}
	if pages := pdfContiguousPages("caption", []int{1}, map[int]string{1: "unrelated"}); len(pages) != 0 {
		t.Fatalf("unmatched pages = %v, want none", pages)
	}
}

func TestPDFWordScoringFallbackAndMinimumEvidence(t *testing.T) {
	caption := "Figure 2-1. Quantum Transit Atlas Design"
	pages := map[int]string{
		1: "figure21 quantum ... transit ... atlas ... design",
		2: "figure21 quantum ... transit ... design",
	}
	if got := pdfWordScoredPages(caption, []int{1, 2}, pages); !reflect.DeepEqual(got, []int{1}) {
		t.Fatalf("word-scored pages = %v, want [1]", got)
	}
	if got := pdfWordScoredPages("Figure 2-1. Arc Map", []int{1}, pages); len(got) != 0 {
		t.Fatalf("short-word pages = %v, want none", got)
	}
	if got := pdfWords("Longer figure Map 22"); !reflect.DeepEqual(got, []string{"longer", "figure", "map", "22"}) {
		t.Fatalf("words = %v", got)
	}
}

func TestPDFConfirmPagePrefersImageAndRejectsAmbiguity(t *testing.T) {
	caption := "Figure 1-1. Advanced Systems Diagram"
	pageText := pdfNorm(caption)
	if page, ok := pdfConfirmPage("1-1", []int{1, 2}, caption,
		map[int]string{1: pageText, 2: pageText}, map[int][]rawImage{2: {{}}}); !ok || page != 2 {
		t.Fatalf("confirmed page = %d, %v; want image page 2", page, ok)
	}
	if page, ok := pdfConfirmPage("1-1", []int{1, 2}, caption,
		map[int]string{1: pageText, 2: pageText}, nil); ok {
		t.Fatalf("ambiguous page = %d, %v; want unconfirmed", page, ok)
	}
	if page, ok := pdfConfirmPage("1-1", []int{1}, "Figure 1-1. Quantum Transit Atlas Design",
		map[int]string{1: "figure11 quantum ... transit ... atlas ... design"}, nil); !ok || page != 1 {
		t.Fatalf("word-scored page = %d, %v; want page 1", page, ok)
	}
}

func TestPDFPagesWithImages(t *testing.T) {
	got := pdfPagesWithImages([]int{1, 2, 3}, map[int][]rawImage{2: {{}}})
	if !reflect.DeepEqual(got, []int{2}) {
		t.Fatalf("pages with images = %v, want [2]", got)
	}
}
