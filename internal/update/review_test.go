package update

import (
	"strings"
	"testing"

	"github.com/go-nick/kalango-tui/internal/inventory"
)

func TestReview(t *testing.T) {
	inv := &inventory.Inventory{Packages: []inventory.Package{
		{Name: "bitwarden", Installed: true, UserInstalled: true, Category: inventory.Extras, Vendor: "Bitwarden Inc. <hello@bitwarden.com>", Repo: "none: installed from a file, or dropped by openSUSE"},
		{Name: "libjxl0_12", Installed: true, Category: inventory.Base, Vendor: "openSUSE", Repo: "none for this version; Main Repository (OSS) has 0.12.9"},
		{Name: "kinit", Installed: true, Category: inventory.Base, Vendor: "openSUSE", Repo: "none: installed from a file, or dropped by openSUSE"},
		{Name: "quickshell", Installed: true, Category: inventory.Core, Repo: "kalango"},
	}}
	p := &Preview{
		Remove:  []Change{{Name: "bitwarden"}, {Name: "libjxl0_12"}, {Name: "kinit"}, {Name: "quickshell"}, {Name: "mystery"}},
		Install: []Change{{Name: "libjxl0_13", New: "0.13.0-1.1"}, {Name: "kernel-default", New: "7.3.7-1.1"}},
	}
	got := map[string]Finding{}
	for _, f := range Review(p, inv) {
		got[f.Package] = f
	}

	bw := got["bitwarden"]
	if bw.Level != Warn || bw.Risk != "removes an app you installed yourself" ||
		!strings.Contains(bw.Why, "you installed it yourself") || !strings.Contains(bw.Why, "installed from a file (vendor Bitwarden Inc.") ||
		!strings.Contains(bw.Suggest, "lock") {
		t.Errorf("bitwarden: %+v", bw)
	}
	if strings.Contains(bw.Why, "openSUSE no longer ships") {
		t.Errorf("bitwarden isn't openSUSE's: %+v", bw)
	}
	if f := got["libjxl0_12"]; f.Level != Expected || f.Risk != "replaced by libjxl0_13" {
		t.Errorf("libjxl: %+v", f)
	}
	if f := got["kinit"]; f.Level != Info || !strings.Contains(f.Why, "openSUSE no longer ships it") || !strings.Contains(f.Why, "dependency") {
		t.Errorf("kinit: %+v", f)
	}
	if f := got["quickshell"]; f.Level != Warn || !strings.Contains(f.Why, "not something zypper says") {
		t.Errorf("quickshell: %+v", f)
	}
	if f := got["mystery"]; f.Why != "zypper doesn't say why" {
		t.Errorf("unknown package should admit it: %+v", f)
	}
	if f := got["kernel-default"]; f.Level != Info || !strings.Contains(f.Suggest, "restart") {
		t.Errorf("kernel: %+v", f)
	}
}

func TestStem(t *testing.T) {
	for in, want := range map[string]string{"libjxl0_12": "libjxl", "libpoppler165": "libpoppler", "libplist-2_0-4": "libplist", "kinit": "kinit"} {
		if got := stem(in); got != want {
			t.Errorf("stem(%q) = %q, want %q", in, got, want)
		}
	}
}
