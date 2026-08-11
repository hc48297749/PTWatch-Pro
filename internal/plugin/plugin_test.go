package plugin

import "testing"

func TestGuessByURLUsesHostnameBoundaries(t *testing.T) {
	registry, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tests := map[string]string{
		"https://u2.dmhy.org/":                 "u2",
		"api.m-team.cc":                        "mteam",
		"https://kp.m-team.cc/browse":          "mteam",
		"https://u2.dmhy.org.attacker.invalid": "generic-nexusphp",
	}
	for raw, want := range tests {
		if got := registry.GuessByURL(raw); got != want {
			t.Errorf("GuessByURL(%q)=%q, want %q", raw, got, want)
		}
	}
}
