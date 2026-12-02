// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tui

import (
	"fmt"
	"runtime"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/filepicker"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/daemon"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/hub"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/store"
	"github.com/batalabs/muxd/internal/tools"
)

// ChatMode represents the current agent interaction mode.
type ChatMode string

const (
	// ModeCode is the default mode - agent can read, edit, and run commands.
	ModeCode ChatMode = "code"
	// ModeAsk is read-only - agent can answer questions but not modify files.
	ModeAsk ChatMode = "ask"
	// ModeArchitect plans changes but delegates editing to a follow-up.
	ModeArchitect ChatMode = "architect"
)

// ModeInfo returns display info for a chat mode.
func ModeInfo(mode ChatMode) (icon string, label string, desc string) {
	switch mode {
	case ModeCode:
		return "✨", "code", "read, edit, run"
	case ModeAsk:
		return "🔍", "ask", "read-only"
	case ModeArchitect:
		return "🧠", "architect", "plan only"
	default:
		return "✨", "code", "read, edit, run"
	}
}

// Model is the Bubble Tea model for the TUI.
type Model struct {
	width            int
	height           int
	version          string
	modelID          string
	modelLabel       string
	chatMode         ChatMode // current agent mode: code, ask, architect
	input            string
	preparedDraft    bool
	inputCursor      int
	turnActive       bool // true while an agent turn is in progress (waiting on stream or tools)
	streaming        bool
	streamBuf        string
	streamFlushedLen int
	// thinkingBuf accumulates reasoning content for the current turn.
	thinkingBuf string
	// thinkingFlushedLen is the length of thinkingBuf already pushed to scrollback.
	thinkingFlushedLen int
	// thinkingDisplay controls whether thinking blocks render at all.
	// Persisted via preferences; toggled by /thinking on|off.
	thinkingDisplay bool
	// thinkingBudgetPending is set by /thinking budget N and is picked up on
	// the next agent submission to configure the provider's thinking budget.
	thinkingBudgetPending        int
	inputTokens                  int
	outputTokens                 int
	lastInputTokens              int
	lastOutputTokens             int
	cacheCreationInputTokens     int
	cacheReadInputTokens         int
	lastCacheCreationInputTokens int
	lastCacheReadInputTokens     int
	// tokenSamples is a rolling buffer of input-token counts at each turn end.
	// Used to render the sparkline in the right pane and footer.
	tokenSamples []int
	messages     []domain.TranscriptMessage
	spinner      spinner.Model

	history      []string
	historyIdx   int
	historyDraft string

	Store    *store.Store
	Session  *domain.Session
	resuming bool
	titled   bool

	// Daemon client (TUI communicates via HTTP)
	Daemon       *daemon.DaemonClient
	pendingAskID string

	// Background shell jobs (polled from daemon while agent is idle).
	bgRunningJobs []daemon.BackgroundJobStatus
	bgPollMisses  int // consecutive empty polls before clearing optimistic state
	bgSpinFrame   int // animated frame index for background-only status

	// Pending attachments to include with next submit.
	pendingAttachments []string

	// pendingWork names a worker request in flight outside a turn, such as
	// creating or loading a session. It is shown in the status line.
	pendingWork string

	// curGroup is the newest tool summary block and groupBlock its viewport
	// index plus one (0 when there is none); see addToolCall.
	curGroup   toolGroup
	groupBlock int

	// suggestion is the follow-up prompt offered as ghost text in the empty
	// input after a turn; suggestGen ties a pending request to its turn.
	suggestion string
	suggestGen int
	// dashboardOpener opens the Hub dashboard (F4, /dashboard).
	dashboardOpener DashboardOpener
	// cursorOff is the line cursor's blink phase.
	cursorOff bool
	// warnings counts "⚠" lines shown this session, for the status line.
	warnings int
	// contextWarned is set once the context-nearly-full warning was shown.
	contextWarned bool

	// runningTools are tool calls in flight, drawn above the input.
	runningTools []runningTool
	// workTick counts working-indicator frames for its animation.
	workTick int
	// thinkGen identifies the live think-tick chain (see startThinkTick).
	thinkGen int
	// turnTokenBase is outputTokens when the current turn started.
	turnTokenBase int
	// showShortcuts is true while the "?" shortcuts panel is open.
	showShortcuts bool
	// permChoice is the highlighted option in a permission prompt.
	permChoice int
	// askPrompt is the question or permission request being answered.
	askPrompt string

	// Tool status display
	toolStatus    string
	turnToolCount int
	// turnFilesChanged maps file path to its status this turn: "A", "M", or "D".
	turnFilesChanged map[string]string
	// filePathToBlockIdx maps a file path to the chat viewport block index of
	// the most recent message that edited it. Used to scroll-on-click in the right pane.
	filePathToBlockIdx map[string]int
	turnStartTime      time.Time
	turnCurrentTool    string
	toolStartTime      time.Time // when the current tool started executing; zero when no tool is running
	turnLastAction     string    // human-readable summary of last completed action

	// sessionStartTime is when the TUI process attached to this session. Used
	// for the uptime line in the right pane's bottom "now" block.
	sessionStartTime time.Time
	// Per-turn duration / token stats for the right pane's bottom block.
	// lastTurnDuration is the wall-clock duration of the most recent agent turn.
	lastTurnDuration time.Duration
	// lastTurnTokens is the combined input+output token count of the most
	// recent turn.
	lastTurnTokens int
	// totalTurns is the running count of completed agent turns this session.
	totalTurns int
	// totalTurnDuration is the sum of all completed turn durations; used to
	// compute the average shown in the right pane.
	totalTurnDuration time.Duration

	Prefs    config.Preferences
	Provider provider.Provider
	APIKey   string

	// Ask-user state: agent paused waiting for input
	pendingAsk bool

	// Copy mode: mouse tracking disabled for text selection
	copyMode bool
	// sel is the drag selection in the transcript.
	sel textSelection

	// Pane visibility (k9s layout). Initialized from prefs in InitialModel,
	// cycled by F2 (hidden → narrow → wide → hidden), persisted on toggle.
	rightPaneState rightPaneState

	// nodePlatform is the connected node's OS as reported by runtime.GOOS
	// ("linux", "darwin", "windows", ...). Empty when unknown (e.g. --remote
	// mode where we haven't queried the daemon's /api/health). Used by the
	// right pane "worker" section.
	nodePlatform string

	// nodeArch is the connected worker's architecture ("amd64", "arm64", ...).
	// Empty when unknown.
	nodeArch string

	// Pipeline progress (live DAG in viewport, replaces in-place)
	pipelineActive   bool
	pipelineBlockIdx int // index in chatViewport.blocks
	pipelineResults  map[string]*tools.PipelineResultInfo
	pipelineDeps     map[string][]string

	// Autocomplete state
	completions   []string
	completionIdx int
	completionOn  bool
	completionAt  bool // @-reference completions (not slash commands)

	// Git state
	gitAvailable bool
	gitRepoRoot  string

	// Session picker overlay
	picker *SessionPicker
	// Node picker overlay (hub connections)
	nodePicker *NodePicker
	// Tool picker overlay
	toolPicker *ToolPicker
	// Config picker overlay
	configPicker *ConfigPicker
	// Emoji picker overlay
	emojiPicker *EmojiPicker
	// Spinner picker overlay
	spinnerPicker *SpinnerPicker
	// Local file picker overlay for attachments
	localFilePicker *filepicker.Model
	// Local file picker behavior mode ("attach")
	localFilePickerMode string
	// Remote file picker overlay for browsing daemon host files
	remoteFilePicker *RemoteFilePicker
	// Local transfer picker overlay for uploading local files to daemon host
	localTransferPicker *LocalTransferPicker
	// Whether remote copy should auto-attach copied file.
	remoteCopyAttach bool

	// todosCache mirrors the agent's in-memory todo list for display in the right pane.
	todosCache []TodoCacheItem

	// MCP tool names (fetched from daemon at startup)
	mcpToolNames []string
	// mcpTrust is the project MCP config awaiting approval on a local
	// worker; while set, the bottom area shows its dialog.
	mcpTrust       *mcpTrustPrompt
	mcpTrustChoice int

	// recentTools is a rolling list of the last 5 tool names from this session.
	// Used by the right pane's "recent tools" section.
	recentTools []string

	// Hub connection state (non-empty when connected via --remote to a hub)
	hubBaseURL string
	hubAccount bool
	// fullAutoRefused is set once the Hub refused full-auto for this
	// person, so Shift+Tab stops offering it.
	fullAutoRefused bool
	hubToken        string
	accountPicker   *accountModelPicker
	accountWorker   *hub.Node
	accountModel    hub.AccountModel
	connectedAddr   string // display-only address for the footer (doesn't change after node pick)

	// chatViewport is the scrollable transcript.
	chatViewport ChatViewport

	// Runtime diagnostics log path (best effort, may be empty).
	runtimeLogPath string

	// Paste handling: on Windows, bracketed paste is unavailable so we
	// debounce Enter and buffer text keystrokes to handle paste correctly.
	lastKeypressTime time.Time
	// quitArmedAt is when Ctrl+C was pressed on an empty, idle prompt; a second press soon after quits.
	quitArmedAt  time.Time
	enterPending bool
	enterSeq     int
	inputBuf     []byte
	inputBufSeq  int
	// inputBufTickPending is true while a bufferInput tea.Tick is in flight.
	// Without this flag every pasted character schedules a fresh tick — the
	// seq comparison stops them all from flushing, but each fire still costs
	// a full Update + View cycle, which kills paste throughput on long pastes.
	inputBufTickPending bool
	// quietKey marks an Update that only added a keystroke to a burst
	// already waiting in inputBuf (a paste arrives as one key per
	// character on Windows). Nothing on screen changed, so Update skips the
	// layout and View reuses the last frame.
	quietKey bool
	// frame holds the last frame View drew. It is a pointer so every copy
	// of the model shares it.
	frame *frameCache
	// inputCapNotified is true once the user was told the prompt is full.
	inputCapNotified bool

	// Last submit payload for session-recovery retry.
	lastSubmitText   string
	lastSubmitImages []daemon.SubmitImage

	// Message queue: messages typed while the agent is running.
	pendingQueue    []string
	updateAvailable string // latest version if newer than current, empty otherwise

	// Shell mode: interactive shell session
	shellActive      bool
	shellInput       string
	shellInputCursor int
	shellCwd         string
	shellHistory     []string
	shellHistoryIdx  int
	shellLastOK      bool // true when last command exited 0

	// Command bar mode (`:` prefix). Active when user typed `:` on empty input.
	commandBarActive        bool
	commandBarInput         string
	commandBarHistory       []string
	commandBarHistoryIdx    int // -1 means not browsing
	commandBarCompletionIdx int // next Tab completion candidate
}

// InitialModel creates the initial Bubble Tea model.
func InitialModel(d *daemon.DaemonClient, version, modelLabel, modelID string, st *store.Store, session *domain.Session, resuming bool, prov provider.Provider, prefs config.Preferences, apiKey string) Model {
	sp := spinner.New()
	sp.Spinner = spinnerByName(prefs.Get("theme.spinner"))
	sp.Style = lipgloss.NewStyle().Foreground(lipgloss.Color("205"))
	m := Model{
		frame:           &frameCache{},
		Daemon:          d,
		version:         version,
		modelID:         modelID,
		modelLabel:      modelLabel,
		chatMode:        ModeCode, // default to code mode
		spinner:         sp,
		historyIdx:      -1,
		Store:           st,
		Session:         session,
		resuming:        resuming,
		Prefs:           prefs,
		Provider:        prov,
		APIKey:          apiKey,
		runtimeLogPath:  defaultRuntimeLogPath(),
		inputBuf:        []byte{},
		thinkingDisplay: true, // default on; user can disable with /thinking off
		rightPaneState: func() rightPaneState {
			if prefs.TUIRightPaneOpen {
				return rightPaneNarrow
			}
			return rightPaneHidden
		}(),
		filePathToBlockIdx: map[string]int{},
		sessionStartTime:   time.Now(),
	}
	if d != nil {
		m.connectedAddr = strings.TrimPrefix(d.BaseURL(), "http://")
	}
	// In local-daemon mode the TUI runs on the same machine as the daemon, so
	// runtime.GOOS/GOARCH describe the node. Hub-node selection (selectHubNode)
	// overrides these with the picked node's reported platform.
	m.nodePlatform = runtime.GOOS
	m.nodeArch = runtime.GOARCH
	if session != nil {
		m.inputTokens = session.InputTokens
		m.outputTokens = session.OutputTokens
	}
	m.chatViewport.Init(80, 20)
	m.chatViewport.renderBlock = reflowBlock
	if !resuming {
		card := m.welcomeCard()
		m.chatViewport.AppendRaw(card, renderWelcomeCard(card, 80))
	}
	m.appendRuntimeLog("tui initialized")
	return m
}

// SetAccountHubConnection configures the model for a shared Hub signed in
// with this terminal's account credential, enabling the worker picker on
// startup. Call this before passing the model to tea.NewProgram.
func (m *Model) SetAccountHubConnection(baseURL, token string) {
	m.hubBaseURL = baseURL
	m.hubToken = token
	m.hubAccount = true
	m.connectedAddr = strings.TrimPrefix(baseURL, "https://")
	m.clearTranscript()
	m.chatViewport.Append(WelcomeStyle.Render("Connecting to hub..."))
}

// chatWidth returns the column width available to chat scrollback content.
// When the right pane is open it returns the chat column width, otherwise
// the full terminal width. Use this for any tool result, message, or stream
// content that renders into the chat viewport — rendering at the full
// terminal width causes content to spill underneath the right pane.
func (m Model) chatWidth() int {
	if m.width == 0 {
		return 0
	}
	return computePaneWidths(m.width, m.rightPaneState).chat
}

// Init initializes the Bubble Tea model.
func (m Model) Init() tea.Cmd {
	cmds := []tea.Cmd{CheckGitRepo(), CheckForUpdate(m.version), cursorBlinkCmd()}

	if m.resuming {
		cmds = append(cmds, m.loadSessionHistory())
	}

	// If connected to a hub without a session, fetch nodes on startup.
	if m.hubBaseURL != "" && m.Session == nil {
		cmds = append(cmds, m.openNodePicker())
	}

	// One-shot check for background jobs when resuming a session.
	if m.Daemon != nil && m.Session != nil {
		cmds = append(cmds, resumeBackgroundJobsCmd(m.Daemon, m.Session.ID))
	}

	// Ask whether the project's MCP servers wait for approval.
	if m.Daemon != nil && m.Session != nil {
		cmds = append(cmds, checkMCPTrustCmd(m.Daemon, m.Session.ID, m.hubBaseURL != ""))
	}

	// Fetch MCP tool names from daemon in background.
	if m.Daemon != nil && m.Session != nil {
		d := m.Daemon
		cmds = append(cmds, func() tea.Msg {
			resp, err := d.GetMCPTools()
			if err != nil || len(resp.Tools) == 0 {
				return MCPToolsMsg{}
			}
			return MCPToolsMsg{Names: resp.Tools}
		})
	}

	return tea.Batch(cmds...)
}

// loadSessionHistory replays persisted messages into the view buffer.
func (m Model) loadSessionHistory() tea.Cmd {
	sessionID := m.Session.ID
	st := m.Store
	d := m.Daemon
	card := m.welcomeCard()
	width := m.chatWidth()
	return func() tea.Msg {
		var msgs []domain.TranscriptMessage
		var err error

		if st != nil {
			// Local store available — load directly
			msgs, err = st.GetMessages(sessionID)
		} else if d != nil {
			// No local store — fetch from daemon
			msgs, err = d.GetMessages(sessionID)
		} else {
			return BatchViewMsg{Lines: []string{
				renderWelcomeCard(card, width),
			}}
		}

		if err != nil || len(msgs) == 0 {
			return BatchViewMsg{Lines: []string{
				renderWelcomeCard(card, width),
			}}
		}

		var lines []string
		title := ""
		if st != nil {
			title = st.SessionTitle(sessionID)
		} else if m.Session != nil {
			title = m.Session.Title
		}
		if title == "" {
			title = "session"
		}
		lines = append(lines, WelcomeStyle.Render(fmt.Sprintf("  Resumed: %s  (%d messages)", title, len(msgs))))

		if width <= 0 {
			width = 80
		}
		lines = append(lines, historyLines(msgs, width)...)

		return historyBatchMsg{sessionID: sessionID, lines: lines, msgs: msgs}
	}
}
