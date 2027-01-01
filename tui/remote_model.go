package tui

import (
	"io"
	"os"
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"github.com/xichan96/majortom/internal/app/agent"
	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"
)

type remoteModel struct {
	baseURL, sessionID                          string
	out                                         io.Writer
	conn                                        *websocket.Conn
	sendMsg                                     func(tea.Msg)
	width, height                               int
	provider, model, role, mode                 string
	dataDir, usage, cwd, branch                 string
	promptTok, completion, ctxTokens, ctxWindow int
	turnStart                                   time.Time
	reasoning                                   string
	costUSD                                     float64
	permission                                  string
	permissionPreset                            string
	// skipPresetConfirm mirrors permission_skip_confirmations from the ready frame:
	// when on, /permission <preset> may switch to a needs-confirmation preset.
	skipPresetConfirm bool
	// pendingPresetConfirm is the needs-confirmation preset armed by one shift+tab
	// press; the next press confirms it (see remoteModel.cyclePermissionPreset).
	pendingPresetConfirm                          string
	models                                        []agent.ModelInfo
	presets                                       []agent.PresetOption
	ctrlCAt                                       time.Time
	showShortcuts, expandTools                    bool
	picker                                        *sessionPicker
	search                                        *sessionSearchState
	modelPicker                                   *modelPicker
	goal                                          *agent.GoalState
	todo                                          *agent.TodoState
	planMode, agentsOpen                          bool
	agentsTasks                                   []agent.SubagentInfo
	agentsSel                                     int
	agentsExpanded                                bool
	bgTasks                                       []agent.BackgroundTaskRecord
	bgShells                                      []agent.BackgroundShellInfo
	bgPanel                                       bgTaskPanelState
	bgTickScheduled                               bool
	input                                         InputModel
	stream                                        strings.Builder
	thinkingText                                  strings.Builder
	thinking                                      bool
	statusText                                    string
	history                                       []chatMessage
	transcript                                    []chatMessage
	sized, ready, welcomed, needsClear, skipPrint bool
	intro                                         welcomeIntroState
	approval                                      *remoteApproval
	question                                      *remoteQuestion
}

// printResumeHint writes the resume command after the remote TUI has left the terminal.
func (m *remoteModel) printResumeHint() {
	if m == nil {
		return
	}
	out := m.out
	if out == nil {
		out = os.Stdout
	}
	printResumeHint(out, ResumeCommand(m.sessionID, m.baseURL))
}

// RunRemote 启动连接远端 majortom web 服务的 TUI 客户端。
func RunRemote(baseURL, sessionID string) error {
	m := newRemoteModel(baseURL, sessionID)
	p := tea.NewProgram(m)
	m.sendMsg = p.Send
	_, err := p.Run()
	m.printResumeHint()
	return err
}
