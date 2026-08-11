package web

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ptwatchpro/internal/app"
	"ptwatchpro/internal/model"
)

func TestTrendPayloadExcludesDeletedSiteSnapshots(t *testing.T) {
	a, _, err := app.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Store.Close()
	now := time.Now().UTC()
	if err := a.Store.AppendSnapshot(model.Snapshot{SiteID: "deleted", CollectedAt: now, Status: "error", Valid: false, Error: "无法访问站点"}); err != nil {
		t.Fatal(err)
	}
	server := New(a, Config{Timezone: "Asia/Shanghai"})
	request := httptest.NewRequest("GET", "/api/trends?sites=all&days=30", nil)
	payload, err := server.trendPayload(request)
	if err != nil {
		t.Fatal(err)
	}
	if got := payload["snapshots"].([]model.Snapshot); len(got) != 0 {
		t.Fatalf("deleted-site snapshots leaked into trends: %#v", got)
	}
}

func TestSiteFormSupportsMTeamAPIKeyAndU2(t *testing.T) {
	a, _, err := app.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Store.Close()
	server := New(a, Config{Timezone: "Asia/Shanghai"})
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest("GET", "/sites/new", nil)
	server.render(recorder, "site_form.html", server.siteFormData(request, defaultSite(), false))
	if recorder.Code != 200 {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	for _, want := range []string{`name="api_key"`, `data-auth-method="api_key"`, "M-Team（馒头）", "U2分享園", "x-api-key"} {
		if !strings.Contains(body, want) {
			t.Fatalf("site form missing %q", want)
		}
	}
}

func TestSiteAPIsRedactAllEncryptedCredentials(t *testing.T) {
	a, _, err := app.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Store.Close()
	if err := a.Store.UpsertSite(model.Site{ID: "secret", Name: "secret", BaseURL: "https://example.test", PluginID: "mteam", CookieCipher: "cookie-cipher", APIKeyCipher: "api-key-cipher", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	server := New(a, Config{Timezone: "Asia/Shanghai"})
	recorder := httptest.NewRecorder()
	server.handleAPISites(recorder, httptest.NewRequest("GET", "/api/sites", nil))
	var rows []struct {
		Site model.Site `json:"site"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &rows); err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 || rows[0].Site.CookieCipher != "" || rows[0].Site.APIKeyCipher != "" {
		t.Fatalf("credentials leaked: %#v", rows)
	}
	payload, err := server.trendPayload(httptest.NewRequest("GET", "/api/trends?sites=all&days=30", nil))
	if err != nil {
		t.Fatal(err)
	}
	sites := payload["sites"].([]model.Site)
	if len(sites) != 1 || sites[0].CookieCipher != "" || sites[0].APIKeyCipher != "" {
		t.Fatalf("trend credentials leaked: %#v", sites)
	}
}
