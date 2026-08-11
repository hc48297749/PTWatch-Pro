package app

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"ptwatchpro/internal/collector"
	"ptwatchpro/internal/logging"
	"ptwatchpro/internal/model"
	"ptwatchpro/internal/notify"
	"ptwatchpro/internal/plugin"
	"ptwatchpro/internal/security"
	"ptwatchpro/internal/store"
)

var Version = "2.2.0"

type App struct {
	Store           *store.Store
	Plugins         *plugin.Registry
	Collector       *collector.Collector
	Bark            *notify.Bark
	Key             []byte
	mu              sync.Mutex
	jobs            sync.WaitGroup
	lastAutoCollect time.Time
}

func New(dataDir string, databaseDSN ...string) (*App, string, error) {
	st, err := store.New(dataDir, databaseDSN...)
	if err != nil {
		return nil, "", err
	}
	key, err := security.LoadOrCreateKey(st.Dir())
	if err != nil {
		return nil, "", err
	}
	reg, err := plugin.New(st.Dir())
	if err != nil {
		return nil, "", err
	}

	a := &App{
		Store: st, Plugins: reg, Key: key,
		Collector: collector.New(reg, key),
		Bark:      notify.NewBark(),
	}
	initialPassword, err := a.ensureSettings()
	if err != nil {
		return nil, "", err
	}
	return a, initialPassword, nil
}

func (a *App) ensureSettings() (string, error) {
	s, err := a.Store.LoadSettings()
	if err != nil {
		return "", err
	}
	if s.AdminUser == "" {
		s.AdminUser = "admin"
	}
	if s.CollectionMinutes <= 0 {
		s.CollectionMinutes = 60
	}
	if s.DailySummaryHour < 0 || s.DailySummaryHour > 23 {
		s.DailySummaryHour = 23
	}
	if s.DailySummaryHour == 0 && s.DailySummaryMinute == 0 {
		s.DailySummaryHour = 23
		s.DailySummaryMinute = 59
	}
	if s.AlertCooldownHours <= 0 {
		s.AlertCooldownHours = 6
	}
	if s.HistoryRetentionDays <= 0 {
		s.HistoryRetentionDays = 365
	}
	if s.Timezone == "" {
		s.Timezone = "Asia/Shanghai"
	}
	if s.AnomalyDropPercent <= 0 || s.AnomalyDropPercent > 100 {
		s.AnomalyDropPercent = 20
	}
	if s.AutoBackupHour < 0 || s.AutoBackupHour > 23 {
		s.AutoBackupHour = 3
	}
	initial := ""
	if s.PasswordHash == "" || s.PasswordSalt == "" {
		rnd, err := security.RandomString(12)
		if err != nil {
			return "", err
		}
		initial = "PTW-" + rnd
		salt, hash, err := security.HashPassword(initial)
		if err != nil {
			return "", err
		}
		s.PasswordSalt, s.PasswordHash = salt, hash
		if err := os.WriteFile(filepath.Join(a.Store.Dir(), "initial-password.txt"), []byte(initial+"\n"), 0600); err != nil {
			return "", err
		}
	}
	if err := a.Store.SaveSettings(s); err != nil {
		return "", err
	}
	return initial, nil
}

func (a *App) Settings() (model.Settings, error) { return a.Store.LoadSettings() }

func (a *App) VerifyLogin(user, password string) bool {
	s, err := a.Store.LoadSettings()
	if err != nil {
		return false
	}
	return user == s.AdminUser && security.VerifyPassword(password, s.PasswordSalt, s.PasswordHash)
}

func (a *App) ChangePassword(current, next string) error {
	if len(next) < 8 {
		return errors.New("新密码至少 8 位")
	}
	s, err := a.Store.LoadSettings()
	if err != nil {
		return err
	}
	if !security.VerifyPassword(current, s.PasswordSalt, s.PasswordHash) {
		return errors.New("当前密码不正确")
	}
	salt, hash, err := security.HashPassword(next)
	if err != nil {
		return err
	}
	s.PasswordSalt, s.PasswordHash = salt, hash
	if err := a.Store.SaveSettings(s); err != nil {
		return err
	}
	_ = os.Remove(filepath.Join(a.Store.Dir(), "initial-password.txt"))
	return nil
}

func normalizeCredential(raw, header string) (string, error) {
	v := strings.TrimSpace(raw)
	if strings.ContainsAny(v, "\r\n") {
		return "", errors.New("登录凭证不能包含换行")
	}
	prefix := strings.ToLower(header) + ":"
	if strings.HasPrefix(strings.ToLower(v), prefix) {
		v = strings.TrimSpace(v[len(prefix):])
	}
	return v, nil
}

func canonicalMTeamBase(raw, fallback string) string {
	value := strings.TrimSpace(raw)
	parsed := value
	if !strings.Contains(parsed, "://") {
		parsed = "https://" + parsed
	}
	u, err := url.Parse(parsed)
	if err != nil {
		return value
	}
	host := strings.ToLower(u.Hostname())
	switch host {
	case "pt.m-team.cc", "tp.m-team.cc", "xp.m-team.io":
		if fallback != "" {
			return fallback
		}
	}
	return value
}

func (a *App) SaveSite(site model.Site, plainCookie, plainAPIKey string) error {
	if site.ID == "" {
		id, err := security.RandomString(9)
		if err != nil {
			return err
		}
		site.ID = strings.ToLower(strings.NewReplacer("-", "", "_", "").Replace(id))
	}
	site.Name = strings.TrimSpace(site.Name)
	site.BaseURL = strings.TrimSpace(site.BaseURL)
	site.PluginID = strings.TrimSpace(site.PluginID)
	guessed := a.Plugins.GuessByURL(site.BaseURL)
	if site.PluginID == "" || (site.PluginID == "generic-nexusphp" && guessed != "generic-nexusphp") {
		site.PluginID = guessed
	}
	desc, ok := a.Plugins.Get(site.PluginID)
	if !ok {
		return errors.New("所选站点插件不存在")
	}
	if desc.Kind != model.PluginKindSite {
		return errors.New("所选插件不是站点采集插件")
	}
	if preset, ok := a.Plugins.GetSitePreset(site.PresetID); !ok || preset.PluginID != site.PluginID {
		for _, candidate := range a.Plugins.SitePresets() {
			if candidate.PluginID == site.PluginID {
				site.PresetID = candidate.ID
				break
			}
		}
	}
	if site.BaseURL == "" {
		site.BaseURL = desc.DefaultBaseURL
	}
	if site.PluginID == "mteam" {
		site.BaseURL = canonicalMTeamBase(site.BaseURL, desc.DefaultBaseURL)
	}
	if site.Name == "" || site.BaseURL == "" {
		return errors.New("站点名称和地址不能为空")
	}

	switch desc.AuthMethod {
	case model.AuthMethodAPIKey:
		apiKey, err := normalizeCredential(plainAPIKey, "x-api-key")
		if err != nil {
			return err
		}
		if apiKey != "" {
			enc, err := security.EncryptString(a.Key, apiKey)
			if err != nil {
				return err
			}
			site.APIKeyCipher = enc
		}
		if site.APIKeyCipher == "" {
			return errors.New("API Key 不能为空")
		}
		site.CookieCipher = ""
		site.AutoSignIn = false
		site.SignPath = ""
		site.SignSuccessRegex = ""
	default:
		cookie, err := normalizeCredential(plainCookie, "cookie")
		if err != nil {
			return err
		}
		if cookie != "" {
			enc, err := security.EncryptString(a.Key, cookie)
			if err != nil {
				return err
			}
			site.CookieCipher = enc
		}
		if site.CookieCipher == "" {
			return errors.New("Cookie 不能为空")
		}
		site.APIKeyCipher = ""
	}
	if site.SignMethod == "" {
		site.SignMethod = "GET"
	}
	if !site.Enabled && site.CreatedAt.IsZero() {
		site.Enabled = true
	}
	if err := a.Store.UpsertSite(site); err != nil {
		logging.Default().Error("保存站点失败", "site_id", site.ID, "site_name", site.Name, "plugin_id", site.PluginID, "error", err)
		return err
	}
	logging.Default().Info("站点配置已保存", "site_id", site.ID, "site_name", site.Name, "plugin_id", site.PluginID)
	return nil
}

func (a *App) SiteCookie(id string) (string, error) {
	s, err := a.Store.GetSite(id)
	if err != nil {
		return "", err
	}
	return security.DecryptString(a.Key, s.CookieCipher)
}

func (a *App) TestSite(ctx context.Context, id string, saveStat bool) (collector.TestResult, error) {
	site, err := a.Store.GetSite(id)
	if err != nil {
		return collector.TestResult{}, err
	}
	res, err := a.Collector.TestAndCollect(ctx, site)
	site.LastCheckAt = time.Now()
	if err != nil {
		site.LastStatus = "error"
		site.LastError = err.Error()
		if storeErr := a.Store.UpsertSite(site); storeErr != nil {
			logging.Default().Error("记录站点失败状态失败", "site_id", site.ID, "error", storeErr)
		}
		if saveStat {
			if snapshotErr := a.Store.AppendSnapshot(model.Snapshot{SiteID: site.ID, CollectedAt: time.Now().UTC(), Status: "error", Valid: false, Error: err.Error(), Source: "collector"}); snapshotErr != nil {
				logging.Default().Error("写入失败快照失败", "site_id", site.ID, "error", snapshotErr)
			}
		}
		logging.Default().Warn("站点采集失败", "site_id", site.ID, "site_name", site.Name, "plugin_id", site.PluginID, "error", err)
		return res, err
	}
	site.LastStatus = "ok"
	site.LastError = ""
	site.LastUsername = res.Stat.Username
	if err := a.Store.UpsertSite(site); err != nil {
		return res, err
	}
	if saveStat {
		snap := snapshotFromStat(res.Stat)
		if previous, ok, _ := a.Store.LatestSnapshot(site.ID, true); ok {
			settings, _ := a.Store.LoadSettings()
			if reason := anomalyReason(previous, snap, settings.AnomalyDropPercent); reason != "" {
				snap.Valid = false
				snap.Status = "anomaly"
				snap.Error = reason
			}
		}
		if err := a.Store.AppendSnapshot(snap); err != nil {
			return res, err
		}
		if snap.Valid {
			a.checkRatioAlert(ctx, site, res.Stat)
		}
	}
	logging.Default().Info("站点采集成功", "site_id", site.ID, "site_name", site.Name, "plugin_id", site.PluginID, "username_known", res.Stat.Username != "", "uid_known", res.Stat.UID != "")
	return res, nil
}

func snapshotFromStat(v model.Stat) model.Snapshot {
	return model.Snapshot{SiteID: v.SiteID, CollectedAt: v.At.UTC(), Uploaded: v.Uploaded, Downloaded: v.Downloaded, Seeding: v.Seeding, SeedingSize: v.SeedingSize, SeedingKnown: v.SeedingKnown, SeedingSizeKnown: v.SeedingSizeKnown, Bonus: v.Bonus, Ratio: v.Ratio, RatioInf: v.RatioInf, UserLevel: v.UserLevel, Username: v.Username, UID: v.UID, Status: "ok", Valid: true, Source: "collector"}
}
func anomalyReason(prev, next model.Snapshot, dropPercent int) string {
	if dropPercent <= 0 {
		dropPercent = 20
	}
	threshold := float64(100-dropPercent) / 100
	if prev.Uploaded > 0 && float64(next.Uploaded) < float64(prev.Uploaded)*threshold {
		return "上传累计值异常下降，已从趋势中排除"
	}
	if prev.Downloaded > 0 && float64(next.Downloaded) < float64(prev.Downloaded)*threshold {
		return "下载累计值异常下降，已从趋势中排除"
	}
	return ""
}

func (a *App) RefreshSite(ctx context.Context, id string) (collector.TestResult, error) {
	return a.TestSite(ctx, id, true)
}

type RefreshResult struct {
	SiteID  string
	Name    string
	Success bool
	Message string
}

func (a *App) RefreshAll(ctx context.Context) []RefreshResult {
	sites, err := a.Store.ListSites()
	if err != nil {
		return []RefreshResult{{Success: false, Message: err.Error()}}
	}
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	out := make(chan RefreshResult, len(sites))
	for _, site := range sites {
		if !site.Enabled {
			continue
		}
		wg.Add(1)
		go func(s model.Site) {
			defer wg.Done()
			result := RefreshResult{SiteID: s.ID, Name: s.Name}
			defer func() {
				if recovered := recover(); recovered != nil {
					// 单个站点解析 panic 只标记该站失败，不能拖垮其他并发采集。
					logging.Panic("refresh-site", recovered, "site_id", s.ID, "site_name", s.Name)
					result.Success = false
					result.Message = "采集器发生运行时异常，请下载日志查看"
				}
				out <- result
			}()
			sem <- struct{}{}
			defer func() { <-sem }()
			_, err := a.RefreshSite(ctx, s.ID)
			if err != nil {
				result.Success = false
				result.Message = err.Error()
			} else {
				result.Success = true
				result.Message = "连接与数据刷新成功"
			}
		}(site)
	}
	wg.Wait()
	close(out)
	var results []RefreshResult
	for r := range out {
		results = append(results, r)
	}
	return results
}

func (a *App) SendBark(ctx context.Context, title, body string) error {
	s, err := a.Store.LoadSettings()
	if err != nil {
		return err
	}
	if !s.BarkEnabled {
		return errors.New("Bark 尚未启用")
	}
	return a.Bark.Send(ctx, s.BarkServer, s.BarkKey, title, body)
}

func (a *App) checkRatioAlert(ctx context.Context, site model.Site, stat model.Stat) {
	if site.RatioThreshold <= 0 || stat.RatioInf || stat.Ratio >= site.RatioThreshold {
		return
	}
	settings, _ := a.Store.LoadSettings()
	last, ok, _ := a.Store.LastAlert(site.ID, "ratio")
	if ok && time.Since(last.At) < time.Duration(settings.AlertCooldownHours)*time.Hour {
		return
	}
	msg := fmt.Sprintf("%s 分享率 %.3f，低于阈值 %.3f。", site.Name, stat.Ratio, site.RatioThreshold)
	_ = a.Store.AppendAlert(model.Alert{SiteID: site.ID, Type: "ratio", Message: msg, At: time.Now()})
	if settings.BarkEnabled {
		_ = a.Bark.Send(ctx, settings.BarkServer, settings.BarkKey, "PTWatch 分享率提醒", msg)
	}
}

func formatBytes(n int64) string {
	const k = 1024
	if n < k {
		return fmt.Sprintf("%d B", n)
	}
	units := []string{"KiB", "MiB", "GiB", "TiB", "PiB"}
	v := float64(n)
	for _, u := range units {
		v /= k
		if v < k {
			return fmt.Sprintf("%.2f %s", v, u)
		}
	}
	return fmt.Sprintf("%.2f EiB", v/k)
}

func (a *App) DailySummary(ctx context.Context, day time.Time) error {
	sites, err := a.Store.ListSites()
	if err != nil {
		return err
	}
	settings, _ := a.Store.LoadSettings()
	if loc, e := time.LoadLocation(settings.Timezone); e == nil {
		day = day.In(loc)
	}
	deltas, err := a.Store.TodayDeltas(day)
	if err != nil {
		return err
	}
	var lines []string
	var totalUp, totalDown int64
	for _, site := range sites {
		d := deltas[site.ID]
		if !d.Known {
			lines = append(lines, fmt.Sprintf("%s：等待当天采集基线", site.Name))
			continue
		}
		totalUp += d.Upload
		totalDown += d.Download
		lines = append(lines, fmt.Sprintf("%s：上传 +%s，下载 +%s", site.Name, formatBytes(d.Upload), formatBytes(d.Download)))
	}
	lines = append(lines, "", fmt.Sprintf("合计：上传 +%s，下载 +%s", formatBytes(totalUp), formatBytes(totalDown)))
	if settings.BarkEnabled {
		return a.Bark.Send(ctx, settings.BarkServer, settings.BarkKey, "PTWatch 每日统计", strings.Join(lines, "\n"))
	}
	return nil
}

func (a *App) SignInAll(ctx context.Context) []RefreshResult {
	sites, err := a.Store.ListSites()
	if err != nil {
		return []RefreshResult{{Success: false, Message: err.Error()}}
	}
	var out []RefreshResult
	for _, site := range sites {
		if !site.Enabled || !site.AutoSignIn {
			continue
		}
		msg, err := a.Collector.SignIn(ctx, site)
		log := model.SigninLog{SiteID: site.ID, Success: err == nil, At: time.Now(), Message: msg}
		if err != nil {
			log.Message = err.Error()
		}
		_ = a.Store.AppendSignin(log)
		out = append(out, RefreshResult{SiteID: site.ID, Name: site.Name, Success: err == nil, Message: log.Message})
	}
	return out
}

func markerPath(dir, prefix string, day time.Time) string {
	return filepath.Join(dir, fmt.Sprintf(".%s-%s.done", prefix, day.Format("2006-01-02")))
}

func (a *App) schedulerLoop(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-t.C:
			func() {
				defer logging.Recover("scheduler-tick", "scheduled_at", now)
				settings, err := a.Store.LoadSettings()
				if err != nil {
					logging.Default().Error("定时任务读取设置失败", "error", err)
					return
				}
				a.mu.Lock()
				needCollect := a.lastAutoCollect.IsZero() || now.Sub(a.lastAutoCollect) >= time.Duration(settings.CollectionMinutes)*time.Minute
				if needCollect {
					a.lastAutoCollect = now
				}
				a.mu.Unlock()
				if needCollect {
					a.jobs.Add(1)
					go func() {
						defer a.jobs.Done()
						defer logging.Recover("auto-collect")
						a.RefreshAll(ctx)
					}()
				}
				if now.Hour() == 0 && now.Minute() >= 10 {
					marker := markerPath(a.Store.Dir(), "signin", now)
					if _, err := os.Stat(marker); errors.Is(err, os.ErrNotExist) {
						a.SignInAll(ctx)
						_ = os.WriteFile(marker, []byte(now.String()), 0600)
					}
				}
				if settings.DailySummaryEnabled && now.Hour() == settings.DailySummaryHour && now.Minute() >= settings.DailySummaryMinute {
					marker := markerPath(a.Store.Dir(), "daily", now)
					if _, err := os.Stat(marker); errors.Is(err, os.ErrNotExist) {
						_ = a.DailySummary(ctx, now)
						_ = os.WriteFile(marker, []byte(now.String()), 0600)
					}
				}
				if now.Hour() == 3 && now.Minute() >= 20 {
					marker := markerPath(a.Store.Dir(), "cleanup", now)
					if _, err := os.Stat(marker); errors.Is(err, os.ErrNotExist) {
						_, _ = a.Store.CleanupSnapshots(settings.HistoryRetentionDays)
						_ = os.WriteFile(marker, []byte(now.String()), 0600)
					}
				}
				if settings.AutoBackupEnabled && now.Hour() == settings.AutoBackupHour {
					marker := markerPath(a.Store.Dir(), "backup", now)
					if _, err := os.Stat(marker); errors.Is(err, os.ErrNotExist) {
						_, _ = a.Store.BackupArchive()
						_ = os.WriteFile(marker, []byte(now.String()), 0600)
					}
				}
			}()
		}
	}
}

func (a *App) StartScheduler(ctx context.Context) {
	a.jobs.Add(1)
	go func() {
		defer a.jobs.Done()
		defer logging.Recover("scheduler-loop")
		a.schedulerLoop(ctx)
	}()
}

func (a *App) Wait() { a.jobs.Wait() }
