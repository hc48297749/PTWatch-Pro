package model

import "time"

type Site struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	BaseURL          string    `json:"base_url"`
	PresetID         string    `json:"preset_id,omitempty"`
	PluginID         string    `json:"plugin_id"`
	CookieCipher     string    `json:"cookie_cipher"`
	APIKeyCipher     string    `json:"api_key_cipher,omitempty"`
	UserPath         string    `json:"user_path,omitempty"`
	RatioThreshold   float64   `json:"ratio_threshold,omitempty"`
	AutoSignIn       bool      `json:"auto_signin"`
	SignPath         string    `json:"sign_path,omitempty"`
	SignMethod       string    `json:"sign_method,omitempty"`
	SignSuccessRegex string    `json:"sign_success_regex,omitempty"`
	Enabled          bool      `json:"enabled"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
	LastCheckAt      time.Time `json:"last_check_at,omitempty"`
	LastStatus       string    `json:"last_status,omitempty"`
	LastError        string    `json:"last_error,omitempty"`
	LastUsername     string    `json:"last_username,omitempty"`
}

type Stat struct {
	SiteID           string    `json:"site_id"`
	At               time.Time `json:"at"`
	Username         string    `json:"username,omitempty"`
	Uploaded         int64     `json:"uploaded"`
	Downloaded       int64     `json:"downloaded"`
	Ratio            float64   `json:"ratio"`
	RatioInf         bool      `json:"ratio_inf,omitempty"`
	Bonus            float64   `json:"bonus"`
	Seeding          int       `json:"seeding"`
	SeedingSize      int64     `json:"seeding_size"`
	SeedingKnown     bool      `json:"seeding_known"`
	SeedingSizeKnown bool      `json:"seeding_size_known"`
	UserLevel        string    `json:"user_level,omitempty"`
	UID              string    `json:"uid,omitempty"`
	RawNote          string    `json:"raw_note,omitempty"`
}

type Snapshot struct {
	ID               int64     `json:"id"`
	SiteID           string    `json:"site_id"`
	CollectedAt      time.Time `json:"collected_at"`
	Uploaded         int64     `json:"uploaded"`
	Downloaded       int64     `json:"downloaded"`
	Seeding          int       `json:"seeding"`
	SeedingSize      int64     `json:"seeding_size"`
	SeedingKnown     bool      `json:"seeding_known"`
	SeedingSizeKnown bool      `json:"seeding_size_known"`
	Bonus            float64   `json:"bonus"`
	Ratio            float64   `json:"ratio"`
	RatioInf         bool      `json:"ratio_inf"`
	UserLevel        string    `json:"user_level,omitempty"`
	Username         string    `json:"username,omitempty"`
	UID              string    `json:"uid,omitempty"`
	Status           string    `json:"status"`
	Valid            bool      `json:"valid"`
	Error            string    `json:"error,omitempty"`
	Source           string    `json:"source,omitempty"`
}

type Alert struct {
	SiteID  string    `json:"site_id"`
	Type    string    `json:"type"`
	Message string    `json:"message"`
	At      time.Time `json:"at"`
}

type SigninLog struct {
	SiteID  string    `json:"site_id"`
	Success bool      `json:"success"`
	Message string    `json:"message"`
	At      time.Time `json:"at"`
}

type Settings struct {
	AdminUser            string `json:"admin_user"`
	PasswordSalt         string `json:"password_salt"`
	PasswordHash         string `json:"password_hash"`
	BarkEnabled          bool   `json:"bark_enabled"`
	BarkServer           string `json:"bark_server"`
	BarkKey              string `json:"bark_key"`
	CollectionMinutes    int    `json:"collection_minutes"`
	DailySummaryEnabled  bool   `json:"daily_summary_enabled"`
	DailySummaryHour     int    `json:"daily_summary_hour"`
	DailySummaryMinute   int    `json:"daily_summary_minute"`
	AlertCooldownHours   int    `json:"alert_cooldown_hours"`
	HistoryRetentionDays int    `json:"history_retention_days"`
	Timezone             string `json:"timezone"`
	AnomalyDropPercent   int    `json:"anomaly_drop_percent"`
	AutoBackupEnabled    bool   `json:"auto_backup_enabled"`
	AutoBackupHour       int    `json:"auto_backup_hour"`
}

type PluginDescriptor struct {
	ID               string              `json:"id"`
	Name             string              `json:"name"`
	Kind             string              `json:"kind,omitempty"`
	Adapter          string              `json:"adapter,omitempty"`
	Capabilities     []string            `json:"capabilities,omitempty"`
	Description      string              `json:"description,omitempty"`
	Domains          []string            `json:"domains,omitempty"`
	AuthMethod       string              `json:"auth_method,omitempty"`
	DefaultBaseURL   string              `json:"default_base_url,omitempty"`
	UserPath         string              `json:"user_path,omitempty"`
	SignPath         string              `json:"sign_path,omitempty"`
	SignMethod       string              `json:"sign_method,omitempty"`
	SignSuccessRegex string              `json:"sign_success_regex,omitempty"`
	LoginRegex       []string            `json:"login_regex,omitempty"`
	Fields           map[string][]string `json:"fields,omitempty"`
}

const (
	AuthMethodCookie  = "cookie"
	AuthMethodAPIKey  = "api_key"
	PluginKindSite    = "site"
	PluginKindGeneral = "general"
)

// SitePreset 只负责“用户看到哪个站点”，PluginID 才负责实际采集逻辑。
// 两者分离后，新增通知、导出等通用插件时不会被站点表单误当成解析器。
type SitePreset struct {
	ID             string
	Name           string
	PluginID       string
	AuthMethod     string
	DefaultBaseURL string
	Domains        []string
	Keywords       []string
}

type SiteSnapshot struct {
	Site          Site
	Stat          *Stat
	TodayUpload   int64
	TodayDownload int64
	TodayKnown    bool
}

type DashboardSummary struct {
	TotalSites     int
	HealthySites   int
	AttentionSites int
	TodayUpload    int64
	TodayDownload  int64
	TodayKnown     bool
	LastSync       time.Time
}

type TrafficDelta struct {
	Upload   int64
	Download int64
	Known    bool
}
