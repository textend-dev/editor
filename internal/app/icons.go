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
	//go:embed icons/alert-line.svg
	alertSVG []byte
	//go:embed icons/arrow-down-s-line.svg
	arrowDownSVG []byte
	//go:embed icons/search-line.svg
	searchSVG []byte
	//go:embed icons/sort-desc.svg
	sortDescSVG []byte
	//go:embed icons/download-line.svg
	downloadSVG []byte
	//go:embed icons/check-line.svg
	checkSVG []byte
	//go:embed icons/reset-left-line.svg
	restoreSVG []byte
	//go:embed icons/more-line.svg
	moreSVG []byte
	//go:embed icons/draggable.svg
	gripSVG []byte
)

var (
	iconClose             = ui.MustParseSVG(closeSVG)
	iconPlus              = ui.MustParseSVG(addSVG)
	iconWarning           = ui.MustParseSVG(alertSVG)
	iconChevronDown       = ui.MustParseSVG(arrowDownSVG)
	iconSearch            = ui.MustParseSVG(searchSVG)
	iconExtensionSort     = ui.MustParseSVG(sortDescSVG)
	iconExtensionDownload = ui.MustParseSVG(downloadSVG)
	iconCheck             = ui.MustParseSVG(checkSVG)
	iconRestore           = ui.MustParseSVG(restoreSVG)
	iconMore              = ui.MustParseSVG(moreSVG)
	iconGrip              = ui.MustParseSVG(gripSVG)
)
