package app

import (
	_ "embed"

	"github.com/egoist/mygo/ui"
)

// 只嵌入界面使用的 Remix Icon 原图，尺寸和颜色由各控件指定。
var (
	//go:embed icons/close-line.svg
	closeSVG []byte
	//go:embed icons/add-line.svg
	addSVG []byte
	//go:embed icons/arrow-down-s-line.svg
	arrowDownSVG []byte
	//go:embed icons/search-line.svg
	searchSVG []byte
)

var (
	iconClose       = ui.MustParseSVG(closeSVG)
	iconPlus        = ui.MustParseSVG(addSVG)
	iconChevronDown = ui.MustParseSVG(arrowDownSVG)
	iconSearch      = ui.MustParseSVG(searchSVG)
)
