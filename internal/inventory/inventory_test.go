package inventory

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestPackageJSON(t *testing.T) {
	out, err := json.Marshal(Package{Name: "quickshell", Version: "0.3.2-1.1", Repo: "kalango", Installed: true, Category: Core})
	if err != nil {
		t.Fatal(err)
	}
	got := string(out)
	for _, want := range []string{`"name":"quickshell"`, `"category":"Core"`, `"installed":true`} {
		if !strings.Contains(got, want) {
			t.Errorf("%s missing from %s", want, got)
		}
	}
	if strings.Contains(got, "installTime") {
		t.Errorf("an unset install time should be left out: %s", got)
	}
}

func TestParseCategory(t *testing.T) {
	if c, ok := ParseCategory("extras"); !ok || c != Extras {
		t.Fatalf("got %v %v", c, ok)
	}
	if _, ok := ParseCategory("nope"); ok {
		t.Fatal("unknown names should fail")
	}
}
