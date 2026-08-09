package collector

import (
	"context"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"ptwatchpro/internal/model"
	"ptwatchpro/internal/plugin"
	"ptwatchpro/internal/security"
)

type Collector struct {
	reg    *plugin.Registry
	key    []byte
	client *http.Client
}

type TestResult struct {
	Stat       model.Stat
	HTTPStatus int
	FinalURL   string
	UsedPath   string
	Message    string
}

func New(reg *plugin.Registry, key []byte) *Collector {
	return &Collector{
		reg: reg,
		key: key,
		client: &http.Client{
			Timeout: 18 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 8 {
					return errors.New("too many redirects")
				}
				return nil
			},
		},
	}
}

func normalizeBase(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", errors.New("站点地址不能为空")
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", errors.New("站点地址格式无效")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", errors.New("仅支持 http/https")
	}
	u.Fragment = ""
	if u.Path == "" {
		u.Path = "/"
	}
	return strings.TrimRight(u.String(), "/"), nil
}

func joinURL(base, path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return base, nil
	}
	if strings.HasPrefix(path, "http://") || strings.HasPrefix(path, "https://") {
		return normalizeBase(path)
	}
	bu, err := url.Parse(base)
	if err != nil {
		return "", err
	}
	pu, err := url.Parse(path)
	if err != nil {
		return "", err
	}
	return bu.ResolveReference(pu).String(), nil
}

func (c *Collector) request(ctx context.Context, rawURL, cookie, method string) ([]byte, int, string, error) {
	if method == "" {
		method = http.MethodGet
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, nil)
	if err != nil {
		return nil, 0, "", err
	}
	req.Header.Set("User-Agent", "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 PTWatchPro/2.0")
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/json;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.5")
	req.Header.Set("Cache-Control", "no-cache")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, 0, "", err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, resp.StatusCode, resp.Request.URL.String(), err
	}
	return b, resp.StatusCode, resp.Request.URL.String(), nil
}

var tagRE = regexp.MustCompile(`(?s)<[^>]*>`)
var wsRE = regexp.MustCompile(`\s+`)
var userDetailsRE = regexp.MustCompile(`(?i)(?:href=["']?)([^"' >]*(?:userdetails\.php\?id=\d+|/users?/\d+)[^"' >]*)`)
var titleRE = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)

func plainText(b []byte) string {
	s := string(b)
	s = regexp.MustCompile(`(?is)<script[^>]*>.*?</script>`).ReplaceAllString(s, " ")
	s = regexp.MustCompile(`(?is)<style[^>]*>.*?</style>`).ReplaceAllString(s, " ")
	s = tagRE.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	s = strings.ReplaceAll(s, "\u00a0", " ")
	return wsRE.ReplaceAllString(s, " ")
}

func mergeFields(generic, specific model.PluginDescriptor) map[string][]string {
	out := map[string][]string{}
	for k, v := range generic.Fields {
		out[k] = append([]string(nil), v...)
	}
	for k, v := range specific.Fields {
		if len(v) > 0 {
			out[k] = append([]string(nil), v...)
		}
	}
	return out
}

func firstMatch(patterns []string, raw, plain string) string {
	for _, p := range patterns {
		re, err := regexp.Compile(p)
		if err != nil {
			continue
		}
		for _, src := range []string{plain, raw} {
			m := re.FindStringSubmatch(src)
			if len(m) >= 2 {
				v := strings.TrimSpace(html.UnescapeString(tagRE.ReplaceAllString(m[1], "")))
				if v != "" {
					return v
				}
			}
		}
	}
	return ""
}

func parseNumber(s string) float64 {
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", ""))
	if s == "" {
		return 0
	}
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

func parseRatio(s string) (float64, bool) {
	t := strings.ToLower(strings.TrimSpace(s))
	if t == "∞" || t == "inf" || t == "infinite" {
		return math.Inf(1), true
	}
	return parseNumber(t), false
}

func parseSize(s string) int64 {
	s = strings.TrimSpace(strings.ReplaceAll(s, ",", ""))
	re := regexp.MustCompile(`(?i)^([0-9.]+)\s*(B|KB|MB|GB|TB|PB|KiB|MiB|GiB|TiB|PiB)?$`)
	m := re.FindStringSubmatch(s)
	if len(m) < 2 {
		return 0
	}
	n, _ := strconv.ParseFloat(m[1], 64)
	unit := strings.ToLower(m[2])
	mul := float64(1)
	switch unit {
	case "kb":
		mul = 1000
	case "mb":
		mul = 1000 * 1000
	case "gb":
		mul = 1000 * 1000 * 1000
	case "tb":
		mul = 1000 * 1000 * 1000 * 1000
	case "pb":
		mul = 1000 * 1000 * 1000 * 1000 * 1000
	case "kib":
		mul = 1024
	case "mib":
		mul = 1024 * 1024
	case "gib":
		mul = 1024 * 1024 * 1024
	case "tib":
		mul = 1024 * 1024 * 1024 * 1024
	case "pib":
		mul = 1024 * 1024 * 1024 * 1024 * 1024
	}
	if n*mul > float64(math.MaxInt64) {
		return math.MaxInt64
	}
	return int64(n * mul)
}

func looksLikeLogin(body []byte, finalURL string, desc, generic model.PluginDescriptor) bool {
	u := strings.ToLower(finalURL)
	if strings.Contains(u, "login") || strings.Contains(u, "takelogin") || strings.Contains(u, "signin") {
		return true
	}
	raw := string(body)
	pats := append([]string{}, generic.LoginRegex...)
	pats = append(pats, desc.LoginRegex...)
	for _, p := range pats {
		if re, err := regexp.Compile(p); err == nil && re.MatchString(raw) {
			return true
		}
	}
	return false
}

func discoverUserPath(body []byte) string {
	m := userDetailsRE.FindSubmatch(body)
	if len(m) >= 2 {
		return html.UnescapeString(string(m[1]))
	}
	return ""
}

func cleanUsername(s string) string {
	s = strings.TrimSpace(s)
	bad := map[string]bool{"span": true, "div": true, "td": true, "tr": true, "table": true, "a": true, "strong": true, "b": true, "font": true}
	if bad[strings.ToLower(s)] {
		return ""
	}
	if len([]rune(s)) > 40 {
		return ""
	}
	return s
}

func parseStats(site model.Site, body []byte, desc, generic model.PluginDescriptor) model.Stat {
	raw := string(body)
	plain := plainText(body)
	fields := mergeFields(generic, desc)
	up := parseSize(firstMatch(fields["uploaded"], raw, plain))
	down := parseSize(firstMatch(fields["downloaded"], raw, plain))
	ratio, inf := parseRatio(firstMatch(fields["ratio"], raw, plain))
	bonus := parseNumber(firstMatch(fields["bonus"], raw, plain))
	seedRaw := firstMatch(fields["seeding"], raw, plain)
	seedSizeRaw := firstMatch(fields["seeding_size"], raw, plain)
	seed := int(parseNumber(seedRaw))
	seedSize := parseSize(seedSizeRaw)
	level := strings.TrimSpace(firstMatch(fields["user_level"], raw, plain))
	uid := strings.TrimSpace(firstMatch(fields["uid"], raw, plain))
	user := cleanUsername(firstMatch(fields["username"], raw, plain))
	if user == "" {
		if m := titleRE.FindSubmatch(body); len(m) >= 2 {
			t := strings.TrimSpace(html.UnescapeString(tagRE.ReplaceAllString(string(m[1]), "")))
			if idx := strings.Index(t, " - "); idx > 1 && idx < 40 {
				user = cleanUsername(t[:idx])
			}
		}
	}
	return model.Stat{
		SiteID: site.ID, At: time.Now(), Username: user,
		Uploaded: up, Downloaded: down, Ratio: ratio, RatioInf: inf,
		Bonus: bonus, Seeding: seed, SeedingSize: seedSize,
		SeedingKnown: seedRaw != "", SeedingSizeKnown: seedSizeRaw != "",
		UserLevel: level, UID: uid,
	}
}

var seedingCountHTMLRE = regexp.MustCompile(`(?is)<b[^>]*>\s*([0-9][0-9,]*)\s*</b>\s*(?:条|个)?\s*(?:记录|records?|torrents?)`)
var seedingCountTextRE = regexp.MustCompile(`(?i)([0-9][0-9,]*)\s*(?:条|个)?\s*(?:记录|records?|torrents?)`)
var seedingSizeRE = regexp.MustCompile(`(?i)(?:总(?:计)?(?:大小|体积)|total\s*(?:size|volume))\s*[:：]?\s*([0-9.,]+\s*(?:KiB|MiB|GiB|TiB|PiB|KB|MB|GB|TB|PB|B))`)
var noSeedingRecordRE = regexp.MustCompile(`(?i)(?:没有|暂无|无)\s*(?:相关)?\s*(?:记录|做种|种子)|no\s+(?:seeding\s+)?(?:records?|torrents?)`)

func parseSeedingSummary(body []byte) (count int, size int64, countKnown, sizeKnown bool) {
	raw := string(body)
	plain := strings.TrimSpace(plainText(body))
	match := seedingCountHTMLRE.FindStringSubmatch(raw)
	if len(match) < 2 {
		match = seedingCountTextRE.FindStringSubmatch(plain)
	}
	if len(match) >= 2 {
		count = int(parseNumber(match[1]))
		countKnown = true
	} else if noSeedingRecordRE.MatchString(plain) {
		countKnown = true
		sizeKnown = true
	}
	if match := seedingSizeRE.FindStringSubmatch(plain); len(match) >= 2 {
		size = parseSize(match[1])
		sizeKnown = true
	}
	if countKnown && count == 0 {
		sizeKnown = true
	}
	return
}

func uidFromURLish(raw string) string {
	raw = strings.TrimSpace(html.UnescapeString(raw))
	if raw == "" {
		return ""
	}
	if u, err := url.Parse(raw); err == nil {
		for _, key := range []string{"id", "userid", "user_id"} {
			if id := strings.TrimSpace(u.Query().Get(key)); id != "" {
				if _, err := strconv.ParseUint(id, 10, 64); err == nil {
					return id
				}
			}
		}
	}
	if match := regexp.MustCompile(`(?i)/users?/([0-9]+)`).FindStringSubmatch(raw); len(match) >= 2 {
		return match[1]
	}
	return ""
}

func (c *Collector) enrichSeeding(ctx context.Context, base, cookie string, stat model.Stat, desc, generic model.PluginDescriptor) model.Stat {
	if stat.UID == "" || (stat.SeedingKnown && stat.SeedingSizeKnown) {
		return stat
	}
	target, err := joinURL(base, "/getusertorrentlistajax.php?userid="+url.QueryEscape(stat.UID)+"&type=seeding")
	if err != nil {
		return stat
	}
	seedCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	body, status, finalURL, err := c.request(seedCtx, target, cookie, http.MethodGet)
	if err != nil || status < 200 || status >= 400 || looksLikeLogin(body, finalURL, desc, generic) {
		return stat
	}
	count, size, countKnown, sizeKnown := parseSeedingSummary(body)
	if countKnown {
		stat.Seeding = count
		stat.SeedingKnown = true
	}
	if sizeKnown {
		stat.SeedingSize = size
		stat.SeedingSizeKnown = true
	}
	return stat
}

func hasUsefulStats(st model.Stat) bool {
	return st.Uploaded > 0 || st.Downloaded > 0 || st.Ratio > 0 || st.RatioInf || st.Bonus > 0 || st.Seeding > 0 || st.SeedingSize > 0 || st.UserLevel != "" || st.Username != ""
}

func (c *Collector) TestAndCollect(ctx context.Context, site model.Site) (TestResult, error) {
	base, err := normalizeBase(site.BaseURL)
	if err != nil {
		return TestResult{}, err
	}
	cookie, err := security.DecryptString(c.key, site.CookieCipher)
	if err != nil {
		return TestResult{}, fmt.Errorf("Cookie 解密失败: %w", err)
	}

	desc, ok := c.reg.Get(site.PluginID)
	if !ok {
		return TestResult{}, fmt.Errorf("找不到插件 %q", site.PluginID)
	}
	generic, _ := c.reg.Get("generic-nexusphp")

	homeBody, status, finalURL, err := c.request(ctx, base, cookie, http.MethodGet)
	if err != nil {
		return TestResult{}, fmt.Errorf("无法访问站点: %w", err)
	}
	if status < 200 || status >= 400 {
		return TestResult{}, fmt.Errorf("站点返回 HTTP %d", status)
	}
	if looksLikeLogin(homeBody, finalURL, desc, generic) {
		return TestResult{}, errors.New("Cookie 可能已失效：站点返回了登录页面")
	}

	path := strings.TrimSpace(site.UserPath)
	if path == "" {
		path = strings.TrimSpace(desc.UserPath)
	}
	if path == "" {
		path = discoverUserPath(homeBody)
	}

	body := homeBody
	usedPath := "/"
	if path != "" {
		target, err := joinURL(base, path)
		if err == nil {
			if b, st, fu, e := c.request(ctx, target, cookie, http.MethodGet); e == nil && st >= 200 && st < 400 && !looksLikeLogin(b, fu, desc, generic) {
				body, status, finalURL, usedPath = b, st, fu, path
			}
		}
	}

	stat := parseStats(site, body, desc, generic)
	if !hasUsefulStats(stat) && string(body) != string(homeBody) {
		homeStat := parseStats(site, homeBody, desc, generic)
		if hasUsefulStats(homeStat) {
			stat = homeStat
			usedPath = "/"
		}
	}
	if uid := uidFromURLish(usedPath); uid != "" {
		stat.UID = uid
	} else if uid := uidFromURLish(finalURL); uid != "" {
		stat.UID = uid
	}
	stat = c.enrichSeeding(ctx, base, cookie, stat, desc, generic)
	if !hasUsefulStats(stat) {
		return TestResult{
			Stat: stat, HTTPStatus: status, FinalURL: finalURL, UsedPath: usedPath,
			Message: "网络与 Cookie 正常，但没有识别到账号数据。请在站点设置填写用户详情路径，或安装/调整站点插件规则。",
		}, errors.New("连通成功但数据解析失败")
	}
	return TestResult{
		Stat: stat, HTTPStatus: status, FinalURL: finalURL, UsedPath: usedPath,
		Message: "连接、Cookie 与数据解析均正常",
	}, nil
}

func (c *Collector) SignIn(ctx context.Context, site model.Site) (string, error) {
	base, err := normalizeBase(site.BaseURL)
	if err != nil {
		return "", err
	}
	cookie, err := security.DecryptString(c.key, site.CookieCipher)
	if err != nil {
		return "", err
	}
	desc, ok := c.reg.Get(site.PluginID)
	if !ok {
		return "", errors.New("plugin not found")
	}
	generic, _ := c.reg.Get("generic-nexusphp")
	path := strings.TrimSpace(site.SignPath)
	if path == "" {
		path = strings.TrimSpace(desc.SignPath)
	}
	if path == "" {
		return "", errors.New("该站点没有配置签到路径")
	}
	method := strings.ToUpper(strings.TrimSpace(site.SignMethod))
	if method == "" {
		method = strings.ToUpper(strings.TrimSpace(desc.SignMethod))
	}
	if method == "" {
		method = http.MethodGet
	}
	if method != http.MethodGet && method != http.MethodPost {
		return "", errors.New("签到方式仅支持 GET/POST")
	}
	target, err := joinURL(base, path)
	if err != nil {
		return "", err
	}
	body, status, finalURL, err := c.request(ctx, target, cookie, method)
	if err != nil {
		return "", err
	}
	if status < 200 || status >= 400 {
		return "", fmt.Errorf("签到返回 HTTP %d", status)
	}
	if looksLikeLogin(body, finalURL, desc, generic) {
		return "", errors.New("Cookie 已失效")
	}
	success := strings.TrimSpace(site.SignSuccessRegex)
	if success == "" {
		success = strings.TrimSpace(desc.SignSuccessRegex)
	}
	if success != "" {
		re, err := regexp.Compile(success)
		if err != nil {
			return "", errors.New("签到成功规则无效")
		}
		if !re.Match(body) {
			return "", errors.New("签到请求完成，但没有匹配成功标记")
		}
	}
	msg := strings.TrimSpace(plainText(body))
	if len([]rune(msg)) > 100 {
		msg = string([]rune(msg)[:100]) + "…"
	}
	if msg == "" {
		msg = "签到请求成功"
	}
	return msg, nil
}
