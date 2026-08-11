package collector

import (
	"context"
	"encoding/base64"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ptwatchpro/internal/model"
	"ptwatchpro/internal/plugin"
	"ptwatchpro/internal/security"
)

func TestParseSeedingSummary(t *testing.T) {
	count, size, countKnown, sizeKnown := parseSeedingSummary([]byte(`<br><div><b>12</b>条记录，总大小 1.50 TiB</div>`))
	if !countKnown || !sizeKnown || count != 12 || size != 1649267441664 {
		t.Fatalf("count=%d size=%d countKnown=%v sizeKnown=%v", count, size, countKnown, sizeKnown)
	}
	count, size, countKnown, sizeKnown = parseSeedingSummary([]byte(`暂无记录`))
	if !countKnown || !sizeKnown || count != 0 || size != 0 {
		t.Fatalf("empty summary not recognized: %d %d %v %v", count, size, countKnown, sizeKnown)
	}
}

func TestCollectEnrichesNexusPHPSeedingData(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.Contains(r.Header.Get("Cookie"), "session=ok") {
			http.Error(w, "missing cookie", http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(`<a href="/userdetails.php?id=42">tester</a>`))
		case "/userdetails.php":
			_, _ = w.Write([]byte(`<html><title>tester - tracker</title><body>Uploaded: 2 TiB Downloaded: 1 TiB Ratio: 2.0 Bonus: 88</body></html>`))
		case "/getusertorrentlistajax.php":
			if r.URL.Query().Get("userid") != "42" || r.URL.Query().Get("type") != "seeding" {
				http.Error(w, "bad query", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`<br><div><b>7</b>条记录，总大小 700 GiB</div>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	key := []byte("0123456789abcdef0123456789abcdef")
	cipher, err := security.EncryptString(key, "session=ok")
	if err != nil {
		t.Fatal(err)
	}
	registry, err := plugin.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := New(registry, key)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	result, err := c.TestAndCollect(ctx, model.Site{ID: "tracker", BaseURL: server.URL, PluginID: "generic-nexusphp", CookieCipher: cipher, UserPath: "/userdetails.php?id=42"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Stat.UID != "42" || !result.Stat.SeedingKnown || result.Stat.Seeding != 7 || !result.Stat.SeedingSizeKnown || result.Stat.SeedingSize != 751619276800 {
		t.Fatalf("unexpected stat: %#v", result.Stat)
	}
}

func TestCollectMTeamWithOfficialAPIKey(t *testing.T) {
	var profileSeen, peerSeen bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method", http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("x-api-key") != "test-access-token" {
			http.Error(w, "bad key", http.StatusForbidden)
			return
		}
		if r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "content type", http.StatusBadRequest)
			return
		}
		body, _ := io.ReadAll(r.Body)
		if strings.TrimSpace(string(body)) != "{}" {
			http.Error(w, "body", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/member/profile":
			profileSeen = true
			_, _ = w.Write([]byte(`{"code":"0","message":"SUCCESS","data":{"id":"1001","username":"mteam-user","role":"3","memberCount":{"uploaded":"1099511627776","downloaded":"107374182400","shareRate":"10.24","bonus":"50000.5"}}}`))
		case "/api/tracker/myPeerStatistics":
			peerSeen = true
			_, _ = w.Write([]byte(`{"code":0,"message":"SUCCESS","data":{"seederCount":"20","seederSize":"2147483648","uploadCount":"2"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	key := []byte("0123456789abcdef0123456789abcdef")
	cipher, err := security.EncryptString(key, "test-access-token")
	if err != nil {
		t.Fatal(err)
	}
	registry, err := plugin.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := New(registry, key)
	result, err := c.TestAndCollect(context.Background(), model.Site{ID: "mteam", BaseURL: server.URL, PluginID: "mteam", APIKeyCipher: cipher})
	if err != nil {
		t.Fatal(err)
	}
	if !profileSeen || !peerSeen {
		t.Fatalf("expected both API endpoints, profile=%v peer=%v", profileSeen, peerSeen)
	}
	stat := result.Stat
	if stat.UID != "1001" || stat.Username != "mteam-user" || stat.UserLevel != "Elite User" {
		t.Fatalf("unexpected identity: %#v", stat)
	}
	if stat.Uploaded != 1099511627776 || stat.Downloaded != 107374182400 || math.Abs(stat.Ratio-10.24) > 0.0001 || math.Abs(stat.Bonus-50000.5) > 0.0001 {
		t.Fatalf("unexpected counters: %#v", stat)
	}
	if !stat.SeedingKnown || stat.Seeding != 20 || !stat.SeedingSizeKnown || stat.SeedingSize != 2147483648 {
		t.Fatalf("unexpected peer stats: %#v", stat)
	}
}

func TestCollectMTeamRejectsInvalidAPIKey(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "denied", http.StatusForbidden)
	}))
	defer server.Close()

	key := []byte("0123456789abcdef0123456789abcdef")
	cipher, _ := security.EncryptString(key, "expired-token")
	registry, err := plugin.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	result, err := New(registry, key).TestAndCollect(context.Background(), model.Site{ID: "mteam", BaseURL: server.URL, PluginID: "mteam", APIKeyCipher: cipher})
	if err == nil || !strings.Contains(err.Error(), "API Key") || !strings.Contains(result.Message, "API Key") {
		t.Fatalf("expected clear API key error, result=%#v err=%v", result, err)
	}
}

func TestCollectMTeamKeepsProfileWhenPeerStatisticsUnavailable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/member/profile" {
			_, _ = w.Write([]byte(`{"code":"0","message":"SUCCESS","data":{"id":"8","username":"new-user","role":"1","memberCount":{"uploaded":"0","downloaded":"0","shareRate":"0","bonus":"0"}}}`))
			return
		}
		http.Error(w, "temporarily unavailable", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	key := []byte("0123456789abcdef0123456789abcdef")
	cipher, _ := security.EncryptString(key, "valid-token")
	registry, err := plugin.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	result, err := New(registry, key).TestAndCollect(context.Background(), model.Site{ID: "mteam", BaseURL: server.URL, PluginID: "mteam", APIKeyCipher: cipher})
	if err != nil {
		t.Fatal(err)
	}
	if result.Stat.Username != "new-user" || result.Stat.SeedingKnown || !strings.Contains(result.Message, "做种统计接口暂时不可用") {
		t.Fatalf("unexpected partial result: %#v", result)
	}
}

func TestMTeamAPIKeyIsNotForwardedAcrossRedirectOrigins(t *testing.T) {
	leaked := ""
	destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = r.Header.Get("x-api-key")
		_, _ = w.Write([]byte(`{"code":"0","data":{}}`))
	}))
	defer destination.Close()
	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer origin.Close()

	var result map[string]any
	_, _, err := New(nil, nil).mteamPost(context.Background(), origin.URL, "must-not-leak", &result)
	if err == nil || !strings.Contains(err.Error(), "跨域跳转") {
		t.Fatalf("expected blocked redirect, got %v", err)
	}
	if leaked != "" {
		t.Fatalf("API key leaked to redirect destination: %q", leaked)
	}
}

func TestMTeamAPIRequiresHTTPSOutsideLoopback(t *testing.T) {
	var result map[string]any
	_, _, err := New(nil, nil).mteamPost(context.Background(), "http://api.m-team.cc/api/member/profile", "token", &result)
	if err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("expected HTTPS validation error, got %v", err)
	}
}

func TestCollectU2CookieAndDedicatedFields(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/portal.php" {
			_, _ = w.Write([]byte(`<html><form action="portal.php"><h1>Authenticate</h1><label>Credential</label><input name="password"></form></html>`))
			return
		}
		if r.Header.Get("Cookie") != "session=valid" {
			http.Redirect(w, r, "/portal.php", http.StatusFound)
			return
		}
		switch r.URL.Path {
		case "/":
			_, _ = w.Write([]byte(`<html><div id="info_block"><a class="NexusMaster_Name" href="userdetails.php?id=90042"><b><bdo dir="ltr">fixture_target</bdo></b></a><img class="arrowup"><a href="userdetails.php?id=90042&amp;ullist=1#seedlist">16</a></div></html>`))
		case "/userdetails.php":
			_, _ = w.Write([]byte(`<html><h1>fixture_target 的詳細資料</h1><table><tr><td class="rowhead">传输</td><td><strong>分享率</strong>:&nbsp;<font>4.639</font><strong>上传量</strong>:&nbsp;13.923 TiB <strong>下载量</strong>:&nbsp;3.001 TiB</td></tr><tr><td class="rowhead">UCoin</td><td>coins (9,692,300.771)</td></tr><tr><td class="rowhead extra">等级</td><td><img title="宅神"></td></tr></table></html>`))
		case "/getusertorrentlistajax.php":
			if r.URL.Query().Get("userid") != "90042" {
				http.Error(w, "uid", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`<div><b>16</b>条记录，总大小 2.50 TiB</div>`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	key := []byte("0123456789abcdef0123456789abcdef")
	cipher, _ := security.EncryptString(key, "session=valid")
	registry, err := plugin.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	collector := New(registry, key)
	result, err := collector.TestAndCollect(context.Background(), model.Site{ID: "u2", BaseURL: server.URL, PluginID: "u2", CookieCipher: cipher})
	if err != nil {
		t.Fatal(err)
	}
	stat := result.Stat
	if stat.Username != "fixture_target" || stat.UID != "90042" || stat.UserLevel != "宅神" {
		t.Fatalf("unexpected identity: %#v", stat)
	}
	if stat.Uploaded != parseSize("13.923 TiB") || stat.Downloaded != parseSize("3.001 TiB") || math.Abs(stat.Ratio-4.639) > 0.0001 || math.Abs(stat.Bonus-9692300.771) > 0.0001 {
		t.Fatalf("unexpected account stats: %#v", stat)
	}
	if !stat.SeedingKnown || stat.Seeding != 16 || !stat.SeedingSizeKnown || stat.SeedingSize != parseSize("2.50 TiB") {
		t.Fatalf("unexpected seeding stats: %#v", stat)
	}

	expired, _ := security.EncryptString(key, "session=expired")
	_, err = collector.TestAndCollect(context.Background(), model.Site{ID: "u2-expired", BaseURL: server.URL, PluginID: "u2", CookieCipher: expired})
	if err == nil || !strings.Contains(err.Error(), "Cookie") {
		t.Fatalf("expected expired U2 cookie error, got %v", err)
	}
}

func TestCollectU2UsesCookieUIDWithoutSlowHomePage(t *testing.T) {
	homeRequests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			homeRequests++
			http.Error(w, "home must not be required", http.StatusGatewayTimeout)
		case "/userdetails.php":
			if r.URL.Query().Get("id") != "90042" {
				http.Error(w, "uid", http.StatusBadRequest)
				return
			}
			_, _ = w.Write([]byte(`<html><h1>direct_user 的詳細資料</h1>上传量: 2 TiB 下载量: 1 TiB 分享率: 2.0</html>`))
		case "/getusertorrentlistajax.php":
			_, _ = w.Write([]byte(`暂无记录`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	key := []byte("0123456789abcdef0123456789abcdef")
	uid := base64.StdEncoding.EncodeToString([]byte("90042"))
	cipher, _ := security.EncryptString(key, "c_secure_uid="+uid+"; session=valid")
	registry, err := plugin.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	result, err := New(registry, key).TestAndCollect(context.Background(), model.Site{ID: "u2-direct", BaseURL: server.URL, PluginID: "u2", CookieCipher: cipher})
	if err != nil {
		t.Fatal(err)
	}
	if homeRequests != 0 {
		t.Fatalf("U2 home page was requested %d times", homeRequests)
	}
	if result.Stat.Username != "direct_user" || result.Stat.UID != "90042" || result.UsedPath != "/userdetails.php?id=90042" {
		t.Fatalf("unexpected direct identity: %#v result=%#v", result.Stat, result)
	}
}

func TestGenericIdentityParsesNestedUserLink(t *testing.T) {
	registry, err := plugin.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	desc, _ := registry.Get("generic-nexusphp")
	body := []byte(`<div><a class="user" href="/userdetails.php?id=731"><span><b>nested_user</b></span></a> Uploaded: 10 GiB Downloaded: 2 GiB</div>`)
	stat := parseStats(model.Site{ID: "generic"}, body, desc, desc)
	if stat.Username != "nested_user" || stat.UID != "731" {
		t.Fatalf("identity not parsed: %#v", stat)
	}
}

func TestGenericIdentityKeepsSingleCharacterUsername(t *testing.T) {
	desc := model.PluginDescriptor{Fields: map[string][]string{
		"uploaded": {`Uploaded:\s*([0-9.]+\s*GiB)`},
	}}
	body := []byte(`<a class="username" href="/userdetails.php?id=9"><span>岚</span></a> Uploaded: 1 GiB`)
	stat := parseStats(model.Site{ID: "single-name"}, body, desc, desc)
	if stat.Username != "岚" || stat.UID != "9" {
		t.Fatalf("single-character identity not parsed: %#v", stat)
	}
}

func TestU2RetriesTransientGatewayError(t *testing.T) {
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if requests == 1 {
			http.Error(w, "temporary", http.StatusBadGateway)
			return
		}
		_, _ = w.Write([]byte(`<a href="/userdetails.php?id=8">retry_user</a> Uploaded: 8 GiB Downloaded: 1 GiB`))
	}))
	defer server.Close()
	registry, err := plugin.New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	desc, _ := registry.Get("u2")
	collector := New(registry, nil)
	body, status, _, err := collector.requestSite(context.Background(), desc, server.URL, "", http.MethodGet)
	if err != nil || status != http.StatusOK || requests != 2 || !strings.Contains(string(body), "retry_user") {
		t.Fatalf("requests=%d status=%d body=%q err=%v", requests, status, body, err)
	}
}
