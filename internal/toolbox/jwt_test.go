package toolbox

import (
	"encoding/base64"
	"testing"
)

func TestJWTParseAndClaims(t *testing.T) {
	encode := func(value string) string { return base64.RawURLEncoding.EncodeToString([]byte(value)) }
	token := encode(`{"alg":"none"}`) + "." + encode(`{"sub":"tester"}`) + ".signature"
	if got := string(execute(t, jwtClaimsCmd, []byte(token))); got != `{"sub":"tester"}` {
		t.Fatalf("claims = %q", got)
	}
	if got := string(execute(t, jwtParseCmd, []byte(token))); got != "HEAD:\n\n{\"alg\":\"none\"}\n\nCLAIMS:\n\n{\"sub\":\"tester\"}\n\nSIGNATURE:\n\nsignature" {
		t.Fatalf("parse = %q", got)
	}
}
