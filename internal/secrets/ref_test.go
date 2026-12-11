package secrets

import "testing"

func TestRefPattern(t *testing.T) {
	cases := map[string][]string{
		"${shared.prod.OPENAI_API_KEY}": {"shared", "prod", "OPENAI_API_KEY"},
		"${web-app.dev._KEY_2}":         {"web-app", "dev", "_KEY_2"},
	}
	for in, want := range cases {
		m := refPattern.FindStringSubmatch(in)
		if m == nil {
			t.Errorf("%q did not match", in)
			continue
		}
		for i, w := range want {
			if m[i+1] != w {
				t.Errorf("%q group %d = %q, want %q", in, i+1, m[i+1], w)
			}
		}
	}
	for _, in := range []string{
		"${shared.prod}",
		"${Shared.prod.KEY}",
		"${shared.prod.1KEY}",
		"prefix ${shared.prod.KEY}",
		"${shared.prod.KEY} suffix",
		"$shared.prod.KEY",
		"${shared.prod.folder/KEY}",
	} {
		if refPattern.MatchString(in) {
			t.Errorf("%q matched", in)
		}
	}
}
