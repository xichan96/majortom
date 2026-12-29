package tui

import (
	"strings"
	"time"

	"github.com/gorilla/websocket"

	"github.com/xichan96/majortom/internal/app/agent"
	tea "github.com/xichan96/majortom/internal/pkg/charmbracelet/bubbletea"
)

type remoteModel struct {
	baseURL, sessionID                            string
	conn                                          *websocket.Conn
	sendMsg                                       func(tea.Msg)
	width, height                                 int
	provider, model, role, mode                   string
	dataDir, usage, cwd, branch                   string
	promptTok, completion, ctxTokens, ctxWindow   int
	turnStart                                     time.Time
	reasoning                                     string
	costUSD                                       float64
	permission                                    string
	models                                        []agent.ModelInfo
	ctrlCAt                                       time.Time
	showShortcuts, expandTools                    bool
	picker                                        *sessionPicker
	modelPicker                                   *modelPicker
	goal                                          *agent.GoalState
	planMode, agentsOpen                          bool
	agentsTasks                                   []agent.SubagentInfo
	agentsSel                                     int
	agentsExpanded                                bool
	bgTasks                                       []agent.BackgroundTaskRecord
	bgTickScheduled                               bool
	input                                         InputModel
	stream                                        strings.Builder
	thinking                                      bool
	statusText                                    string
	history                                       []chatMessage
	transcript                                    []chatMessage
	sized, ready, welcomed, needsClear, skipPrint bool
	intro                                         welcomeIntroState
	approval                                      *remoteApproval
	question                                      *remoteQuestion
}
