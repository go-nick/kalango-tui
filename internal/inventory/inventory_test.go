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

// zypper's own list of updates, as list-updates --xmlout gives it
func TestParseUpdates(t *testing.T) {
	got, err := parseUpdates([]byte(`<?xml version='1.0'?>
<stream>
<message type="info">Loading repository data...</message>
<update-status version="0.6">
<update-list>
<update kind="package" name="MozillaFirefox" edition="161.0-1.1" arch="x86_64" edition-old="158.0.1-1.1"><summary>Mozilla Firefox</summary><source url="https://download.opensuse.org/tumbleweed/repo/oss" alias="repo-oss"/></update>
</update-list>
</update-status>
</stream>`))
	if err != nil || len(got) != 1 || got["MozillaFirefox"] != "161.0-1.1" {
		t.Fatalf("got %v, %v", got, err)
	}
	// Nothing to update
	if got, err := parseUpdates([]byte(`<stream><update-status version="0.6"><update-list></update-list></update-status></stream>`)); err != nil || len(got) != 0 {
		t.Fatalf("got %v, %v", got, err)
	}
}
