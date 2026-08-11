package plugin

import (
	"os"
	"path/filepath"
	"testing"

	"ptwatchpro/internal/model"
)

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

func TestSitePresetsBindPluginsAndExcludeGeneralPlugins(t *testing.T) {
	dataDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dataDir, "plugins"), 0700); err != nil {
		t.Fatal(err)
	}
	general := []byte(`{"id":"notify-demo","name":"Notify Demo","kind":"general","capabilities":["notify.send"]}`)
	if err := os.WriteFile(filepath.Join(dataDir, "plugins", "notify-demo.json"), general, 0600); err != nil {
		t.Fatal(err)
	}
	registry, err := New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	plugin, ok := registry.Get("notify-demo")
	if !ok || plugin.Kind != model.PluginKindGeneral {
		t.Fatalf("general plugin not loaded: %#v", plugin)
	}
	presets := registry.SitePresets()
	if len(presets) < 7 || presets[0].ID != "generic-other" || presets[0].PluginID != "generic-nexusphp" {
		t.Fatalf("unexpected preset order: %#v", presets)
	}
	for _, preset := range presets {
		if preset.PluginID == "notify-demo" {
			t.Fatalf("general plugin leaked into site presets: %#v", preset)
		}
	}
	u2, ok := registry.GetSitePreset("u2")
	if !ok || u2.PluginID != "u2" || u2.AuthMethod != model.AuthMethodCookie {
		t.Fatalf("U2 preset not bound: %#v", u2)
	}
}
