package web

import (
	"net/http/httptest"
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
