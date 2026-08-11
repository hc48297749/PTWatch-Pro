package collector

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"math"
	"net"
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

const desktopUserAgent = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0 Safari/537.36"

func New(reg *plugin.Registry, key []byte) *Collector {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DialContext = (&net.Dialer{Timeout: 12 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	transport.TLSHandshakeTimeout = 12 * time.Second
	transport.ResponseHeaderTimeout = 32 * time.Second
	transport.IdleConnTimeout = 90 * time.Second
	transport.MaxIdleConnsPerHost = 4
	return &Collector{
		reg: reg,
		key: key,
		client: &http.Client{
			// U2 偶尔首包较慢，旧版 18 秒总超时会在响应头到达前误判失败。
			Timeout:   38 * time.Second,
			Transport: transport,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 8 {
					return errors.New("too many redirects")
				}
				return nil
			},
		},
	}
}

func friendlyNetworkError(err error) error {
	if err == nil {
		return nil
	}
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		return fmt.Errorf("DNS 解析失败，请检查 NAS 或容器的 DNS 设置: %w", err)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("连接超时，站点响应较慢或 NAS 网络不可用: %w", err)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("网络连接超时，请检查 NAS 网络、DNS 与代理设置: %w", err)
	}
	return err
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
	req.Header.Set("User-Agent", desktopUserAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/json;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "zh-CN,zh;q=0.9,en;q=0.5")
	req.Header.Set("Cache-Control", "no-cache")
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, 0, "", friendlyNetworkError(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
	if err != nil {
		return nil, resp.StatusCode, resp.Request.URL.String(), friendlyNetworkError(err)
	}
	return b, resp.StatusCode, resp.Request.URL.String(), nil
}

func retryableSiteResponse(status int, err error) bool {
	if status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout {
		return true
	}
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var netErr net.Error
	return errors.As(err, &netErr) && (netErr.Timeout() || netErr.Temporary())
}

func (c *Collector) requestSite(ctx context.Context, desc model.PluginDescriptor, rawURL, cookie, method string) ([]byte, int, string, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 42*time.Second)
		defer cancel()
	}
	attempts := 1
	if desc.ID == "u2" {
		// U2 的边缘节点偶尔会短暂 502/超时；仅重试一次，且始终受外层 42 秒上下文约束。
		attempts = 2
	}
	var body []byte
	var status int
	var finalURL string
	var err error
	for attempt := 0; attempt < attempts; attempt++ {
		body, status, finalURL, err = c.request(ctx, rawURL, cookie, method)
		if !retryableSiteResponse(status, err) || attempt == attempts-1 {
			return body, status, finalURL, err
		}
		timer := time.NewTimer(350 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			return body, status, finalURL, friendlyNetworkError(ctx.Err())
		case <-timer.C:
		}
	}
	return body, status, finalURL, err
}

var tagRE = regexp.MustCompile(`(?s)<[^>]*>`)
var wsRE = regexp.MustCompile(`\s+`)
var userDetailsRE = regexp.MustCompile(`(?i)(?:href=["']?)([^"' >]*(?:userdetails\.php\?id=\d+|/users?/\d+)[^"' >]*)`)
var userAnchorRE = regexp.MustCompile(`(?is)<a\b[^>]*\bhref\s*=\s*(?:"([^"]+)"|'([^']+)'|([^\s>]+))[^>]*>(.*?)</a>`)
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
	if strings.Contains(u, "login") || strings.Contains(u, "takelogin") || strings.Contains(u, "signin") || strings.Contains(u, "portal.php") {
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
	if path, _, _ := identityFromUserLink(body); path != "" {
		return path
	}
	m := userDetailsRE.FindSubmatch(body)
	if len(m) >= 2 {
		return html.UnescapeString(string(m[1]))
	}
	return ""
}

func cleanUsername(s string) string {
	s = strings.TrimSpace(wsRE.ReplaceAllString(html.UnescapeString(s), " "))
	bad := map[string]bool{
		"span": true, "div": true, "td": true, "tr": true, "table": true, "a": true,
		"strong": true, "b": true, "font": true, "用户": true, "用户名": true,
		"username": true, "个人资料": true, "查看资料": true, "详细资料": true,
		"詳細資料": true, "profile": true,
	}
	if bad[strings.ToLower(s)] {
		return ""
	}
	if len([]rune(s)) == 0 || len([]rune(s)) > 40 {
		return ""
	}
	if _, err := strconv.ParseUint(s, 10, 64); err == nil {
		return ""
	}
	return s
}

func identityFromUserLink(body []byte) (path, uid, username string) {
	bestScore := -1
	for _, match := range userAnchorRE.FindAllSubmatch(body, -1) {
		if len(match) < 5 {
			continue
		}
		href := ""
		for _, candidate := range match[1:4] {
			if len(candidate) > 0 {
				href = html.UnescapeString(string(candidate))
				break
			}
		}
		id := uidFromURLish(href)
		if id == "" {
			continue
		}
		candidate := cleanUsername(plainText(match[4]))
		score := 1
		anchor := strings.ToLower(string(match[0]))
		if candidate != "" {
			score += 2
		}
		for _, marker := range []string{"username", "user-name", "user_name", "user-info", "userinfo", "_name", "nexusmaster_name"} {
			if strings.Contains(anchor, marker) {
				score += 8
				break
			}
		}
		if score > bestScore {
			path, uid, username, bestScore = href, id, candidate, score
		}
	}
	return path, uid, username
}

func numericUID(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 20 {
		return ""
	}
	if _, err := strconv.ParseUint(raw, 10, 64); err == nil {
		return raw
	}
	return ""
}

func uidFromCookie(raw string) string {
	for _, part := range strings.Split(raw, ";") {
		pair := strings.SplitN(strings.TrimSpace(part), "=", 2)
		if len(pair) != 2 {
			continue
		}
		key := strings.ToLower(strings.TrimSpace(pair[0]))
		if key != "uid" && key != "userid" && key != "user_id" && key != "c_secure_uid" {
			continue
		}
		value, err := url.QueryUnescape(strings.TrimSpace(pair[1]))
		if err != nil {
			value = strings.TrimSpace(pair[1])
		}
		if id := numericUID(value); id != "" {
			return id
		}
		// NexusPHP 常把 c_secure_uid 保存成 Base64；只接受解码后的纯数字，避免误识别其他 Cookie。
		for _, encoding := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
			if decoded, err := encoding.DecodeString(value); err == nil {
				if id := numericUID(string(decoded)); id != "" {
					return id
				}
			}
		}
	}
	return ""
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
	_, linkedUID, linkedUser := identityFromUserLink(body)
	if uid == "" {
		uid = linkedUID
	}
	if user == "" {
		user = linkedUser
	}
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

func mergeMissingStats(primary, fallback model.Stat) model.Stat {
	if primary.Username == "" {
		primary.Username = fallback.Username
	}
	if primary.Uploaded == 0 {
		primary.Uploaded = fallback.Uploaded
	}
	if primary.Downloaded == 0 {
		primary.Downloaded = fallback.Downloaded
	}
	if primary.Ratio == 0 && !primary.RatioInf {
		primary.Ratio = fallback.Ratio
		primary.RatioInf = fallback.RatioInf
	}
	if primary.Bonus == 0 {
		primary.Bonus = fallback.Bonus
	}
	if !primary.SeedingKnown && fallback.SeedingKnown {
		primary.Seeding = fallback.Seeding
		primary.SeedingKnown = true
	}
	if !primary.SeedingSizeKnown && fallback.SeedingSizeKnown {
		primary.SeedingSize = fallback.SeedingSize
		primary.SeedingSizeKnown = true
	}
	if primary.UserLevel == "" {
		primary.UserLevel = fallback.UserLevel
	}
	if primary.UID == "" {
		primary.UID = fallback.UID
	}
	return primary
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
	body, status, finalURL, err := c.requestSite(seedCtx, desc, target, cookie, http.MethodGet)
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

type mteamValue struct {
	value   string
	present bool
}

func (v *mteamValue) UnmarshalJSON(raw []byte) error {
	v.present = true
	raw = bytes.TrimSpace(raw)
	if bytes.Equal(raw, []byte("null")) {
		v.value = ""
		return nil
	}
	if len(raw) > 0 && raw[0] == '"' {
		return json.Unmarshal(raw, &v.value)
	}
	v.value = string(raw)
	return nil
}

func (v mteamValue) String() string { return strings.TrimSpace(v.value) }

type mteamEnvelope struct {
	Code    mteamValue      `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data"`
}

type mteamProfile struct {
	ID          mteamValue `json:"id"`
	Username    string     `json:"username"`
	Role        mteamValue `json:"role"`
	MemberCount struct {
		Uploaded   mteamValue `json:"uploaded"`
		Downloaded mteamValue `json:"downloaded"`
		Bonus      mteamValue `json:"bonus"`
		ShareRate  mteamValue `json:"shareRate"`
	} `json:"memberCount"`
}

type mteamPeerStatistics struct {
	SeederCount mteamValue `json:"seederCount"`
	SeederSize  mteamValue `json:"seederSize"`
}

func mteamCodeOK(code mteamValue) bool {
	v := strings.ToLower(code.String())
	return code.present && (v == "0" || v == "200" || v == "success")
}

func shortAPIMessage(v string) string {
	v = strings.TrimSpace(wsRE.ReplaceAllString(v, " "))
	if len([]rune(v)) > 160 {
		v = string([]rune(v)[:160]) + "…"
	}
	return v
}

func (c *Collector) mteamPost(ctx context.Context, target, apiKey string, dst any) (int, string, error) {
	if strings.TrimSpace(apiKey) == "" {
		return 0, "", errors.New("M-Team API Key 为空")
	}
	if strings.ContainsAny(apiKey, "\r\n") {
		return 0, "", errors.New("M-Team API Key 格式无效")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader([]byte("{}")))
	if err != nil {
		return 0, "", err
	}
	if req.URL.Scheme != "https" {
		host := req.URL.Hostname()
		ip := net.ParseIP(host)
		if !strings.EqualFold(host, "localhost") && (ip == nil || !ip.IsLoopback()) {
			return 0, "", errors.New("M-Team API 地址必须使用 HTTPS")
		}
	}
	req.Header.Set("User-Agent", desktopUserAgent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", apiKey)
	apiClient := *c.client
	apiClient.CheckRedirect = func(next *http.Request, via []*http.Request) error {
		if len(via) >= 8 {
			return errors.New("M-Team API 跳转次数过多")
		}
		if len(via) > 0 && via[0].URL.Scheme == "https" && next.URL.Scheme != "https" {
			return errors.New("M-Team API 拒绝降级到 HTTP")
		}
		if len(via) > 0 && !strings.EqualFold(next.URL.Host, via[0].URL.Host) {
			return errors.New("M-Team API 拒绝跨域跳转")
		}
		return nil
	}
	resp, err := apiClient.Do(req)
	if err != nil {
		return 0, "", fmt.Errorf("无法访问 M-Team API: %w", err)
	}
	defer resp.Body.Close()
	finalURL := target
	if resp.Request != nil && resp.Request.URL != nil {
		finalURL = resp.Request.URL.String()
	}
	body, readErr := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024))
	if readErr != nil {
		return resp.StatusCode, finalURL, fmt.Errorf("读取 M-Team API 响应失败: %w", readErr)
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return resp.StatusCode, finalURL, fmt.Errorf("M-Team API Key 无效或无权限（HTTP %d）", resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return resp.StatusCode, finalURL, fmt.Errorf("M-Team API 返回 HTTP %d", resp.StatusCode)
	}
	var envelope mteamEnvelope
	if err := json.Unmarshal(body, &envelope); err != nil {
		return resp.StatusCode, finalURL, errors.New("M-Team API 返回的不是有效 JSON，请确认填写的是 API 地址")
	}
	if !mteamCodeOK(envelope.Code) {
		message := shortAPIMessage(envelope.Message)
		message = strings.ReplaceAll(message, apiKey, "[redacted]")
		if message == "" {
			message = "未知错误"
		}
		return resp.StatusCode, finalURL, fmt.Errorf("M-Team API 拒绝请求（代码 %s）：%s", envelope.Code.String(), message)
	}
	if len(envelope.Data) == 0 || bytes.Equal(bytes.TrimSpace(envelope.Data), []byte("null")) {
		return resp.StatusCode, finalURL, errors.New("M-Team API 响应缺少 data")
	}
	if err := json.Unmarshal(envelope.Data, dst); err != nil {
		return resp.StatusCode, finalURL, errors.New("M-Team API 账号数据格式无法识别")
	}
	return resp.StatusCode, finalURL, nil
}

func mteamInt64(v mteamValue) (int64, bool) {
	raw := strings.TrimSpace(strings.ReplaceAll(v.String(), ",", ""))
	if !v.present || raw == "" {
		return 0, false
	}
	if n, err := strconv.ParseInt(raw, 10, 64); err == nil {
		return n, n >= 0
	}
	n, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(n) || n < 0 {
		return 0, false
	}
	if n > float64(math.MaxInt64) {
		return math.MaxInt64, true
	}
	return int64(n), true
}

func mteamRoleName(role string) string {
	roles := map[string]string{
		"1": "User", "2": "Power User", "3": "Elite User", "4": "Crazy User",
		"5": "Insane User", "6": "Veteran User", "7": "Extreme User", "8": "Ultimate User",
		"9": "Nexus Master", "10": "VIP", "11": "Retiree", "12": "Uploader",
		"13": "Moderator", "14": "Administrator", "15": "Sysop",
	}
	if name := roles[strings.TrimSpace(role)]; name != "" {
		return name
	}
	return strings.TrimSpace(role)
}

func (c *Collector) collectMTeam(ctx context.Context, site model.Site, base, apiKey string) (TestResult, error) {
	profileURL, err := joinURL(base, "/api/member/profile")
	if err != nil {
		return TestResult{}, err
	}
	var profile mteamProfile
	status, finalURL, err := c.mteamPost(ctx, profileURL, apiKey, &profile)
	if err != nil {
		return TestResult{HTTPStatus: status, FinalURL: finalURL, UsedPath: "/api/member/profile", Message: err.Error()}, err
	}
	uploaded, uploadedKnown := mteamInt64(profile.MemberCount.Uploaded)
	downloaded, downloadedKnown := mteamInt64(profile.MemberCount.Downloaded)
	if strings.TrimSpace(profile.Username) == "" && profile.ID.String() == "" && !uploadedKnown && !downloadedKnown {
		err := errors.New("M-Team API 已连接，但账号资料格式无法识别")
		return TestResult{HTTPStatus: status, FinalURL: finalURL, UsedPath: "/api/member/profile", Message: err.Error()}, err
	}
	ratio, ratioInf := parseRatio(profile.MemberCount.ShareRate.String())
	stat := model.Stat{
		SiteID: site.ID, At: time.Now(), Username: strings.TrimSpace(profile.Username), UID: profile.ID.String(),
		Uploaded: uploaded, Downloaded: downloaded, Ratio: ratio, RatioInf: ratioInf,
		Bonus: parseNumber(profile.MemberCount.Bonus.String()), UserLevel: mteamRoleName(profile.Role.String()),
	}

	message := "连接、API Key 与账号数据解析均正常"
	peerURL, joinErr := joinURL(base, "/api/tracker/myPeerStatistics")
	if joinErr == nil {
		var peer mteamPeerStatistics
		if _, _, peerErr := c.mteamPost(ctx, peerURL, apiKey, &peer); peerErr == nil {
			if value, known := mteamInt64(peer.SeederCount); known {
				if value > int64(math.MaxInt) {
					value = int64(math.MaxInt)
				}
				stat.Seeding = int(value)
				stat.SeedingKnown = true
			}
			if value, known := mteamInt64(peer.SeederSize); known {
				stat.SeedingSize = value
				stat.SeedingSizeKnown = true
			}
		} else {
			message += "；做种统计接口暂时不可用"
		}
	}
	return TestResult{Stat: stat, HTTPStatus: status, FinalURL: finalURL, UsedPath: "/api/member/profile", Message: message}, nil
}

func hasUsefulStats(st model.Stat) bool {
	return st.Uploaded > 0 || st.Downloaded > 0 || st.Ratio > 0 || st.RatioInf || st.Bonus > 0 || st.SeedingKnown || st.SeedingSizeKnown
}

func (c *Collector) TestAndCollect(ctx context.Context, site model.Site) (TestResult, error) {
	desc, ok := c.reg.Get(site.PluginID)
	if !ok {
		return TestResult{}, fmt.Errorf("找不到插件 %q", site.PluginID)
	}
	base, err := normalizeBase(site.BaseURL)
	if err != nil {
		return TestResult{}, err
	}
	if desc.AuthMethod == model.AuthMethodAPIKey {
		apiKey, err := security.DecryptString(c.key, site.APIKeyCipher)
		if err != nil {
			return TestResult{}, fmt.Errorf("API Key 解密失败: %w", err)
		}
		switch desc.Adapter {
		case "mteam":
			return c.collectMTeam(ctx, site, base, apiKey)
		default:
			return TestResult{}, fmt.Errorf("站点插件需要尚未安装的 API 适配器 %q", desc.Adapter)
		}
	}
	if desc.Adapter != "nexusphp" {
		return TestResult{}, fmt.Errorf("站点插件需要尚未安装的采集适配器 %q", desc.Adapter)
	}
	cookie, err := security.DecryptString(c.key, site.CookieCipher)
	if err != nil {
		return TestResult{}, fmt.Errorf("Cookie 解密失败: %w", err)
	}
	generic, _ := c.reg.Get("generic-nexusphp")
	path := strings.TrimSpace(site.UserPath)
	if path == "" {
		path = strings.TrimSpace(desc.UserPath)
	}
	if path == "" {
		if uid := uidFromCookie(cookie); uid != "" {
			// 已能从 Cookie 安全取得 UID 时直接读取详情页，避免 U2 首页慢响应拖垮整个测试。
			path = "/userdetails.php?id=" + url.QueryEscape(uid)
		}
	}

	var stat model.Stat
	var status int
	var finalURL string
	usedPath := path
	detailNote := ""
	if path != "" {
		target, err := joinURL(base, path)
		if err != nil {
			return TestResult{}, fmt.Errorf("用户详情路径无效: %w", err)
		}
		body, st, fu, requestErr := c.requestSite(ctx, desc, target, cookie, http.MethodGet)
		status, finalURL = st, fu
		if requestErr != nil {
			return TestResult{HTTPStatus: status, FinalURL: finalURL, UsedPath: path}, fmt.Errorf("无法访问用户详情页: %w", requestErr)
		}
		if status < 200 || status >= 400 {
			return TestResult{HTTPStatus: status, FinalURL: finalURL, UsedPath: path}, fmt.Errorf("用户详情页返回 HTTP %d", status)
		}
		if looksLikeLogin(body, finalURL, desc, generic) {
			return TestResult{HTTPStatus: status, FinalURL: finalURL, UsedPath: path}, errors.New("Cookie 可能已失效：站点返回了登录页面")
		}
		stat = parseStats(site, body, desc, generic)
	} else {
		homeBody, st, fu, requestErr := c.requestSite(ctx, desc, base, cookie, http.MethodGet)
		status, finalURL, usedPath = st, fu, "/"
		if requestErr != nil {
			return TestResult{HTTPStatus: status, FinalURL: finalURL, UsedPath: usedPath}, fmt.Errorf("无法访问站点: %w", requestErr)
		}
		if status < 200 || status >= 400 {
			return TestResult{HTTPStatus: status, FinalURL: finalURL, UsedPath: usedPath}, fmt.Errorf("站点返回 HTTP %d", status)
		}
		if looksLikeLogin(homeBody, finalURL, desc, generic) {
			return TestResult{HTTPStatus: status, FinalURL: finalURL, UsedPath: usedPath}, errors.New("Cookie 可能已失效：站点返回了登录页面")
		}
		homeStat := parseStats(site, homeBody, desc, generic)
		stat = homeStat
		path = discoverUserPath(homeBody)
		if path != "" {
			target, joinErr := joinURL(base, path)
			if joinErr == nil {
				body, detailStatus, detailURL, detailErr := c.requestSite(ctx, desc, target, cookie, http.MethodGet)
				switch {
				case detailErr != nil:
					detailNote = "；用户详情页暂时不可用，已使用首页数据"
				case detailStatus < 200 || detailStatus >= 400:
					detailNote = fmt.Sprintf("；用户详情页返回 HTTP %d，已使用首页数据", detailStatus)
				case looksLikeLogin(body, detailURL, desc, generic):
					return TestResult{HTTPStatus: detailStatus, FinalURL: detailURL, UsedPath: path}, errors.New("Cookie 可能已失效：用户详情页返回了登录页面")
				default:
					stat = mergeMissingStats(parseStats(site, body, desc, generic), homeStat)
					status, finalURL, usedPath = detailStatus, detailURL, path
				}
			}
		}
	}
	if uid := uidFromURLish(usedPath); uid != "" {
		stat.UID = uid
	} else if uid := uidFromURLish(finalURL); uid != "" {
		stat.UID = uid
	} else if uid := uidFromCookie(cookie); uid != "" {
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
		Message: "连接、Cookie 与数据解析均正常" + detailNote,
	}, nil
}

func (c *Collector) SignIn(ctx context.Context, site model.Site) (string, error) {
	desc, ok := c.reg.Get(site.PluginID)
	if !ok {
		return "", errors.New("plugin not found")
	}
	if desc.AuthMethod == model.AuthMethodAPIKey {
		return "", errors.New("API 站点不支持 Cookie 自动签到")
	}
	base, err := normalizeBase(site.BaseURL)
	if err != nil {
		return "", err
	}
	cookie, err := security.DecryptString(c.key, site.CookieCipher)
	if err != nil {
		return "", err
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
	body, status, finalURL, err := c.requestSite(ctx, desc, target, cookie, method)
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
