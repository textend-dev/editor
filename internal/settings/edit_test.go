package settings

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestEditIncompleteDraft 应用设置保留未写完的内容，扩展配置仍要求完整的 JSON。
func TestEditIncompleteDraft(t *testing.T) {
	const source = `{"theme":"light","tabs":{"width":`
	changes := []Change{{Path: []string{"theme"}, Value: "dark"}}
	service := newTestService(t)
	replacement, err := service.Edit(source, changes)

	if err != nil || replacement.apply(source) != `{"theme":"dark","tabs":{"width":` {
		t.Fatalf("应只替换完整的目标值：%+v，%v", replacement, err)
	}
	if _, err := Edit(source, changes); err == nil {
		t.Fatal("扩展设置不应改写未完成的 JSON")
	}
	for _, draft := range []string{`{"tabs":{"width":`, `{"theme":"li`, `[]`} {
		replacement, err := service.Edit(draft, changes)

		if err != nil || replacement.Changes(draft) {
			t.Fatalf("无法定位目标时应原样保存 %q：%+v，%v", draft, replacement, err)
		}
	}
}

// TestEditNestedKeys 验证路径按层匹配，重复父键和叶子均以最后一个为准。
func TestEditNestedKeys(t *testing.T) {
	source := jsonUTF8BOM + `{"tabs.width":1,"tabs":{"width":2},"t\u0061bs":{"width":3,"width" : 42,"other":"原文"}}`
	change := Change{Path: []string{"tabs", "width"}, Value: 160}
	edit, err := Edit(source, []Change{change})

	if err != nil {
		t.Fatal(err)
	}
	if source[edit.Start:edit.End] != "42" || edit.Text != "160" {
		t.Fatalf("不应改动目标值之外的字节：%+v", edit)
	}
}

// TestEditGroup 验证整组操作可一次提交，不影响未声明字段、排版或混合行尾。
func TestEditGroup(t *testing.T) {
	const source = "{\r\n\t\"editor\": {\n\t\t\"lineNumbers\": \"relative\",\r\n\t\t\"custom\" : [1, 2],\n\t\t\"noScrollPastEnd\": true\r\n\t},\r\n\t\"theme\":\"dark\"\r\n}\n"
	changes := []Change{
		{Path: []string{"editor", "noScrollPastEnd"}, Value: false},
		{Path: []string{"editor", "lineNumbers"}, Value: "on"},
		{Path: []string{"editor", "fontFamily"}, Value: "新字体"},
	}
	edit, err := Edit(source, changes)

	if err != nil {
		t.Fatal(err)
	}
	want := strings.NewReplacer(`"relative"`, `"on"`, "true", "false,\r\n\t\t\"fontFamily\": \"新字体\"").Replace(source)

	if got := edit.apply(source); got != want {
		t.Fatalf("整组更新后正文不符：%q", got)
	}
	if again, err := Edit(want, changes); err != nil || again.Changes(want) {
		t.Fatalf("重复设置相同值不应修改正文：%+v，%v", again, err)
	}
}

// TestEditMissingParent 验证缺少的父级可逐层补齐，路径中的点、引号和空字符串是键的一部分。
func TestEditMissingParent(t *testing.T) {
	const source = `{"custom":1}`
	changes := []Change{
		{Path: []string{"server.v1", `a"b`, ""}, Value: []string{"a,b", "c"}},
		{Path: []string{"server.v1", `a"b`, "delay"}, Value: 80},
	}
	edit, err := Edit(source, changes)

	if err != nil {
		t.Fatal(err)
	}
	if got := edit.apply(source); got != `{"custom":1,"server.v1":{"a\"b":{"":["a,b","c"],"delay":80}}}` {
		t.Fatalf("补写嵌套设置失败：%q", got)
	}
}

// TestWriteExtensionSettings 验证初始化和后续修改沿用同一结构，并保留同层其它值。
func TestWriteExtensionSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "extensions", "test.json")
	changes := []Change{
		{Path: []string{"server", "delay"}, Value: 120},
		{Path: []string{"server", "enabled"}, Value: true},
	}

	if err := Write(path, changes); err != nil {
		t.Fatal(err)
	}
	changes[0].Value = 30

	if err := Write(path, changes[:1]); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)

	if err != nil || string(data) != "{\n  \"server\": {\n    \"delay\": 30,\n    \"enabled\": true\n  }\n}\n" {
		t.Fatalf("写入扩展设置失败：%q，%v", data, err)
	}
}

// TestWriteInvalidObject 验证整组修改中遇到无效上级时，保留整个文件和内存中的配置。
func TestWriteInvalidObject(t *testing.T) {
	service := newTestService(t)
	changes := []Change{
		{Path: []string{"theme"}, Value: "dark"},
		{Path: []string{"editor", "lineNumbers"}, Value: "off"},
	}

	for _, source := range []string{`{"editor":`, `[]`, `{"theme":"light","editor":"draft"}`} {
		if err := os.WriteFile(service.Path, []byte(source), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := service.Set(changes); err == nil || service.Current() != service.Defaults() {
			t.Fatalf("无法更新的设置仍被应用：%q", source)
		}
		if data, err := os.ReadFile(service.Path); err != nil || string(data) != source {
			t.Fatalf("写入失败应保留原文：%q，%v", data, err)
		}
	}
}
