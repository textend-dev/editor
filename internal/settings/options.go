package settings

// MinTabWidth 是侧栏宽度允许的最小像素值。
const MinTabWidth = 1

// LineNumbers 按显示顺序列出行号模式和固定的英文选项名。
func LineNumbers() []Choice {
	return []Choice{
		{Value: "on", Title: "On"},
		{Value: "relative", Title: "Relative"},
		{Value: "off", Title: "Off"},
	}
}

// TabPositions 返回侧栏位置和显示名称。
func TabPositions() []Choice {
	return []Choice{
		{Value: "left", Title: "Left"},
		{Value: "right", Title: "Right"},
	}
}

// HotExitModes 返回会话保留策略和显示名称。
func HotExitModes() []Choice {
	return []Choice{
		{Value: "onExit", Title: "On Exit"},
		{Value: "onExitAndWindowClose", Title: "On Exit and Window Close"},
		{Value: "off", Title: "Off"},
	}
}
