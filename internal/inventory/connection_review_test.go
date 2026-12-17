package inventory

import (
	"strings"
	"testing"
)

func TestMalformedConnectionDoesNotExposePassword(t *testing.T) {
	_, err := Open("postgres://user:do-not-disclose@[broken", t.TempDir())
	if err == nil || strings.Contains(err.Error(), "do-not-disclose") {
		t.Fatalf("unsafe connection error: %v", err)
	}
}
