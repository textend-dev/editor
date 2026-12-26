package language

import "github.com/egoist/mygo/ui/editor"

// folding 为一份文档保留原始语言和两种折叠来源。切换时只改变是否向 MyGo 提供 Folder。
type folding struct {
	original, native, server *editor.Language
	cache                    *tokenCache
	ranges                   map[int]int
}

// language 返回扩展注册的原始语言，避免把折叠来源变化当成切换语言。
func (fold *folding) language(state *editor.State) *editor.Language {
	if fold.original != nil {
		return fold.original
	}
	return state.Buffer.Language()
}

// set 第一次拿到有效范围时创建文档专用的高亮缓存，后续编辑和响应共用同一份分词状态。
func (fold *folding) set(state *editor.State, ranges map[int]int) {
	if len(ranges) == 0 && len(fold.ranges) == 0 {
		return
	}
	if fold.original == nil {
		fold.original = state.Buffer.Language()
		snapshot := state.Buffer.Snapshot()
		fold.cache = &tokenCache{
			Highlighter: editor.NewTokenHighlighter(fold.original.Tokenizer, snapshot),
			version:     snapshot.Version(),
		}
		fold.native = fold.mode(fold.cache)
		fold.server = fold.mode(&struct {
			editor.Highlighter
			editor.Folder
		}{fold.cache, fold})
	}
	fold.ranges = ranges
	mode := fold.server

	if len(ranges) == 0 {
		mode = fold.native
	}
	state.Buffer.SetLanguage(mode)
	state.Refresh()
}

// mode 浅拷贝原模式，保留相同的括号、缩进、注释和选词规则。
func (fold *folding) mode(highlighter editor.Highlighter) *editor.Language {
	mode := *fold.original
	mode.Tokenizer = editor.HighlighterFunc(func(editor.Snapshot, func()) editor.Highlighter { return highlighter })
	return &mode
}

// FoldEnd 返回服务器指定的最后一条隐藏行，未命中的行不混用原生折叠。
func (fold *folding) FoldEnd(line int) (int, bool) {
	end, ok := fold.ranges[line]
	return end, ok
}

// close 解除绑定时恢复原语言，释放这份文档的高亮缓存。
func (fold *folding) close(state *editor.State) {
	if fold.original != nil {
		state.Buffer.SetLanguage(fold.original)
		*fold = folding{}
		state.Refresh()
	}
}

// edit 切换语言会清空 MyGo 的高亮器编辑记录，直接从文档订阅接收变更，后台标签也不会漏掉。
func (fold *folding) edit(old, current editor.Snapshot, changes []editor.Change) {
	if fold.cache != nil {
		fold.cache.Edit(old, current, changes)
	}
}

type tokenCache struct {
	editor.Highlighter
	version uint64
}

// Edit 文档订阅和 MyGo 同步视图都可能送达同一版本，每份变更只交给高亮器一次。
func (cache *tokenCache) Edit(old, current editor.Snapshot, changes []editor.Change) {
	if current.Version() > cache.version {
		cache.Highlighter.Edit(old, current, changes)
		cache.version = current.Version()
	}
}
