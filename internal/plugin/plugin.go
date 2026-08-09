package plugin

import (
	"embed"
	"encoding/json"
	"errors"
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
			out[d.ID] = d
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
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func (r *Registry) Get(id string) (model.PluginDescriptor, bool) {
	d, ok := r.allMap()[id]
	return d, ok
}

func (r *Registry) GuessByURL(raw string) string {
	host := strings.ToLower(raw)
	for _, d := range r.List() {
		for _, domain := range d.Domains {
			if domain != "" && strings.Contains(host, strings.ToLower(domain)) {
				return d.ID
			}
		}
	}
	return "generic-nexusphp"
}
