package tea

// 原 goclaw 拷贝过来的 init() 会在包加载时调用 lipgloss.HasDarkBackground()，
// 向终端写入 OSC 11 / CSI 6n 查询。这样即使程序根本不启动 TUI（例如参数错误、
// 一句话任务、--plain 或 majortom 执行其他子命令），终端也会被查询序列污染，
// 退出后终端回显的响应还会被 shell 当成命令。
//
// 本项目固定使用深色 Markdown 样式，不依赖自动背景色探测；真正需要查询时
// 由 Bubble Tea 在程序运行期间处理，因此这里不再在 init 中查询终端。
