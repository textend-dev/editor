package language

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
)

// Config 只包含注册所引用的设置段。启动参数和宿主选项不作为服务器设置下发。
type Config struct {
	Command     string
	Arguments   []string
	Trace       string
	Diagnostics struct {
		Enabled *bool
		Delay   int
	}
	Settings map[string]any
}

type identifier struct {
	URI string `json:"uri"`
}

// fileURI 对磁盘路径中的空格、井号和非 ASCII 字符统一转义。
func fileURI(path string) string {
	path = filepath.ToSlash(path)
	address := url.URL{Scheme: "file", Path: path}

	if strings.HasPrefix(path, "//") {
		host, rest, _ := strings.Cut(path[2:], "/")
		address.Host, address.Path = host, "/"+rest
	} else if !strings.HasPrefix(path, "/") {
		address.Path = "/" + path
	}
	return address.String()
}

type capabilities struct {
	Sync jsontext.Value `json:"textDocumentSync"`
}

type syncOptions struct {
	OpenClose bool           `json:"openClose"`
	Change    int            `json:"change"`
	Save      jsontext.Value `json:"save"`
}

// documentSync 同时处理协议允许的同步类型和详细选项。
func (caps capabilities) documentSync() (options syncOptions, err error) {
	switch caps.Sync.Kind() {
	case '0':
		err = json.Unmarshal(caps.Sync, &options.Change)
		options.OpenClose = options.Change != 0
	case '{':
		err = json.Unmarshal(caps.Sync, &options)
	}
	return
}

// offered 服务器既可以用布尔值，也可以用选项对象声明能力。
func offered(value jsontext.Value) bool {
	return value.Kind() == 't' || value.Kind() == '{'
}

// initializeParams 使用当前连接的项目根目录。单文件模式的进程目录只用于启动与复用。
func (key connectionKey) initializeParams(trace string) map[string]any {
	params := map[string]any{
		"processId":        os.Getpid(),
		"clientInfo":       map[string]string{"name": "Textend"},
		"rootUri":          nil,
		"workspaceFolders": nil,
		"capabilities": map[string]any{
			"workspace": map[string]bool{"configuration": true, "workspaceFolders": true},
			"textDocument": map[string]any{
				"synchronization":    map[string]bool{"didSave": true},
				"publishDiagnostics": map[string]bool{"versionSupport": true},
			},
		},
	}

	if !key.isSingleFile {
		uri := fileURI(key.directory)
		params["rootUri"] = uri
		params["workspaceFolders"] = []map[string]string{{"uri": uri, "name": filepath.Base(key.directory)}}
	}

	if trace != "" {
		params["trace"] = trace
	}
	return params
}
