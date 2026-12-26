package language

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
