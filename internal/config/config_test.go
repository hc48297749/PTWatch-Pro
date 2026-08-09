package config

import "testing"

func TestEnvironmentPriority(t *testing.T) {
	t.Setenv("PTWATCH_DATA", t.TempDir())
	t.Setenv("PTWATCH_LISTEN", ":9123")
	t.Setenv("PTWATCH_COLLECTION_MINUTES", "17")
	t.Setenv("TZ", "Asia/Taipei")
	c, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":9123" || c.CollectionMinutes != 17 || c.Timezone != "Asia/Taipei" {
		t.Fatalf("unexpected config: %#v", c)
	}
}
func TestNormalizeBasePath(t *testing.T) {
	for in, want := range map[string]string{"": "", "/": "", "ptwatch": "/ptwatch", "/ptwatch/": "/ptwatch"} {
		if got := normalizeBasePath(in); got != want {
			t.Fatalf("%q => %q, want %q", in, got, want)
		}
	}
}
