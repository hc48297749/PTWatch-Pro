package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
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
	for _, want := range []string{`name="api_key"`, `name="site_preset"`, `data-site-preset-search`, `data-auth-method="api_key"`, "通用 / 其他站点", "M-Team（馒头）", "U2 分享園", "x-api-key", "已自动绑定"} {
		if !strings.Contains(body, want) {
			t.Fatalf("site form missing %q", want)
		}
	}
}

func TestSitePresetOverridesTamperedPluginID(t *testing.T) {
	a, _, err := app.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Store.Close()
	server := New(a, Config{Timezone: "Asia/Shanghai"})
	form := url.Values{
		"site_preset": {"mteam"},
		"plugin_id":   {"u2"},
		"name":        {"馒头"},
		"base_url":    {"https://api.m-team.cc"},
		"enabled":     {"1"},
	}
	request := httptest.NewRequest(http.MethodPost, "/sites/new", strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := request.ParseForm(); err != nil {
		t.Fatal(err)
	}
	site := server.siteFromForm(request, defaultSite())
	if site.PluginID != "mteam" || site.PresetID != "mteam" {
		t.Fatalf("preset binding was bypassed: %#v", site)
	}
}

func TestServiceWorkerHeadersAllowApplicationScope(t *testing.T) {
	a, _, err := app.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Store.Close()
	server := New(a, Config{BasePath: "/ptwatch", Timezone: "Asia/Shanghai"})
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/ptwatch/static/sw.js?v=2.2.0", nil)
	server.Handler().ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK || recorder.Header().Get("Service-Worker-Allowed") != "/ptwatch/" || !strings.Contains(recorder.Header().Get("Cache-Control"), "no-store") || !strings.Contains(recorder.Body.String(), "fetchNavigation") {
		t.Fatalf("unexpected service worker headers: %#v", recorder.Header())
	}
}

func TestObserveRequestsRecoversHandlerPanic(t *testing.T) {
	a, _, err := app.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Store.Close()
	server := New(a, Config{Timezone: "Asia/Shanghai"})
	handler := server.observeRequests(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("fixture") }))
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/panic", nil))
	if recorder.Code != http.StatusInternalServerError || recorder.Header().Get("X-Request-ID") == "" || !strings.Contains(recorder.Body.String(), "请求编号") {
		t.Fatalf("panic was not converted to a traceable 500: status=%d headers=%v body=%q", recorder.Code, recorder.Header(), recorder.Body.String())
	}
}

func TestEmbeddedPWAHasUpgradeRecoveryAndIOSMetadata(t *testing.T) {
	worker, err := assets.ReadFile("assets/static/sw.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"skipWaiting", "clients.claim", "offlineResponse", "LEGACY_CACHE_PREFIX", "fetchNavigation"} {
		if !strings.Contains(string(worker), want) {
			t.Fatalf("service worker missing %q", want)
		}
	}
	manifestRaw, err := assets.ReadFile("assets/static/manifest.webmanifest")
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]any
	if err := json.Unmarshal(manifestRaw, &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest["scope"] != "../" || manifest["start_url"] != "../?source=pwa" {
		t.Fatalf("unexpected manifest: %#v", manifest)
	}
	base, err := assets.ReadFile("assets/templates/base.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"viewport-fit=cover", "apple-mobile-web-app-capable", "apple-touch-icon", "header-back"} {
		if !strings.Contains(string(base), want) {
			t.Fatalf("base template missing %q", want)
		}
	}
}

func TestDashboardRendersTrafficWidgetComponent(t *testing.T) {
	a, _, err := app.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer a.Store.Close()
	server := New(a, Config{Timezone: "Asia/Shanghai"})
	recorder := httptest.NewRecorder()
	server.render(recorder, "dashboard.html", PageData{
		Version: "2.2.0", Authenticated: true,
		Sites: []model.SiteSnapshot{{Site: model.Site{ID: "u2", Name: "U2", LastStatus: "ok"}, Stat: &model.Stat{Username: "tester", Uploaded: 1024, Downloaded: 512}}},
	})
	if recorder.Code != http.StatusOK {
		t.Fatalf("status=%d body=%s", recorder.Code, recorder.Body.String())
	}
	body := recorder.Body.String()
	for _, want := range []string{`class="traffic-widget`, `data-widget-site="u2"`, "我的流量 Widget", "tester", "总上传量"} {
		if !strings.Contains(body, want) {
			t.Fatalf("widget missing %q", want)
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
