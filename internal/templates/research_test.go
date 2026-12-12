package templates

import (
	"strings"
	"testing"
)

// TestResearchTemplateEditorialContract pins the populate-wiki correction: the
// generated contract names the gated archive verb, makes populate-wiki
// read-only and states that the CLI never writes a wiki page.
func TestResearchTemplateEditorialContract(t *testing.T) {
	data, err := templatesFS.ReadFile("instructions/research.md.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	for _, want := range []string{
		"sdt research archive",
		"read-only",
		"The CLI never writes a `context/wiki/` page",
		"Wiki population is agent editorial work",
		"context/.refs/web/research/<YYYYMMDD-HHMMSS>-<research-objective>/",
		"A validated `archive_dir` already in the manifest",
		"including legacy `refs/<timestamp-objective>/` paths",
	} {
		if !strings.Contains(s, want) {
			t.Errorf("research.md.tmpl missing %q", want)
		}
	}

	for _, removed := range []string{
		"populate-wiki --apply",
		"one page per verified",
		"Promoted from research",
	} {
		if strings.Contains(s, removed) {
			t.Errorf("research.md.tmpl still carries the removed auto-write text %q", removed)
		}
	}
}

func TestArchiveRouteTemplates(t *testing.T) {
	tests := []struct {
		name string
		body string
		want []string
	}{
		{
			name: "sources",
			body: Must("instructions/sources.md.tmpl", nil, nil),
			want: []string{
				"context/.refs/web/<topic>/",
				"context/.refs/web/research/<timestamp-objective>/",
				"context/.refs/packages/<topic>/",
				"context/.refs/files/<topic>/",
				"context/.refs/_repositories/<host>/<owner>/<repo>/<revision>/",
				"context/.refs/ingestion/<stored-name>",
				"That route takes precedence",
				"context/.refs/converted/",
				"context/.refs/reference/",
			},
		},
		{
			name: "ingestion",
			body: Must("instructions/ingestion.md.tmpl", nil, nil),
			want: []string{
				"context/.refs/ingestion/",
				"context/.refs/web/<topic>/",
				"when archived; direct captures use",
			},
		},
		{
			name: "development",
			body: Must("instructions/development.md.tmpl", nil, nil),
			want: []string{
				"context/.refs/web/<lib>/",
				"context/.refs/packages/<topic>/",
				"context/.refs/files/<topic>/",
				"context/.refs/_repositories/<host>/<owner>/<repo>/<revision>/",
			},
		},
		{
			name: "ingestion skill",
			body: Must("skills/sdt-ingestion/SKILL.md.tmpl", nil, nil),
			want: []string{"context/.refs/ingestion/"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, want := range tt.want {
				if !strings.Contains(tt.body, want) {
					t.Errorf("template missing %q", want)
				}
			}
		})
	}
}
