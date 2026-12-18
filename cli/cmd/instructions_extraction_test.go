package cmd

import (
	"strings"
	"testing"

	"github.com/sandrolain/sdt/internal/contextteaching"
)

// TestOneReadingExtractionContract pins the contract that one reading yields
// pages and matter: the worker packet, the orchestrator steps, the counters and
// the closed matter vocabulary the audit reads.
func TestOneReadingExtractionContract(t *testing.T) {
	wants := map[string]struct {
		body  string
		wants []string
	}{
		"distillation": {instrDistillationTemplate, []string{
			"`concepts[]`", "`matter[]`", "`cases[]`", "`seeds[]`", "`declaration`", "`partial`",
			"transforms with the source in view", "A second read to recover",
		}},
		"ingestion": {instrIngestionTemplate, []string{
			"Read each source **once**", "sdt context teaching claims <concept>", "--matter <file>",
			"matter: example=<n>", "unpackaged=<n>",
		}},
	}
	for name, tc := range wants {
		flat := strings.Join(strings.Fields(tc.body), " ")
		for _, want := range tc.wants {
			if !strings.Contains(flat, want) {
				t.Errorf("%s is missing %q", name, want)
			}
		}
	}
	for _, kind := range contextteaching.MatterKinds {
		for name, body := range map[string]string{"distillation": instrDistillationTemplate, "wiki": instrWikiTemplate} {
			if !strings.Contains(body, "`"+kind+"`") && !strings.Contains(body, "    "+kind+": ") {
				t.Errorf("%s does not name the matter kind %q", name, kind)
			}
		}
		if !strings.Contains(instrIngestionTemplate, " "+kind+"=<n>") {
			t.Errorf("the receipt block has no counter for %q", kind)
		}
	}
}
