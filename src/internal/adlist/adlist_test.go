package adlist

import (
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	text := "\ufeff! Title: AdGuard DNS filter\n" + `! Description: Mobile app ads, see example.com
[Adblock Plus 2.0]
# комментарий
0.0.0.0 ads.example.com
127.0.0.1 one.example.net two.example.net # пояснение
127.0.0.1 localhost localhost.localdomain
::1 ip6-localhost
fe80::1%lo0 localhost
0.0.0.0 0.0.0.0
Plain.Example.ORG.
*.wild.example.org
||rule.example.com^
||noend.example.com
||important.example.com^$important
@@||allowed.example.com^
@@||allowed2.example.com^|
||mod.example.com^$dnstype=A
||ads*.example.com^
||site.example.com/banner.js
/^ads\d+\.example\.com$/
site.example.com##.banner
site.example.com#@#.banner
app
||link^
two words.example.com
`
	got, err := Parse(strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"ads.example.com", "one.example.net", "two.example.net",
		"plain.example.org", "wild.example.org",
		"rule.example.com", "noend.example.com", "important.example.com",
		"@@allowed.example.com", "@@allowed2.example.com",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("получилось %q\nожидалось  %q", got, want)
	}
}

// Сохранённый список читается тем же разбором: второй проход ничего не меняет.
func TestLineПовторно(t *testing.T) {
	for _, s := range []string{"ads.example.com", "@@ok.example.com"} {
		if got := Line(s); len(got) != 1 || got[0] != s {
			t.Fatalf("%q → %q", s, got)
		}
	}
}
