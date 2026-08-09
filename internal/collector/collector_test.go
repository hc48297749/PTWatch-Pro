package collector

import (
	"context"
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
