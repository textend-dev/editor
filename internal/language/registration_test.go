package language

import (
	"os"
	"path/filepath"
	"testing"
)

// TestServerRoot 优先级高的标记可越过子包，同一优先级只看目录远近。
func TestServerRoot(t *testing.T) {
	project := t.TempDir()
	pkg := filepath.Join(project, "packages", "app")
	source := filepath.Join(pkg, "src")

	if err := os.MkdirAll(source, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(project, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{
		filepath.Join(project, "go.work"),
		filepath.Join(pkg, "go.mod"),
		filepath.Join(project, "pnpm-lock.yaml"),
		filepath.Join(pkg, "bun.lock"),
		filepath.Join(source, "package.json"),
	} {
		if err := os.WriteFile(path, nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(source, "main.ts")

	for _, test := range []struct {
		markers [][]string
		want    string
	}{
		{[][]string{{"go.work"}, {"go.mod"}}, project},
		{[][]string{{"pnpm-lock.yaml"}, {"package.json"}}, project},
		{[][]string{{"pnpm-lock.yaml", "bun.lock"}, {"package.json"}}, pkg},
		{[][]string{{"yarn.lock"}, {"package.json"}}, source},
		{[][]string{{".git"}}, project},
		{[][]string{{"missing.marker"}}, ""},
		{nil, ""},
	} {
		server := Server{RootMarkers: test.markers}

		if got := server.Root(path); got != test.want {
			t.Errorf("标记 %v 找到根目录 %q，应为 %q", test.markers, got, test.want)
		}
	}
	server := Server{RootMarkers: [][]string{{"go.mod"}}}

	if got := server.Root(""); got != "" {
		t.Fatalf("无路径文档错误地使用了当前工作目录中的项目 %q", got)
	}
}
