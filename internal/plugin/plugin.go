package plugin

import (
	"embed"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"ptwatchpro/internal/model"
)

//go:embed builtin/*.json
var builtinFS embed.FS

type Registry struct {
	builtin map[string]model.PluginDescriptor
	dataDir string
}

func normalizeDescriptor(d model.PluginDescriptor) model.PluginDescriptor {
	d.Kind = strings.ToLower(strings.TrimSpace(d.Kind))
	if d.Kind == "" {
		// 兼容 v2.1.1 以前没有 kind 字段的站点插件。
		d.Kind = model.PluginKindSite
	}
	if d.Kind == model.PluginKindSite && strings.TrimSpace(d.AuthMethod) == "" {
		d.AuthMethod = model.AuthMethodCookie
	}
	d.AuthMethod = strings.ToLower(strings.TrimSpace(d.AuthMethod))
	d.Adapter = strings.ToLower(strings.TrimSpace(d.Adapter))
	if d.Kind == model.PluginKindSite && d.Adapter == "" {
		if d.ID == "mteam" {
			d.Adapter = "mteam"
		} else if d.AuthMethod == model.AuthMethodCookie {
			d.Adapter = "nexusphp"
		}
	}
	d.DefaultBaseURL = strings.TrimSpace(d.DefaultBaseURL)
	if len(d.Capabilities) == 0 && d.Kind == model.PluginKindSite {
		d.Capabilities = []string{"site.collect"}
		if d.AuthMethod == model.AuthMethodCookie {
			d.Capabilities = append(d.Capabilities, "site.signin")
		}
	}
	return d
}

func validDescriptor(d model.PluginDescriptor) bool {
	switch d.Kind {
	case model.PluginKindSite:
		return (d.AuthMethod == model.AuthMethodCookie || d.AuthMethod == model.AuthMethodAPIKey) && d.Adapter != ""
	case model.PluginKindGeneral:
		return true
	default:
		return false
	}
}

func New(dataDir string) (*Registry, error) {
	r := &Registry{builtin: map[string]model.PluginDescriptor{}, dataDir: dataDir}
	entries, err := builtinFS.ReadDir("builtin")
	if err != nil {
		return nil, err
	}
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		b, err := builtinFS.ReadFile("builtin/" + ent.Name())
		if err != nil {
			return nil, err
		}
		var d model.PluginDescriptor
		if err := json.Unmarshal(b, &d); err != nil {
			return nil, err
		}
		if d.ID == "" || d.Name == "" {
			return nil, errors.New("invalid builtin plugin")
		}
		d = normalizeDescriptor(d)
		if !validDescriptor(d) {
			return nil, errors.New("invalid builtin plugin kind or auth method")
		}
		r.builtin[d.ID] = d
	}
	return r, nil
}

func (r *Registry) allMap() map[string]model.PluginDescriptor {
	out := map[string]model.PluginDescriptor{}
	for k, v := range r.builtin {
		out[k] = v
	}
	customDir := filepath.Join(r.dataDir, "plugins")
	entries, _ := os.ReadDir(customDir)
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(customDir, ent.Name()))
		if err != nil {
			continue
		}
		var d model.PluginDescriptor
		if json.Unmarshal(b, &d) == nil && d.ID != "" && d.Name != "" {
			d = normalizeDescriptor(d)
			if validDescriptor(d) {
				out[d.ID] = d
			}
		}
	}
	return out
}

func (r *Registry) List() []model.PluginDescriptor {
	m := r.allMap()
	out := make([]model.PluginDescriptor, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind == model.PluginKindSite
		}
		return out[i].Name < out[j].Name
	})
	return out
}

func (r *Registry) ListSites() []model.PluginDescriptor {
	all := r.List()
	out := make([]model.PluginDescriptor, 0, len(all))
	for _, d := range all {
		if d.Kind == model.PluginKindSite {
			out = append(out, d)
		}
	}
	return out
}

func (r *Registry) Get(id string) (model.PluginDescriptor, bool) {
	d, ok := r.allMap()[id]
	return d, ok
}

func (r *Registry) GuessByURL(raw string) string {
	value := strings.TrimSpace(raw)
	if !strings.Contains(value, "://") {
		value = "https://" + value
	}
	host := ""
	if parsed, err := url.Parse(value); err == nil {
		host = strings.ToLower(parsed.Hostname())
	}
	for _, d := range r.ListSites() {
		for _, domain := range d.Domains {
			domain = strings.ToLower(strings.TrimSpace(domain))
			if domain != "" && (host == domain || strings.HasSuffix(host, "."+domain)) {
				return d.ID
			}
		}
	}
	return "generic-nexusphp"
}

// SitePresets 返回稳定的内置顺序，并把后来安装的站点插件自动追加进去。
// 站点预设与插件注册中心保持独立，通用插件不会出现在添加站点页面。
func (r *Registry) SitePresets() []model.SitePreset {
	preferred := []struct {
		ID       string
		PluginID string
		Name     string
		Keywords []string
	}{
		{ID: "generic-other", PluginID: "generic-nexusphp", Name: "通用 / 其他站点", Keywords: []string{"其他", "NexusPHP", "自定义"}},
		{ID: "u2", PluginID: "u2", Name: "U2 分享園", Keywords: []string{"U2", "动漫", "dmhy"}},
		{ID: "mteam", PluginID: "mteam", Name: "M-Team（馒头）", Keywords: []string{"馒头", "MTeam", "API"}},
		{ID: "ptfans", PluginID: "ptfans", Name: "PTFans", Keywords: []string{"PTFans"}},
		{ID: "ptzone", PluginID: "ptzone", Name: "PTZone", Keywords: []string{"PTZone"}},
		{ID: "mypt", PluginID: "mypt", Name: "MyPT", Keywords: []string{"MyPT"}},
		{ID: "lajidui", PluginID: "lajidui", Name: "LaJiDui（垃圾堆）", Keywords: []string{"垃圾堆", "LaJiDui"}},
		{ID: "audiences", PluginID: "generic-nexusphp", Name: "Audiences（观众）", Keywords: []string{"观众", "Audiences", "通用规则"}},
		{ID: "btschool", PluginID: "generic-nexusphp", Name: "BTSchool", Keywords: []string{"学校", "BTSchool", "通用规则"}},
		{ID: "chdbits", PluginID: "generic-nexusphp", Name: "CHDBits", Keywords: []string{"CHD", "CHDBits", "通用规则"}},
		{ID: "hdchina", PluginID: "generic-nexusphp", Name: "HDChina", Keywords: []string{"瓷器", "HDChina", "通用规则"}},
		{ID: "hdfans", PluginID: "generic-nexusphp", Name: "HDFans", Keywords: []string{"HDFans", "通用规则"}},
		{ID: "hdhome", PluginID: "generic-nexusphp", Name: "HDHome", Keywords: []string{"家园", "HDHome", "通用规则"}},
		{ID: "hdsky", PluginID: "generic-nexusphp", Name: "HDSky", Keywords: []string{"天空", "HDSky", "通用规则"}},
		{ID: "keepfrds", PluginID: "generic-nexusphp", Name: "KeepFRDS", Keywords: []string{"朋友", "KeepFRDS", "通用规则"}},
		{ID: "lemonhd", PluginID: "generic-nexusphp", Name: "LemonHD", Keywords: []string{"柠檬", "LemonHD", "通用规则"}},
		{ID: "nicept", PluginID: "generic-nexusphp", Name: "NicePT", Keywords: []string{"老师", "NicePT", "通用规则"}},
		{ID: "ourbits", PluginID: "generic-nexusphp", Name: "OurBits", Keywords: []string{"OurBits", "通用规则"}},
		{ID: "pterclub", PluginID: "generic-nexusphp", Name: "PterClub", Keywords: []string{"猫站", "PterClub", "通用规则"}},
		{ID: "ssd", PluginID: "generic-nexusphp", Name: "SSD", Keywords: []string{"SSD", "通用规则"}},
		{ID: "ttg", PluginID: "generic-nexusphp", Name: "TTG", Keywords: []string{"TTG", "通用规则"}},
	}

	seen := map[string]bool{}
	out := make([]model.SitePreset, 0, len(preferred))
	appendPreset := func(id, name string, d model.PluginDescriptor, keywords []string) {
		seen[d.ID] = true
		out = append(out, model.SitePreset{
			ID: id, Name: name, PluginID: d.ID, AuthMethod: d.AuthMethod,
			DefaultBaseURL: d.DefaultBaseURL, Domains: append([]string(nil), d.Domains...),
			Keywords: append(append([]string(nil), keywords...), d.Name, d.ID),
		})
	}
	for _, item := range preferred {
		if d, ok := r.Get(item.PluginID); ok && d.Kind == model.PluginKindSite {
			appendPreset(item.ID, item.Name, d, item.Keywords)
		}
	}
	for _, d := range r.ListSites() {
		if !seen[d.ID] {
			appendPreset("plugin-"+d.ID, d.Name, d, []string{"自定义插件"})
		}
	}
	return out
}

func (r *Registry) GetSitePreset(id string) (model.SitePreset, bool) {
	for _, preset := range r.SitePresets() {
		if preset.ID == id {
			return preset, true
		}
	}
	return model.SitePreset{}, false
}
