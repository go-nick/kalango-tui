package update

import (
	"strings"
	"testing"
)

func TestParseSummary(t *testing.T) {
	xml := `<?xml version='1.0'?>
<stream>
<message type="info">Loading repository data...</message>
<install-summary download-size="1048576" space-usage-diff="0" space-usage-installed="0" space-usage-removed="0" packages-to-change="3" need-restart="false" need-reboot="true">
<to-upgrade>
<solvable status="installed" kind="package" name="kwin6" edition="6.8.4-1.1" edition-old="6.8.3-2.2" arch="x86_64" repository="Main Repository (OSS)"/>
</to-upgrade>
<to-install>
<solvable status="not-installed" kind="package" name="libfoo1" edition="1.0-1.1" arch="x86_64" repository="Main Repository (OSS)"/>
</to-install>
<to-remove>
<solvable status="installed" kind="package" name="kde-rounded-corners" edition="0.11.0-1.1" arch="x86_64"/>
</to-remove>
</install-summary>
</stream>`
	p, err := parse([]byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	if p.Changes() != 3 || !p.NeedReboot || p.DownloadSize != 1048576 {
		t.Fatalf("got %d changes, reboot %v, size %d", p.Changes(), p.NeedReboot, p.DownloadSize)
	}
	if u := p.Upgrade[0]; u.Name != "kwin6" || u.Old != "6.8.3-2.2" || u.New != "6.8.4-1.1" {
		t.Fatalf("upgrade read wrong: %+v", u)
	}
	if p.Remove[0].Name != "kde-rounded-corners" {
		t.Fatalf("removal read wrong: %+v", p.Remove)
	}
}

func TestParseProblem(t *testing.T) {
	xml := `<?xml version='1.0'?>
<stream>
<message type="error">Problem: the installed kde-rounded-corners requires 'kwin6 = 6.8.3'</message>
</stream>`
	p, err := parse([]byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Problems) != 1 || p.Changes() != 0 {
		t.Fatalf("problems %v, changes %d", p.Problems, p.Changes())
	}
}

func TestParseEmpty(t *testing.T) {
	if _, err := parse([]byte(`<?xml version='1.0'?><stream></stream>`)); err == nil {
		t.Fatal("an empty answer should be an error")
	}
}

func TestWatchReportsProgress(t *testing.T) {
	xml := `<?xml version='1.0'?>
<stream>
<progress id="1" name="Refreshing repository 'Main Repository (OSS)'" value="40"/>
<message type="info">Loading repository data...</message>
<progress id="2" name="Resolving package dependencies"/>
</stream>`
	events := make(chan Event, 10)
	watch(strings.NewReader(xml), events)
	close(events)
	var got []Event
	for e := range events {
		got = append(got, e)
	}
	if len(got) != 3 || got[0].Percent != 40 || got[1].Step != "Loading repository data..." || got[2].Percent != -1 {
		t.Fatalf("got %+v", got)
	}
}

func TestParseLocks(t *testing.T) {
	xml := `<?xml version='1.0'?>
<stream>
<locks size="2">
<lock number="1"><name>bitwarden</name><type>package</type><matches size="1"><match arch="x86_64" edition="2026.10.3-1" installed="true" name="bitwarden" repo="@System"/></matches></lock>
<lock number="2"><name>kwin6</name></lock>
</locks></stream>`
	got, err := parseLocks([]byte(xml))
	if err != nil {
		t.Fatal(err)
	}
	if !got["bitwarden"] || !got["kwin6"] || len(got) != 2 {
		t.Fatalf("got %v", got)
	}
	empty, err := parseLocks([]byte(`<?xml version='1.0'?><stream><locks size="0"></locks></stream>`))
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty: %v %v", empty, err)
	}
}
