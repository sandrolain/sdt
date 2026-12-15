package cmd

import "github.com/sandrolain/sdt/internal/diffutil"

func unifiedDiff(aName, bName string, aLines, bLines []string, context int) string {
	return diffutil.Unified(aName, bName, aLines, bLines, context)
}
