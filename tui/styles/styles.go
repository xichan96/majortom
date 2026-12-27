// Package styles 定义 TUI 配色与样式。
package styles

import (
	"fmt"
	"strings"
	"sync"

	"github.com/xichan96/majortom/internal/pkg/charmbracelet/glamour/ansi"
	glamourStyles "github.com/xichan96/majortom/internal/pkg/charmbracelet/glamour/styles"
	"github.com/xichan96/majortom/internal/pkg/charmbracelet/lipgloss"
)

// Styles defines the application styles.
type Styles struct {
	// Base styles
	Base      lipgloss.Style
	Muted     lipgloss.Style
	Subtle    lipgloss.Style
	Highlight lipgloss.Style

	// Chat styles
	Chat struct {
		Message struct {
			User             lipgloss.Style
			Assistant        lipgloss.Style
			AssistantFocused lipgloss.Style
			System           lipgloss.Style
			Error            lipgloss.Style
			UserBlurred      lipgloss.Style
			UserFocused      lipgloss.Style
			Thinking         lipgloss.Style
			ToolCall         lipgloss.Style
			ToolCallBlurred  lipgloss.Style
		}
		Header lipgloss.Style
	}

	// Tool styles
	Tool struct {
		IconPending   lipgloss.Style
		IconSuccess   lipgloss.Style
		IconError     lipgloss.Style
		IconCancelled lipgloss.Style
		NameNormal    lipgloss.Style
		ParamKey      lipgloss.Style
		ParamMain     lipgloss.Style
		ArgsBlock     lipgloss.Style
		ResultBlock   lipgloss.Style

		ContentLine           lipgloss.Style
		ContentTruncation     lipgloss.Style
		ContentCodeLine       lipgloss.Style
		ContentCodeTruncation lipgloss.Style
		Body                  lipgloss.Style
		StateWaiting          lipgloss.Style
		StateCancelled        lipgloss.Style
		ErrorTag              lipgloss.Style
		ErrorMessage          lipgloss.Style
	}

	// Dialog styles
	Dialog struct {
		Title        lipgloss.Style
		NormalItem   lipgloss.Style
		SelectedItem lipgloss.Style
		InputPrompt  lipgloss.Style
		View         lipgloss.Style
	}

	// Input styles
	TextInput TextInputStyles
	TextArea  TextAreaStyles

	// Markdown styles
	Markdown ansi.StyleConfig

	// Colors
	Primary     lipgloss.Color
	Secondary   lipgloss.Color
	MutedColor  lipgloss.Color
	SubtleColor lipgloss.Color
	Background  lipgloss.Color
	Foreground  lipgloss.Color
	Border      lipgloss.Color
	BorderFocus lipgloss.Color
	Error       lipgloss.Color
	Success     lipgloss.Color
	Warning     lipgloss.Color
	Info        lipgloss.Color
	Accent      lipgloss.Color
	Link        lipgloss.Color
	ToolText    lipgloss.Color
	UserBg      lipgloss.Color
}

type TextInputStyles struct {
	Prompt      lipgloss.Style
	Text        lipgloss.Style
	Placeholder lipgloss.Style
	Cursor      lipgloss.Style
}

type TextAreaStyles struct {
	Base             lipgloss.Style
	Text             lipgloss.Style
	Prompt           lipgloss.Style
	Placeholder      lipgloss.Style
	CursorLine       lipgloss.Style
	CursorLineNumber lipgloss.Style
	LineNumber       lipgloss.Style
	Cursor           lipgloss.Style
}

var (
	themeMu       sync.RWMutex
	currentTheme  = "tokyo"
	currentStyles = buildStyles(paletteFor("tokyo"))
)

// ThemeNames 返回可用主题名。
func ThemeNames() []string { return []string{"tokyo", "amber", "light"} }

// ThemeName 返回当前主题名。
func ThemeName() string {
	themeMu.RLock()
	defer themeMu.RUnlock()
	return currentTheme
}

// SetTheme 切换当前主题（tokyo / amber / light）。
func SetTheme(name string) error {
	name = strings.ToLower(strings.TrimSpace(name))
	valid := false
	for _, n := range ThemeNames() {
		if n == name {
			valid = true
			break
		}
	}
	if !valid {
		return fmt.Errorf("unknown theme %q (available: tokyo / amber / light)", name)
	}
	s := buildStyles(paletteFor(name))
	themeMu.Lock()
	currentTheme = name
	currentStyles = s
	themeMu.Unlock()
	return nil
}

// DefaultStyles returns the styles for the currently active theme.
func DefaultStyles() Styles {
	themeMu.RLock()
	defer themeMu.RUnlock()
	return currentStyles
}

type palette struct {
	primary, secondary, background, foreground lipgloss.Color
	muted, subtle, border, borderFocus         lipgloss.Color
	errorColor, success, warning, info, accent lipgloss.Color
	link                                       lipgloss.Color
	toolText                                   lipgloss.Color
	userBg                                     lipgloss.Color
	codeBg                                     string
}

func paletteFor(name string) palette {
	switch name {
	case "amber":
		return palette{
			primary: "#E6A15C", secondary: "#BDB4A6", background: "#1E1A16", foreground: "#E6E0D8",
			muted: "#9B9082", subtle: "#665E54", border: "#4A3F34", borderFocus: "#E6A15C",
			errorColor: "#F7768E", success: "#9ECE6A", warning: "#E0AF68", info: "#7DCFFF",
			accent: "#D7AEFB", link: "#7AA2F7", toolText: "#B0AFAE", userBg: "#2E2720", codeBg: "#2B241D",
		}
	case "light":
		return palette{
			primary: "#2F6FD0", secondary: "#4A5568", background: "#FFFFFF", foreground: "#24283B",
			muted: "#5C637F", subtle: "#8A92AD", border: "#C0C4D4", borderFocus: "#2F6FD0",
			errorColor: "#C53030", success: "#3F7F2E", warning: "#A16207", info: "#1D6FA8",
			accent: "#7C3AED", link: "#2F6FD0", toolText: "#4A5568", userBg: "#EBEEF5", codeBg: "#EDF2FA",
		}
	default:
		// 中性黑白灰基调：
		// 大面积正文用近白/灰，蓝色只用于链接、路径和选中项等小面积强调，
		// 绿/红/黄用于状态与语法高亮。
		return palette{
			primary: "#6EA8FE", secondary: "#C9C9C9", background: "#1E1E1E", foreground: "#E6E6E6",
			muted: "#8C8C8C", subtle: "#5C5C5C", border: "#3F3F3F", borderFocus: "#6EA8FE",
			errorColor: "#E06C75", success: "#98C379", warning: "#E5C07B", info: "#56B6C2",
			accent: "#56B6C2", link: "#6EA8FE", toolText: "#B0B0B0", userBg: "#2D2D2D", codeBg: "#262626",
		}
	}
}

func buildStyles(p palette) Styles {
	var (
		primary     = p.primary
		secondary   = p.secondary
		background  = p.background
		foreground  = p.foreground
		muted       = p.muted
		subtle      = p.subtle
		border      = p.border
		borderFocus = p.borderFocus
		errorColor  = p.errorColor
		success     = p.success
		warning     = p.warning
		info        = p.info
		accent      = p.accent
	)

	s := Styles{
		Primary:     primary,
		Secondary:   secondary,
		MutedColor:  muted,
		SubtleColor: subtle,
		Background:  background,
		Foreground:  foreground,
		Border:      border,
		BorderFocus: borderFocus,
		Error:       errorColor,
		Success:     success,
		Warning:     warning,
		Info:        info,
		Accent:      accent,
		Link:        p.link,
		ToolText:    p.toolText,
		UserBg:      p.userBg,
	}

	s.Base = lipgloss.NewStyle().Foreground(foreground)
	s.Muted = lipgloss.NewStyle().Foreground(muted)
	s.Subtle = lipgloss.NewStyle().Foreground(subtle)
	s.Highlight = lipgloss.NewStyle().Foreground(primary).Bold(true)

	// 消息直接渲染在终端背景上，无边框、无底色。
	s.Chat.Message.User = lipgloss.NewStyle().Foreground(foreground).Background(p.userBg)
	s.Chat.Message.Assistant = lipgloss.NewStyle().Foreground(foreground)
	s.Chat.Message.UserFocused = s.Chat.Message.User
	s.Chat.Message.UserBlurred = s.Chat.Message.User
	s.Chat.Message.AssistantFocused = s.Chat.Message.Assistant
	s.Chat.Message.ToolCall = s.Chat.Message.Assistant
	s.Chat.Message.ToolCallBlurred = s.Chat.Message.Assistant

	s.Chat.Message.Thinking = lipgloss.NewStyle().Foreground(primary).Italic(true)

	s.Chat.Message.System = lipgloss.NewStyle().Foreground(muted)
	s.Chat.Message.Error = lipgloss.NewStyle().Foreground(errorColor)

	s.Chat.Header = lipgloss.NewStyle().Bold(true).Foreground(primary)

	// Tool styles
	s.Tool.IconPending = lipgloss.NewStyle().Foreground(warning)
	s.Tool.IconSuccess = lipgloss.NewStyle().Foreground(success)
	s.Tool.IconError = lipgloss.NewStyle().Foreground(errorColor)
	s.Tool.IconCancelled = lipgloss.NewStyle().Foreground(muted)

	s.Tool.NameNormal = lipgloss.NewStyle().Foreground(foreground).Bold(true)
	s.Tool.ParamKey = lipgloss.NewStyle().Foreground(muted)
	s.Tool.ParamMain = lipgloss.NewStyle().Foreground(secondary)
	s.Tool.ArgsBlock = lipgloss.NewStyle().Foreground(muted).PaddingLeft(4)
	s.Tool.ResultBlock = lipgloss.NewStyle().Foreground(p.toolText).PaddingLeft(4)

	s.Tool.ContentLine = lipgloss.NewStyle().Foreground(p.toolText)
	s.Tool.ContentTruncation = lipgloss.NewStyle().Foreground(muted).Italic(true)
	s.Tool.ContentCodeLine = lipgloss.NewStyle().Foreground(p.toolText)
	s.Tool.ContentCodeTruncation = lipgloss.NewStyle().Foreground(muted).Italic(true)
	s.Tool.Body = lipgloss.NewStyle()
	s.Tool.StateWaiting = lipgloss.NewStyle().Foreground(muted)
	s.Tool.StateCancelled = lipgloss.NewStyle().Foreground(muted)
	s.Tool.ErrorTag = lipgloss.NewStyle().Foreground(errorColor).Bold(true)
	s.Tool.ErrorMessage = lipgloss.NewStyle().Foreground(errorColor)

	// Dialog styles
	s.Dialog.Title = lipgloss.NewStyle().Foreground(foreground).Bold(true)
	s.Dialog.NormalItem = lipgloss.NewStyle().Foreground(muted)
	s.Dialog.SelectedItem = lipgloss.NewStyle().Foreground(primary).Bold(true)
	s.Dialog.InputPrompt = lipgloss.NewStyle().Foreground(primary)
	s.Dialog.View = lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(borderFocus).
		Padding(0, 1)

	// TextInput styles
	s.TextInput = TextInputStyles{
		Prompt:      lipgloss.NewStyle().Foreground(primary).Bold(true),
		Text:        lipgloss.NewStyle().Foreground(foreground),
		Placeholder: lipgloss.NewStyle().Foreground(subtle),
		Cursor:      lipgloss.NewStyle().Foreground(foreground),
	}

	// 输入框无侧边框、无底色，上下用细横线分隔。
	s.TextArea = TextAreaStyles{
		Base:             lipgloss.NewStyle().PaddingLeft(2),
		Text:             lipgloss.NewStyle().Foreground(foreground),
		Prompt:           lipgloss.NewStyle().Foreground(primary).Bold(true),
		Placeholder:      lipgloss.NewStyle().Foreground(subtle),
		CursorLine:       lipgloss.NewStyle(),
		CursorLineNumber: lipgloss.NewStyle().Foreground(subtle),
		LineNumber:       lipgloss.NewStyle().Foreground(subtle),
		Cursor:           lipgloss.NewStyle().Foreground(foreground),
	}

	// Markdown styles
	s.Markdown = glamourStyles.DarkStyleConfig
	s.Markdown.Document.BlockPrefix = ""
	s.Markdown.Document.BlockSuffix = ""
	s.Markdown.Document.Margin = uintPtr(0)
	s.Markdown.Heading = ansi.StyleBlock{
		StylePrimitive: ansi.StylePrimitive{
			BlockSuffix: "\n",
			Color:       stringPtr(string(foreground)),
			Bold:        boolPtr(true),
		},
	}
	// 去掉默认样式里的 # 前缀和 H1 背景高亮块，改用颜色/加粗区分标题层级。
	s.Markdown.H1 = ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: stringPtr(string(warning)), Bold: boolPtr(true)}}
	s.Markdown.H2 = ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: stringPtr(string(foreground)), Bold: boolPtr(true)}}
	s.Markdown.H3 = ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: stringPtr(string(foreground)), Bold: boolPtr(true)}}
	s.Markdown.H4 = ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: stringPtr(string(muted)), Bold: boolPtr(true)}}
	s.Markdown.H5 = ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: stringPtr(string(subtle)), Bold: boolPtr(true)}}
	s.Markdown.H6 = ansi.StyleBlock{StylePrimitive: ansi.StylePrimitive{Color: stringPtr(string(subtle)), Bold: boolPtr(true)}}
	s.Markdown.CodeBlock.StyleBlock.Margin = uintPtr(0)
	s.Markdown.Document.StylePrimitive.Color = stringPtr(string(foreground))
	s.Markdown.Paragraph.StylePrimitive.Color = stringPtr(string(foreground))
	s.Markdown.CodeBlock.StyleBlock.Color = stringPtr(string(foreground))
	// 行内代码采用中性灰文字、无底色，避免成片蓝紫色块伤眼。
	s.Markdown.Code.StylePrimitive.Color = stringPtr(string(secondary))
	s.Markdown.Code.StylePrimitive.BackgroundColor = nil
	s.Markdown.BlockQuote.StylePrimitive.Color = stringPtr(string(muted))
	s.Markdown.Link.Color = stringPtr(string(s.Link))
	s.Markdown.LinkText.Color = stringPtr(string(s.Link))
	s.Markdown.Item.Color = stringPtr(string(accent))
	s.Markdown.Enumeration.Color = stringPtr(string(primary))
	s.Markdown.CodeBlock.Chroma = &ansi.Chroma{
		Text:          ansi.StylePrimitive{Color: stringPtr(string(foreground))},
		Keyword:       ansi.StylePrimitive{Color: stringPtr(string(accent))},
		Comment:       ansi.StylePrimitive{Color: stringPtr(string(muted))},
		NameFunction:  ansi.StylePrimitive{Color: stringPtr(string(primary))},
		LiteralString: ansi.StylePrimitive{Color: stringPtr(string(success))},
		LiteralNumber: ansi.StylePrimitive{Color: stringPtr(string(warning))},
		Operator:      ansi.StylePrimitive{Color: stringPtr(string(info))},
		Punctuation:   ansi.StylePrimitive{Color: stringPtr(string(muted))},
		NameClass:     ansi.StylePrimitive{Color: stringPtr(string(info))},
		KeywordType:   ansi.StylePrimitive{Color: stringPtr(string(info))},
	}

	return s
}

func stringPtr(s string) *string { return &s }
func boolPtr(b bool) *bool       { return &b }
func uintPtr(u uint) *uint       { return &u }
