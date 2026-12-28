package language

import (
	"slices"
	"testing"

	"github.com/egoist/mygo/ui/editor"
)

// TestMatch 用两种相反的加载顺序核对文件名、通配规则和同优先级冲突。
func TestMatch(t *testing.T) {
	type registration struct {
		owner string
		mode  Mode
	}
	plainJSON := &editor.Language{Name: "JSON"}
	jsonc := &editor.Language{Name: "JSONC"}
	preferred := &editor.Language{Name: "Config"}
	registrations := []registration{
		{"json", Mode{Language: plainJSON, Files: []string{"*.json", "tsconfig.prod.json", "exact"}}},
		{"jsonc", Mode{Language: jsonc, Files: []string{"tsconfig.*.json", "config.*", "config.*.js"}}},
		{"other", Mode{Language: &editor.Language{Name: "AAA"}, Files: []string{"ex[a]ct", "*.js"}}},
		{"beta", Mode{Language: &editor.Language{Name: "Config"}, Files: []string{"config.*"}}},
		{"alpha", Mode{Language: preferred, Files: []string{"config.*"}}},
		{"manual", Mode{Language: &editor.Language{Name: "Manual"}}},
	}
	modes := func(yield func(string, Mode) bool) {
		for _, entry := range registrations {
			if !yield(entry.owner, entry.mode) {
				return
			}
		}
	}

	for range 2 {
		for filename, want := range map[string]*editor.Language{
			"untitled": nil, "Manual": nil, "exact": plainJSON, "data.json": plainJSON,
			"tsconfig.dev.json": jsonc, "tsconfig.prod.json": plainJSON,
			"config.toml": preferred, "config.dev.js": jsonc,
		} {
			if got := Match(filename, modes).Language; got != want {
				t.Errorf("%q 匹配到 %p (%+v)，预期 %p (%+v)", filename, got, got, want, want)
			}
		}
		slices.Reverse(registrations)
	}
}
