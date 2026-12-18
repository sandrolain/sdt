package cmd

import (
	"slices"
	"testing"
)

func TestLearnCoursePackagesListsConceptsWithAPackage(t *testing.T) {
	runInIsolatedTempDir(t)
	writeLearningDoc(t, "context/teaching/architecture/x.md", "---\nkind: teaching\n---\n")
	members := []learnCourseMember{
		{ID: "themes/t", Members: []string{"architecture/x", "architecture/y", "../x"}},
		{ID: "architecture/x"},
	}
	if got := learnCoursePackages(members); !slices.Equal(got, []string{"architecture/x"}) {
		t.Errorf("packages = %v", got)
	}
}
