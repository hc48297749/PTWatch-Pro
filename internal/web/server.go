package web

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"ptwatchpro/internal/app"
	"ptwatchpro/internal/logging"
	"ptwatchpro/internal/model"
	"ptwatchpro/internal/security"
	"ptwatchpro/internal/updater"
)

type Config struct {
	TrustProxy bool
	BasePath   string
	Timezone   string
}

type session struct {
	User    string
	CSRF    string
	Expires time.Time
}

type Server struct {
	app        *app.App
	cfg        Config
	mux        *http.ServeMux
	sessionsMu sync.RWMutex
	sessions   map[string]session
	requestSeq atomic.Uint64
}

//go:embed assets/templates/*.html assets/static/*
var assets embed.FS

type PageData struct {
	Title               string
	Nav                 string
	Version             string
	BasePath            string
	Timezone            string
	Authenticated       bool
	CSRF                string
	Flash               string
	FlashKind           string
	InitialPasswordHint bool
	CanGoBack           bool

	Summary       model.DashboardSummary
	HealthPercent int
	Sites         []model.SiteSnapshot

	Site           model.Site
	Editing        bool
	Plugins        []model.PluginDescriptor
	SitePresets    []model.SitePreset
	SelectedPreset string
	AllSites       []model.Site
	SelectedSite   string
	Days           int
	History        []model.Stat
	Latest         model.Stat
	UploadPoints   []map[string]any
	DownloadPoints []map[string]any
	RatioPoints    []map[string]any

	Settings model.Settings

	UpdateStatus   updater.Status
	UpgradeVersion string
	LogFile        string
}

func New(a *app.App, cfg Config) *Server {
	s := &Server{app: a, cfg: cfg, mux: http.NewServeMux(), sessions: map[string]session{}}
	s.routes()
	return s
}

func (s *Server) Handler() http.Handler {
	secured := s.observeRequests(s.securityHeaders(s.mux))
	if s.cfg.BasePath == "" {
		return secured
	}
	root := http.NewServeMux()
	root.HandleFunc(s.cfg.BasePath, func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, s.cfg.BasePath+"/", http.StatusPermanentRedirect)
	})
	root.Handle(s.cfg.BasePath+"/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.Header.Set("X-PTWatch-Base", s.cfg.BasePath)
		http.StripPrefix(s.cfg.BasePath, secured).ServeHTTP(w, r)
	}))
	return root
}

type observedWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
	errorBody   strings.Builder
}

func (w *observedWriter) WriteHeader(status int) {
	if w.wroteHeader {
		return
	}
	w.status = status
	w.wroteHeader = true
	w.ResponseWriter.WriteHeader(status)
}

func (w *observedWriter) Write(body []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if w.status >= 400 && w.errorBody.Len() < 1000 {
		remaining := 1000 - w.errorBody.Len()
		if len(body) > remaining {
			bodyPreview := body[:remaining]
			_, _ = w.errorBody.Write(bodyPreview)
		} else {
			_, _ = w.errorBody.Write(body)
		}
	}
	return w.ResponseWriter.Write(body)
}

func (w *observedWriter) Flush() {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *observedWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (s *Server) observeRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		started := time.Now()
		requestID := fmt.Sprintf("%x-%x", started.UnixMilli(), s.requestSeq.Add(1))
		w.Header().Set("X-Request-ID", requestID)
		observed := &observedWriter{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			if recovered := recover(); recovered != nil {
				// HTTP panic 必须在最外层兜住，否则一次模板或处理器异常会直接断开连接。
				logging.Panic("http", recovered, "request_id", requestID, "method", r.Method, "path", r.URL.Path)
				if !observed.wroteHeader {
					http.Error(observed, "服务器内部错误，请在设置页下载日志并提供请求编号："+requestID, http.StatusInternalServerError)
				}
				observed.status = http.StatusInternalServerError
			}
			if strings.HasPrefix(r.URL.Path, "/static/") && observed.status < 400 {
				return
			}
			attrs := []any{"request_id", requestID, "method", r.Method, "path", r.URL.Path, "status", observed.status, "duration_ms", time.Since(started).Milliseconds()}
			if observed.status >= 400 && observed.errorBody.Len() > 0 {
				attrs = append(attrs, "response", shortLogValue(observed.errorBody.String(), 1000))
			}
			switch {
			case observed.status >= 500:
				logging.Default().Error("HTTP 请求失败", attrs...)
			case observed.status >= 400:
				logging.Default().Warn("HTTP 请求异常", attrs...)
			default:
				logging.Default().Info("HTTP 请求完成", attrs...)
			}
		}()
		next.ServeHTTP(observed, r)
	})
}

func (s *Server) staticHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(r.URL.Path, "/static/")
		switch name {
		case "sw.js":
			// Service Worker 位于 /static，却需要控制整个应用作用域；缺少此响应头时 Safari 会拒绝注册。
			scope := s.cfg.BasePath + "/"
			if scope == "" {
				scope = "/"
			}
			w.Header().Set("Service-Worker-Allowed", scope)
			w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		case "manifest.webmanifest":
			w.Header().Set("Cache-Control", "no-cache, must-revalidate")
		default:
			if r.URL.Query().Get("v") != "" {
				w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
			} else {
				w.Header().Set("Cache-Control", "public, max-age=604800")
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) routes() {
	staticFS, _ := fs.Sub(assets, "assets/static")
	s.mux.Handle("GET /static/", s.staticHeaders(http.StripPrefix("/static/", http.FileServer(http.FS(staticFS)))))
	s.mux.HandleFunc("POST /api/client-log", s.handleClientLog)

	s.mux.HandleFunc("GET /login", s.handleLoginGet)
	s.mux.HandleFunc("POST /login", s.handleLoginPost)

	s.mux.Handle("GET /", s.auth(http.HandlerFunc(s.handleDashboard)))
	s.mux.Handle("POST /logout", s.auth(http.HandlerFunc(s.handleLogout)))
	s.mux.Handle("POST /actions/refresh-all", s.auth(http.HandlerFunc(s.handleRefreshAll)))

	s.mux.Handle("GET /sites", s.auth(http.HandlerFunc(s.handleSites)))
	s.mux.Handle("GET /sites/new", s.auth(http.HandlerFunc(s.handleSiteNewGet)))
	s.mux.Handle("POST /sites/new", s.auth(http.HandlerFunc(s.handleSiteNewPost)))
	s.mux.Handle("GET /sites/{id}/edit", s.auth(http.HandlerFunc(s.handleSiteEditGet)))
	s.mux.Handle("POST /sites/{id}/edit", s.auth(http.HandlerFunc(s.handleSiteEditPost)))
	s.mux.Handle("POST /sites/{id}/delete", s.auth(http.HandlerFunc(s.handleSiteDelete)))
	s.mux.Handle("POST /sites/{id}/test", s.auth(http.HandlerFunc(s.handleSiteTest)))
	s.mux.Handle("POST /sites/{id}/refresh", s.auth(http.HandlerFunc(s.handleSiteRefresh)))

	s.mux.Handle("GET /trends", s.auth(http.HandlerFunc(s.handleTrends)))
	s.mux.Handle("GET /reports", s.auth(http.HandlerFunc(s.handleReports)))
	s.mux.Handle("GET /plugins", s.auth(http.HandlerFunc(s.handlePlugins)))
	s.mux.Handle("POST /plugins/install", s.auth(http.HandlerFunc(s.handlePluginInstall)))

	s.mux.Handle("GET /settings", s.auth(http.HandlerFunc(s.handleSettings)))
	s.mux.Handle("POST /settings/general", s.auth(http.HandlerFunc(s.handleSettingsGeneral)))
	s.mux.Handle("POST /settings/bark", s.auth(http.HandlerFunc(s.handleSettingsBark)))
	s.mux.Handle("POST /settings/password", s.auth(http.HandlerFunc(s.handleSettingsPassword)))
	s.mux.Handle("POST /settings/backup", s.auth(http.HandlerFunc(s.handleBackup)))
	s.mux.Handle("POST /settings/upgrade", s.auth(http.HandlerFunc(s.handleUpgrade)))

	s.mux.Handle("GET /api/sites", s.auth(http.HandlerFunc(s.handleAPISites)))
	s.mux.Handle("GET /api/trends", s.auth(http.HandlerFunc(s.handleAPITrends)))
	s.mux.Handle("GET /api/report-data", s.auth(http.HandlerFunc(s.handleAPIReportData)))
	s.mux.Handle("GET /api/backup/download", s.auth(http.HandlerFunc(s.handleBackupDownload)))
	s.mux.Handle("GET /api/logs/download", s.auth(http.HandlerFunc(s.handleLogDownload)))
	s.mux.Handle("POST /api/collect", s.auth(http.HandlerFunc(s.handleRefreshAll)))
	health := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if err := s.app.Store.Ping(r.Context()); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"ok":false,"version":"` + app.Version + `","database":"error"}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"version":"` + app.Version + `","database":"ok"}`))
	})
	s.mux.Handle("GET /health", health)
	s.mux.Handle("GET /healthz", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"version":"` + app.Version + `"}`))
	}))
}

func (s *Server) securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
		w.Header().Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; script-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'")
		next.ServeHTTP(w, r)
	})
}

type clientLogPayload struct {
	Kind      string `json:"kind"`
	Message   string `json:"message"`
	Source    string `json:"source"`
	Stack     string `json:"stack"`
	Page      string `json:"page"`
	UserAgent string `json:"user_agent"`
	Line      int    `json:"line"`
	Column    int    `json:"column"`
}

func shortLogValue(value string, limit int) string {
	value = strings.TrimSpace(value)
	runes := []rune(value)
	if len(runes) > limit {
		value = string(runes[:limit]) + "…"
	}
	return value
}

func (s *Server) handleClientLog(w http.ResponseWriter, r *http.Request) {
	// 该接口只记录当前已登录会话的同源错误，不接受跨站日志注入。
	if _, _, ok := s.getSession(r); !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if fetchSite := strings.ToLower(r.Header.Get("Sec-Fetch-Site")); fetchSite != "" && fetchSite != "same-origin" {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	defer r.Body.Close()
	var payload clientLogPayload
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&payload); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	logging.Default().Error("前端运行时异常",
		"kind", shortLogValue(payload.Kind, 40),
		"message", shortLogValue(payload.Message, 1000),
		"source", shortLogValue(payload.Source, 500),
		"stack", shortLogValue(payload.Stack, 5000),
		"page", shortLogValue(payload.Page, 500),
		"line", payload.Line, "column", payload.Column,
		"user_agent", shortLogValue(payload.UserAgent, 500),
	)
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) isHTTPS(r *http.Request) bool {
	if r.TLS != nil {
		return true
	}
	return s.cfg.TrustProxy && strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

func (s *Server) newSession(user string) (string, session, error) {
	id, err := randomToken()
	if err != nil {
		return "", session{}, err
	}
	csrf, err := randomToken()
	if err != nil {
		return "", session{}, err
	}
	ss := session{User: user, CSRF: csrf, Expires: time.Now().Add(7 * 24 * time.Hour)}
	s.sessionsMu.Lock()
	s.sessions[id] = ss
	s.sessionsMu.Unlock()
	return id, ss, nil
}

func randomToken() (string, error) { return security.RandomString(24) }

func (s *Server) getSession(r *http.Request) (string, session, bool) {
	c, err := r.Cookie("ptwatch_session")
	if err != nil {
		return "", session{}, false
	}
	s.sessionsMu.RLock()
	ss, ok := s.sessions[c.Value]
	s.sessionsMu.RUnlock()
	if !ok || time.Now().After(ss.Expires) {
		if ok {
			s.sessionsMu.Lock()
			delete(s.sessions, c.Value)
			s.sessionsMu.Unlock()
		}
		return "", session{}, false
	}
	return c.Value, ss, true
}

func (s *Server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, ss, ok := s.getSession(r)
		if !ok {
			http.Redirect(w, r, s.cfg.BasePath+"/login?flash="+url.QueryEscape("请先登录"), http.StatusSeeOther)
			return
		}
		if r.Method == http.MethodPost {
			isMultipart := strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "multipart/form-data")
			if isMultipart {
				r.Body = http.MaxBytesReader(w, r.Body, updater.MaxPackageBytes+(1<<20))
			}
			var parseErr error
			if isMultipart {
				parseErr = r.ParseMultipartForm(8 << 20)
			} else {
				parseErr = r.ParseForm()
			}
			if parseErr != nil {
				http.Error(w, "提交内容无效或文件过大", http.StatusBadRequest)
				return
			}
			if r.MultipartForm != nil {
				defer r.MultipartForm.RemoveAll()
			}
			if r.Form.Get("_csrf") == "" || r.Form.Get("_csrf") != ss.CSRF {
				http.Error(w, "CSRF validation failed", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) baseData(r *http.Request, title, nav string) PageData {
	d := PageData{Title: title, Nav: nav, Version: app.Version, BasePath: s.cfg.BasePath, Timezone: s.cfg.Timezone, CanGoBack: nav != "" && nav != "home"}
	if settings, err := s.app.Store.LoadSettings(); err == nil && settings.Timezone != "" {
		d.Timezone = settings.Timezone
	}
	_, ss, ok := s.getSession(r)
	if ok {
		d.Authenticated = true
		d.CSRF = ss.CSRF
	}
	d.Flash = r.URL.Query().Get("flash")
	d.FlashKind = r.URL.Query().Get("kind")
	if d.FlashKind == "" {
		d.FlashKind = "ok"
	}
	return d
}

func templateFuncs(base ...string) template.FuncMap {
	b := ""
	if len(base) > 0 {
		b = base[0]
	}
	return template.FuncMap{
		"path": func(parts ...string) string {
			v := strings.Join(parts, "")
			if v == "/" {
				return b + "/"
			}
			return b + v
		},
		"bytes": formatBytes,
		"number": func(v float64) string {
			if math.IsInf(v, 0) {
				return "∞"
			}
			if math.Abs(v-math.Round(v)) < 0.00001 {
				return fmt.Sprintf("%.0f", v)
			}
			return fmt.Sprintf("%.2f", v)
		},
		"ratio": func(v any) string {
			switch x := v.(type) {
			case model.Stat:
				if x.RatioInf || math.IsInf(x.Ratio, 1) {
					return "∞"
				}
				if x.Ratio == 0 {
					return "—"
				}
				return fmt.Sprintf("%.3f", x.Ratio)
			case *model.Stat:
				if x == nil {
					return "—"
				}
				if x.RatioInf || math.IsInf(x.Ratio, 1) {
					return "∞"
				}
				if x.Ratio == 0 {
					return "—"
				}
				return fmt.Sprintf("%.3f", x.Ratio)
			}
			return "—"
		},
		"timeAgo": timeAgo,
		"domain": func(raw string) string {
			u, err := url.Parse(raw)
			if err == nil && u.Host != "" {
				return u.Host
			}
			return strings.TrimPrefix(strings.TrimPrefix(raw, "https://"), "http://")
		},
		"json": func(v any) template.JS { b, _ := json.Marshal(v); return template.JS(b) },
		"join": strings.Join,
		"initial": func(value string) string {
			runes := []rune(strings.TrimSpace(value))
			if len(runes) == 0 {
				return "P"
			}
			return strings.ToUpper(string(runes[0]))
		},
	}
}

func (s *Server) render(w http.ResponseWriter, name string, data PageData) {
	t, err := template.New("base.html").Funcs(templateFuncs(s.cfg.BasePath)).ParseFS(assets, "assets/templates/base.html", "assets/templates/"+name)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := t.ExecuteTemplate(w, "base", data); err != nil {
		http.Error(w, err.Error(), 500)
	}
}

func formatBytes(n int64) string {
	if n <= 0 {
		return "0 B"
	}
	units := []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}
	v := float64(n)
	i := 0
	for v >= 1024 && i < len(units)-1 {
		v /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.2f %s", v, units[i])
}

func timeAgo(t time.Time) string {
	if t.IsZero() {
		return "尚未"
	}
	d := time.Since(t)
	if d < 0 {
		return t.Format("01-02 15:04")
	}
	if d < time.Minute {
		return "刚刚"
	}
	if d < time.Hour {
		return fmt.Sprintf("%d 分钟前", int(d.Minutes()))
	}
	if d < 24*time.Hour {
		return fmt.Sprintf("%d 小时前", int(d.Hours()))
	}
	return t.Format("01-02 15:04")
}

func redirectFlash(w http.ResponseWriter, r *http.Request, target, msg, kind string) {
	if b := r.Header.Get("X-PTWatch-Base"); b != "" {
		target = b + target
	}
	u, _ := url.Parse(target)
	q := u.Query()
	q.Set("flash", msg)
	q.Set("kind", kind)
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), http.StatusSeeOther)
}

func (s *Server) handleLoginGet(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := s.getSession(r); ok {
		http.Redirect(w, r, s.cfg.BasePath+"/", http.StatusSeeOther)
		return
	}
	d := s.baseData(r, "登录", "")
	if _, err := os.Stat(filepath.Join(s.app.Store.Dir(), "initial-password.txt")); err == nil {
		d.InitialPasswordHint = true
	}
	if r.URL.Query().Get("flash") != "" {
		d.Flash = r.URL.Query().Get("flash")
	}
	s.render(w, "login.html", d)
}

func (s *Server) handleLoginPost(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", 400)
		return
	}
	if !s.app.VerifyLogin(strings.TrimSpace(r.Form.Get("username")), r.Form.Get("password")) {
		redirectFlash(w, r, "/login", "用户名或密码错误", "error")
		return
	}
	id, _, err := s.newSession(strings.TrimSpace(r.Form.Get("username")))
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "ptwatch_session", Value: id, Path: s.cfg.BasePath + "/", HttpOnly: true, Secure: s.isHTTPS(r), SameSite: http.SameSiteLaxMode, MaxAge: 7 * 24 * 3600})
	http.Redirect(w, r, s.cfg.BasePath+"/", http.StatusSeeOther)
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	id, _, ok := s.getSession(r)
	if ok {
		s.sessionsMu.Lock()
		delete(s.sessions, id)
		s.sessionsMu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: "ptwatch_session", Value: "", Path: s.cfg.BasePath + "/", MaxAge: -1, HttpOnly: true, Secure: s.isHTTPS(r), SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, s.cfg.BasePath+"/login", http.StatusSeeOther)
}

func (s *Server) dashboardData(r *http.Request) (PageData, error) {
	d := s.baseData(r, "首页", "home")
	sites, err := s.app.Store.ListSites()
	if err != nil {
		return d, err
	}
	latest, err := s.app.Store.LatestStats()
	if err != nil {
		return d, err
	}
	now := time.Now()
	if settings, e := s.app.Store.LoadSettings(); e == nil {
		if loc, e := time.LoadLocation(settings.Timezone); e == nil {
			now = now.In(loc)
		}
	}
	deltas, err := s.app.Store.TodayDeltas(now)
	if err != nil {
		return d, err
	}
	sum := model.DashboardSummary{TotalSites: len(sites)}
	for _, site := range sites {
		var stp *model.Stat
		if st, ok := latest[site.ID]; ok {
			copy := st
			stp = &copy
		}
		delta := deltas[site.ID]
		d.Sites = append(d.Sites, model.SiteSnapshot{Site: site, Stat: stp, TodayUpload: delta.Upload, TodayDownload: delta.Download, TodayKnown: delta.Known})
		if delta.Known {
			sum.TodayUpload += delta.Upload
			sum.TodayDownload += delta.Download
			sum.TodayKnown = true
		}
		if site.LastStatus == "ok" {
			sum.HealthySites++
		} else {
			sum.AttentionSites++
		}
		if site.LastCheckAt.After(sum.LastSync) {
			sum.LastSync = site.LastCheckAt
		}
	}
	d.Summary = sum
	if sum.TotalSites > 0 {
		d.HealthPercent = int(math.Round(float64(sum.HealthySites) * 100 / float64(sum.TotalSites)))
	} else {
		d.HealthPercent = 0
	}
	return d, nil
}

func (s *Server) handleDashboard(w http.ResponseWriter, r *http.Request) {
	d, err := s.dashboardData(r)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	s.render(w, "dashboard.html", d)
}

func (s *Server) handleRefreshAll(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	res := s.app.RefreshAll(ctx)
	okc := 0
	var failed []string
	for _, x := range res {
		if x.Success {
			okc++
		} else {
			failed = append(failed, x.Name+": "+x.Message)
		}
	}
	if len(failed) > 0 {
		msg := fmt.Sprintf("刷新完成：%d 个成功，%d 个失败。%s", okc, len(failed), strings.Join(failed, "；"))
		redirectFlash(w, r, "/", msg, "error")
		return
	}
	redirectFlash(w, r, "/", fmt.Sprintf("全部 %d 个站点刷新并测试成功", okc), "ok")
}

func (s *Server) handleSites(w http.ResponseWriter, r *http.Request) {
	d := s.baseData(r, "站点", "sites")
	sites, err := s.app.Store.ListSites()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	d.AllSites = sites
	// template expects .Sites as []model.SiteSnapshot, so populate only Site for consistency
	for _, x := range sites {
		d.Sites = append(d.Sites, model.SiteSnapshot{Site: x})
	}
	// sites.html ranges .Sites expecting direct Site; use separate render data workaround below
	type sitesPage struct {
		PageData
		SiteRows []model.Site
	}
	_ = sitesPage{}
	// Re-render with a template-friendly local struct via helper
	s.renderSites(w, d, sites)
}

func (s *Server) renderSites(w http.ResponseWriter, d PageData, sites []model.Site) {
	type D struct {
		PageData
		SiteRows []model.Site
	}
	t, err := template.New("base.html").Funcs(templateFuncs(s.cfg.BasePath)).ParseFS(assets, "assets/templates/base.html", "assets/templates/sites.html")
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	// sites template uses .Sites; easiest transform template source expectation by dedicated anonymous wrapper unavailable.
	// Use a second parse with Sites supplied via PageData is snapshots would break fields.
	// Instead generate temporary data with embedded PageData and a shadowing Sites field.
	data := struct {
		PageData
		Sites []model.Site
	}{PageData: d, Sites: sites}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := t.ExecuteTemplate(w, "base", data); err != nil {
		http.Error(w, err.Error(), 500)
	}
}

func defaultSite() model.Site {
	return model.Site{PresetID: "generic-other", PluginID: "generic-nexusphp", Enabled: true, SignMethod: "GET"}
}

func (s *Server) siteFormData(r *http.Request, site model.Site, editing bool) PageData {
	d := s.baseData(r, map[bool]string{true: "编辑站点", false: "添加站点"}[editing], "sites")
	d.Site = site
	d.Editing = editing
	d.SitePresets = s.app.Plugins.SitePresets()
	d.SelectedPreset = "generic-other"
	for _, preset := range d.SitePresets {
		if (site.PresetID != "" && preset.ID == site.PresetID) || (site.PresetID == "" && preset.PluginID == site.PluginID) {
			d.SelectedPreset = preset.ID
			break
		}
	}
	return d
}
func (s *Server) handleSiteNewGet(w http.ResponseWriter, r *http.Request) {
	s.render(w, "site_form.html", s.siteFormData(r, defaultSite(), false))
}
func parseFloatForm(v string) float64 { x, _ := strconv.ParseFloat(strings.TrimSpace(v), 64); return x }

func (s *Server) siteFromForm(r *http.Request, existing model.Site) model.Site {
	x := existing
	x.Name = strings.TrimSpace(r.Form.Get("name"))
	x.BaseURL = strings.TrimSpace(r.Form.Get("base_url"))
	// 站点预设是用户选择，插件 ID 由服务端绑定，避免前端状态不同步。
	if preset, ok := s.app.Plugins.GetSitePreset(strings.TrimSpace(r.Form.Get("site_preset"))); ok {
		x.PresetID = preset.ID
		x.PluginID = preset.PluginID
		if x.BaseURL == "" {
			x.BaseURL = preset.DefaultBaseURL
		}
		if x.Name == "" {
			x.Name = preset.Name
		}
	} else {
		// 兼容旧表单和已经安装的早期自定义插件。
		x.PluginID = strings.TrimSpace(r.Form.Get("plugin_id"))
	}
	x.UserPath = strings.TrimSpace(r.Form.Get("user_path"))
	x.RatioThreshold = parseFloatForm(r.Form.Get("ratio_threshold"))
	x.Enabled = r.Form.Get("enabled") == "1"
	x.AutoSignIn = r.Form.Get("auto_signin") == "1"
	x.SignPath = strings.TrimSpace(r.Form.Get("sign_path"))
	x.SignMethod = strings.ToUpper(strings.TrimSpace(r.Form.Get("sign_method")))
	x.SignSuccessRegex = strings.TrimSpace(r.Form.Get("sign_success_regex"))
	return x
}

func (s *Server) handleSiteNewPost(w http.ResponseWriter, r *http.Request) {
	site := s.siteFromForm(r, defaultSite())
	if err := s.app.SaveSite(site, r.Form.Get("cookie"), r.Form.Get("api_key")); err != nil {
		redirectFlash(w, r, "/sites/new", err.Error(), "error")
		return
	}
	// locate newest matching site because SaveSite assigns ID internally
	sites, _ := s.app.Store.ListSites()
	var saved model.Site
	for i := len(sites) - 1; i >= 0; i-- {
		if sites[i].Name == site.Name {
			saved = sites[i]
			break
		}
	}
	if saved.ID == "" {
		redirectFlash(w, r, "/sites", "站点已保存，但无法定位新站点", "error")
		return
	}
	if r.Form.Get("mode") == "save_test" {
		ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
		defer cancel()
		res, err := s.app.TestSite(ctx, saved.ID, true)
		if err != nil {
			redirectFlash(w, r, "/sites/"+saved.ID+"/edit", "站点已保存，但测试失败："+res.Message+" "+err.Error(), "error")
			return
		}
		redirectFlash(w, r, "/", "已添加 "+saved.Name+"，连接与数据解析测试成功", "ok")
		return
	}
	redirectFlash(w, r, "/sites", "站点已保存", "ok")
}

func (s *Server) handleSiteEditGet(w http.ResponseWriter, r *http.Request) {
	site, err := s.app.Store.GetSite(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	s.render(w, "site_form.html", s.siteFormData(r, site, true))
}
func (s *Server) handleSiteEditPost(w http.ResponseWriter, r *http.Request) {
	old, err := s.app.Store.GetSite(r.PathValue("id"))
	if err != nil {
		http.NotFound(w, r)
		return
	}
	site := s.siteFromForm(r, old)
	if err := s.app.SaveSite(site, r.Form.Get("cookie"), r.Form.Get("api_key")); err != nil {
		redirectFlash(w, r, "/sites/"+old.ID+"/edit", err.Error(), "error")
		return
	}
	if r.Form.Get("mode") == "save_test" {
		ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
		defer cancel()
		res, err := s.app.TestSite(ctx, site.ID, true)
		if err != nil {
			redirectFlash(w, r, "/sites/"+site.ID+"/edit", "配置已保存，但测试失败："+res.Message+" "+err.Error(), "error")
			return
		}
		redirectFlash(w, r, "/", "已保存 "+site.Name+"，测试成功", "ok")
		return
	}
	redirectFlash(w, r, "/sites", "站点设置已保存", "ok")
}
func (s *Server) handleSiteDelete(w http.ResponseWriter, r *http.Request) {
	if err := s.app.Store.DeleteSite(r.PathValue("id")); err != nil {
		redirectFlash(w, r, "/sites", err.Error(), "error")
		return
	}
	redirectFlash(w, r, "/sites", "站点已删除，相关历史记录已从趋势中隐藏", "ok")
}
func (s *Server) handleSiteTest(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	site, _ := s.app.Store.GetSite(r.PathValue("id"))
	res, err := s.app.TestSite(ctx, r.PathValue("id"), false)
	if err != nil {
		redirectFlash(w, r, "/", "测试 "+site.Name+" 失败："+res.Message+" "+err.Error(), "error")
		return
	}
	redirectFlash(w, r, "/", "测试 "+site.Name+" 成功："+res.Message, "ok")
}
func (s *Server) handleSiteRefresh(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 40*time.Second)
	defer cancel()
	site, _ := s.app.Store.GetSite(r.PathValue("id"))
	_, err := s.app.RefreshSite(ctx, r.PathValue("id"))
	if err != nil {
		redirectFlash(w, r, "/", "刷新 "+site.Name+" 失败："+err.Error(), "error")
		return
	}
	redirectFlash(w, r, "/", "已刷新 "+site.Name, "ok")
}

func (s *Server) handleTrends(w http.ResponseWriter, r *http.Request) {
	d := s.baseData(r, "趋势", "trends")
	sites, err := s.app.Store.ListSites()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	d.AllSites = sites
	s.render(w, "trends.html", d)
}

func (s *Server) handleReports(w http.ResponseWriter, r *http.Request) {
	d := s.baseData(r, "图片报告", "reports")
	sites, err := s.app.Store.ListSites()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	d.AllSites = sites
	s.render(w, "reports.html", d)
}

func parseRange(r *http.Request, loc *time.Location) (time.Time, time.Time) {
	to := time.Now().UTC()
	days := 7
	if v, e := strconv.Atoi(r.URL.Query().Get("days")); e == nil && v > 0 && v <= 3660 {
		days = v
	}
	from := to.Add(-time.Duration(days) * 24 * time.Hour)
	if v, e := time.ParseInLocation("2006-01-02", r.URL.Query().Get("from"), loc); e == nil {
		from = v.UTC()
	}
	if v, e := time.ParseInLocation("2006-01-02", r.URL.Query().Get("to"), loc); e == nil {
		to = v.Add(24*time.Hour - time.Nanosecond).UTC()
	}
	return from, to
}

func (s *Server) trendPayload(r *http.Request) (map[string]any, error) {
	sites, err := s.app.Store.ListSites()
	if err != nil {
		return nil, err
	}
	wanted := map[string]bool{}
	raw := strings.TrimSpace(r.URL.Query().Get("sites"))
	if raw != "" && raw != "all" {
		for _, id := range strings.Split(raw, ",") {
			wanted[id] = true
		}
	}
	ids := []string{}
	safeSites := []model.Site{}
	for _, site := range sites {
		if len(wanted) == 0 || wanted[site.ID] {
			ids = append(ids, site.ID)
			site.CookieCipher = ""
			site.APIKeyCipher = ""
			safeSites = append(safeSites, site)
		}
	}
	settings, _ := s.app.Store.LoadSettings()
	loc := time.Local
	if settings.Timezone != "" {
		if parsed, e := time.LoadLocation(settings.Timezone); e == nil {
			loc = parsed
		}
	}
	from, to := parseRange(r, loc)
	var points []model.Snapshot
	if len(ids) > 0 {
		points, err = s.app.Store.QuerySnapshots(ids, from, to, true)
		if err != nil {
			return nil, err
		}
	}
	return map[string]any{"version": app.Version, "timezone": settings.Timezone, "collection_minutes": settings.CollectionMinutes, "from": from, "to": to, "sites": safeSites, "snapshots": points}, nil
}
func (s *Server) handleAPITrends(w http.ResponseWriter, r *http.Request) {
	payload, err := s.trendPayload(r)
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(payload)
}
func (s *Server) handleAPIReportData(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("days") == "" {
		q.Set("days", "366")
	}
	r.URL.RawQuery = q.Encode()
	s.handleAPITrends(w, r)
}
func (s *Server) handleBackupDownload(w http.ResponseWriter, r *http.Request) {
	path, err := s.app.Store.BackupArchive()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+filepath.Base(path)+`"`)
	http.ServeFile(w, r, path)
}

func (s *Server) handleLogDownload(w http.ResponseWriter, r *http.Request) {
	path := logging.Path(s.app.Store.Dir())
	if _, err := os.Stat(path); err != nil {
		http.Error(w, "日志文件尚未生成", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.Header().Set("Content-Disposition", `attachment; filename="ptwatch.jsonl"`)
	http.ServeFile(w, r, path)
}

func (s *Server) handlePlugins(w http.ResponseWriter, r *http.Request) {
	d := s.baseData(r, "插件", "plugins")
	d.Plugins = s.app.Plugins.List()
	s.render(w, "plugins.html", d)
}
func (s *Server) handlePluginInstall(w http.ResponseWriter, r *http.Request) {
	raw := []byte(r.Form.Get("plugin_json"))
	var p model.PluginDescriptor
	if err := json.Unmarshal(raw, &p); err != nil {
		redirectFlash(w, r, "/plugins", "JSON 无效："+err.Error(), "error")
		return
	}
	if err := s.app.Store.InstallPluginJSON(p.ID, raw); err != nil {
		redirectFlash(w, r, "/plugins", "安装失败："+err.Error(), "error")
		return
	}
	redirectFlash(w, r, "/plugins", "插件 "+p.Name+" 已安装", "ok")
}

func (s *Server) handleSettings(w http.ResponseWriter, r *http.Request) {
	d := s.baseData(r, "设置", "settings")
	st, err := s.app.Store.LoadSettings()
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	d.Settings = st
	d.UpdateStatus = updater.CurrentStatus(s.app.Store.Dir())
	d.LogFile = logging.Path(s.app.Store.Dir())
	s.render(w, "settings.html", d)
}
func atoiDefault(v string, def int) int {
	x, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return def
	}
	return x
}
func (s *Server) handleSettingsGeneral(w http.ResponseWriter, r *http.Request) {
	st, err := s.app.Store.LoadSettings()
	if err != nil {
		redirectFlash(w, r, "/settings", err.Error(), "error")
		return
	}
	st.CollectionMinutes = atoiDefault(r.Form.Get("collection_minutes"), 60)
	if st.CollectionMinutes < 1 {
		st.CollectionMinutes = 1
	}
	st.HistoryRetentionDays = atoiDefault(r.Form.Get("history_retention_days"), 365)
	if st.HistoryRetentionDays < 7 {
		st.HistoryRetentionDays = 7
	}
	st.AnomalyDropPercent = atoiDefault(r.Form.Get("anomaly_drop_percent"), 20)
	if st.AnomalyDropPercent < 1 || st.AnomalyDropPercent > 100 {
		st.AnomalyDropPercent = 20
	}
	if tz := strings.TrimSpace(r.Form.Get("timezone")); tz != "" {
		if loc, err := time.LoadLocation(tz); err == nil {
			st.Timezone = tz
			time.Local = loc
		}
	}
	st.AutoBackupEnabled = r.Form.Get("auto_backup_enabled") == "1"
	st.AutoBackupHour = atoiDefault(r.Form.Get("auto_backup_hour"), 3)
	st.DailySummaryEnabled = r.Form.Get("daily_enabled") == "1"
	st.DailySummaryHour = atoiDefault(r.Form.Get("daily_hour"), 23)
	st.DailySummaryMinute = atoiDefault(r.Form.Get("daily_minute"), 59)
	st.AlertCooldownHours = atoiDefault(r.Form.Get("alert_cooldown"), 6)
	if err := s.app.Store.SaveSettings(st); err != nil {
		redirectFlash(w, r, "/settings", err.Error(), "error")
		return
	}
	redirectFlash(w, r, "/settings", "自动任务设置已保存", "ok")
}
func (s *Server) handleSettingsBark(w http.ResponseWriter, r *http.Request) {
	st, err := s.app.Store.LoadSettings()
	if err != nil {
		redirectFlash(w, r, "/settings", err.Error(), "error")
		return
	}
	st.BarkEnabled = r.Form.Get("bark_enabled") == "1"
	st.BarkServer = strings.TrimSpace(r.Form.Get("bark_server"))
	st.BarkKey = strings.TrimSpace(r.Form.Get("bark_key"))
	if err := s.app.Store.SaveSettings(st); err != nil {
		redirectFlash(w, r, "/settings", err.Error(), "error")
		return
	}
	if r.Form.Get("test") == "1" {
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		if err := s.app.SendBark(ctx, "PTWatch Pro", "Bark 测试通知成功"); err != nil {
			redirectFlash(w, r, "/settings", "Bark 测试失败："+err.Error(), "error")
			return
		}
		redirectFlash(w, r, "/settings", "Bark 配置保存并测试成功", "ok")
		return
	}
	redirectFlash(w, r, "/settings", "Bark 配置已保存", "ok")
}
func (s *Server) handleSettingsPassword(w http.ResponseWriter, r *http.Request) {
	if err := s.app.ChangePassword(r.Form.Get("current_password"), r.Form.Get("new_password")); err != nil {
		redirectFlash(w, r, "/settings", "修改密码失败："+err.Error(), "error")
		return
	}
	redirectFlash(w, r, "/settings", "管理员密码已修改", "ok")
}
func (s *Server) handleBackup(w http.ResponseWriter, r *http.Request) {
	dir, err := s.app.Store.BackupArchive()
	if err != nil {
		redirectFlash(w, r, "/settings", "备份失败："+err.Error(), "error")
		return
	}
	redirectFlash(w, r, "/settings", "备份完成："+dir, "ok")
}

func (s *Server) handleUpgrade(w http.ResponseWriter, r *http.Request) {
	if !updater.Managed() {
		redirectFlash(w, r, "/settings", "当前安装方式不支持原地升级，请先安装带升级器的 Docker 版本", "error")
		return
	}
	file, header, err := r.FormFile("upgrade_package")
	if err != nil {
		redirectFlash(w, r, "/settings", "请选择 .ptup 升级包", "error")
		return
	}
	defer file.Close()
	if !strings.HasSuffix(strings.ToLower(header.Filename), ".ptup") {
		redirectFlash(w, r, "/settings", "只能上传 PTWatch Pro 的 .ptup 升级包", "error")
		return
	}
	size, err := file.Seek(0, io.SeekEnd)
	if err != nil {
		redirectFlash(w, r, "/settings", "无法读取升级包大小", "error")
		return
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		redirectFlash(w, r, "/settings", "无法读取升级包", "error")
		return
	}
	manifest, err := updater.StagePackage(file, size, s.app.Store.Dir(), app.Version)
	if err != nil {
		redirectFlash(w, r, "/settings", "升级包验证失败："+err.Error(), "error")
		return
	}
	backupPath, err := s.app.Store.BackupArchive()
	if err != nil {
		updater.CancelPending(s.app.Store.Dir())
		redirectFlash(w, r, "/settings", "升级前备份失败，已取消升级："+err.Error(), "error")
		return
	}
	d := s.baseData(r, "正在升级", "settings")
	d.UpgradeVersion = manifest.Version
	d.Flash = "升级前备份已保存：" + backupPath
	d.FlashKind = "ok"
	s.render(w, "upgrading.html", d)
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	updater.RestartSoon(1200 * time.Millisecond)
}

func (s *Server) handleAPISites(w http.ResponseWriter, r *http.Request) {
	sites, _ := s.app.Store.ListSites()
	latest, _ := s.app.Store.LatestStats()
	type row struct {
		Site model.Site  `json:"site"`
		Stat *model.Stat `json:"stat,omitempty"`
	}
	out := []row{}
	for _, site := range sites {
		site.CookieCipher = ""
		site.APIKeyCipher = ""
		var p *model.Stat
		if st, ok := latest[site.ID]; ok {
			cp := st
			p = &cp
		}
		out = append(out, row{Site: site, Stat: p})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}
