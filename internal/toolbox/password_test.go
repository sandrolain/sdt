package toolbox

import (
	"strings"
	"testing"
)

func TestPasswordCommandHonorsCountAndLength(t *testing.T) {
	got := string(execute(t, passwordCmd, nil, "--number", "2", "--length", "12"))
	passwords := strings.Split(got, "\n")
	if len(passwords) != 2 {
		t.Fatalf("generated %d passwords, want 2", len(passwords))
	}
	for i, password := range passwords {
		if len(password) != 12 {
			t.Errorf("password %d length = %d, want 12", i, len(password))
		}
	}
}
