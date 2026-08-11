package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"ptwatchpro/internal/model"
	"ptwatchpro/internal/security"
)

func TestSaveSiteEncryptsMTeamAPIKeyAndGuessesPlugin(t *testing.T) {
	dataDir := t.TempDir()
	a, _, err := New(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Store.Close()
	site := model.Site{
		Name:       "馒头",
		BaseURL:    "https://kp.m-team.cc",
		PluginID:   "generic-nexusphp",
		AutoSignIn: true,
		Enabled:    true,
	}
	if err := a.SaveSite(site, "", "x-api-key: super-secret-token"); err != nil {
		t.Fatal(err)
	}
	sites, err := a.Store.ListSites()
	if err != nil || len(sites) != 1 {
		t.Fatalf("sites=%#v err=%v", sites, err)
	}
	stored := sites[0]
	if stored.PluginID != "mteam" || stored.APIKeyCipher == "" || stored.CookieCipher != "" || stored.AutoSignIn {
		t.Fatalf("unexpected stored site: %#v", stored)
	}
	plain, err := security.DecryptString(a.Key, stored.APIKeyCipher)
	if err != nil || plain != "super-secret-token" {
		t.Fatalf("decrypted=%q err=%v", plain, err)
	}
	raw, err := os.ReadFile(filepath.Join(dataDir, "sites.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "super-secret-token") {
		t.Fatal("API key was stored in plaintext")
	}
}

func TestSaveSiteUsesMTeamDefaultForLegacyWebURL(t *testing.T) {
	a, _, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Store.Close()
	if err := a.SaveSite(model.Site{Name: "M-Team", BaseURL: "https://pt.m-team.cc", PluginID: "mteam", Enabled: true}, "", "token"); err != nil {
		t.Fatal(err)
	}
	sites, _ := a.Store.ListSites()
	if len(sites) != 1 || sites[0].BaseURL != "https://api.m-team.cc" {
		t.Fatalf("unexpected canonical URL: %#v", sites)
	}
}

func TestSaveSiteKeepsEncryptedU2CookieWhenEditLeavesCredentialBlank(t *testing.T) {
	a, _, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Store.Close()
	if err := a.SaveSite(model.Site{Name: "U2", BaseURL: "u2.dmhy.org", PluginID: "generic-nexusphp", Enabled: true}, "Cookie: uid=1; pass=ok", ""); err != nil {
		t.Fatal(err)
	}
	sites, _ := a.Store.ListSites()
	if len(sites) != 1 || sites[0].PluginID != "u2" || sites[0].PresetID != "u2" {
		t.Fatalf("U2 plugin was not guessed: %#v", sites)
	}
	stored := sites[0]
	if err := a.SaveSite(stored, "", ""); err != nil {
		t.Fatal(err)
	}
	updated, _ := a.Store.GetSite(stored.ID)
	if updated.CookieCipher != stored.CookieCipher {
		t.Fatal("blank edit replaced the encrypted cookie")
	}
	plain, err := security.DecryptString(a.Key, updated.CookieCipher)
	if err != nil || plain != "uid=1; pass=ok" {
		t.Fatalf("decrypted=%q err=%v", plain, err)
	}
}
