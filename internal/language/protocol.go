package language

import (
	"cmp"
	"context"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-json-experiment/json"
	"github.com/go-json-experiment/json/jsontext"
)

// Config 从扩展配置根对象读取。初始化参数在握手时发送，Settings 可在运行中更新。
type Config struct {
	Enabled               bool
	Command               string
	Arguments             []string
	Trace                 string
	DiagnosticDelay       time.Duration
	InitializationOptions any
	Settings              map[string]any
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

// call 只等待本进程此前的通知。文档取消请求或进程停止时，结束对这一路响应的等待。
func (query request) call(ctx context.Context, method string, params, result any) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(query.source.ctx, cancel)
	defer stop()

	if query.sent != nil {
		select {
		case <-ctx.Done():
		case <-query.sent:
		}
	}
	// AfterFunc 异步执行，轮到下一台服务器时它可能已经停止。
	if err := cmp.Or(ctx.Err(), query.source.ctx.Err()); err != nil {
		return err
	}
	conn := query.source.conn
	id, err := conn.Call(ctx, method, params, result)

	if number, ok := id.Number(); ctx.Err() != nil && ok {
		_ = conn.Notify(query.source.ctx, "$/cancelRequest", map[string]int64{"id": number})
	}
	return err
}

type capabilities struct {
	Sync       jsontext.Value `json:"textDocumentSync"`
	Diagnostic *struct {
		Identifier            string `json:"identifier"`
		InterFileDependencies bool   `json:"interFileDependencies"`
	} `json:"diagnosticProvider"`
	Completion jsontext.Value `json:"completionProvider"`
	Hover      jsontext.Value `json:"hoverProvider"`
	Definition jsontext.Value `json:"definitionProvider"`
	Formatting jsontext.Value `json:"documentFormattingProvider"`
	Folding    jsontext.Value `json:"foldingRangeProvider"`
	Semantic   *struct {
		Legend struct {
			Types []string `json:"tokenTypes"`
		} `json:"legend"`
		Full jsontext.Value `json:"full"`
	} `json:"semanticTokensProvider"`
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

// supports 仅对具有完整文档语义标记能力的服务器请求全量结果。
func (caps capabilities) supports(feature string) bool {
	switch feature {
	case "completion":
		return offered(caps.Completion)
	case "hover":
		return offered(caps.Hover)
	case "definition":
		return offered(caps.Definition)
	case "formatting":
		return offered(caps.Formatting)
	case "semanticTokens":
		return caps.Semantic != nil && offered(caps.Semantic.Full)
	case "foldingRange":
		return offered(caps.Folding)
	}
	return false
}

// initializeParams 使用当前连接的项目根目录。单文件模式的进程目录只用于启动与复用。
func (key connectionKey) initializeParams(config Config) map[string]any {
	params := map[string]any{
		"processId":        os.Getpid(),
		"clientInfo":       map[string]string{"name": "Textend"},
		"rootUri":          nil,
		"workspaceFolders": nil,
		"capabilities": map[string]any{
			"workspace": map[string]any{
				"configuration": true, "workspaceFolders": true,
				"diagnostics": map[string]bool{"refreshSupport": true},
			},
			"textDocument": map[string]any{
				"synchronization":    map[string]bool{"didSave": true},
				"publishDiagnostics": map[string]bool{"versionSupport": true},
				"diagnostic":         struct{}{},
				"completion":         map[string]any{"completionItem": map[string]bool{"snippetSupport": true}},
				"hover":              map[string]any{"contentFormat": []string{"plaintext"}},
				"definition":         struct{}{}, "formatting": struct{}{},
				"foldingRange": map[string]bool{"lineFoldingOnly": true},
				"semanticTokens": map[string]any{
					"requests":   map[string]bool{"full": true},
					"tokenTypes": tokenTypes, "tokenModifiers": []string{}, "formats": []string{"relative"},
				},
			},
		},
	}

	if !key.isSingleFile {
		uri := fileURI(key.directory)
		params["rootUri"] = uri
		params["workspaceFolders"] = []map[string]string{{"uri": uri, "name": filepath.Base(key.directory)}}
	}

	if config.InitializationOptions != nil {
		params["initializationOptions"] = config.InitializationOptions
	}
	if config.Trace != "" {
		params["trace"] = config.Trace
	}
	return params
}
