// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"sync"
	"time"

	"github.com/batalabs/muxd/internal/checkpoint"
	"github.com/batalabs/muxd/internal/config"
	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/mcp"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/store"
	"github.com/batalabs/muxd/internal/tools"
)

// ---------------------------------------------------------------------------
// Agent event types -- used by adapters to observe agent loop progress
// ---------------------------------------------------------------------------

// EventKind classifies agent events.
type EventKind int

const (
	EventDelta            EventKind = iota // streaming text chunk
	EventStreamDone                        // one API call finished
	EventToolStart                         // about to execute a tool
	EventToolDone                          // tool execution completed
	EventTurnDone                          // full turn complete (end_turn)
	EventError                             // unrecoverable error
	EventCompacted                         // context was compacted
	EventAskUser                           // ask_user tool: pause for user input
	EventTitled                            // session title + tags generated
	EventRetrying                          // rate limit retry in progress
	EventThinkingDelta                     // streaming reasoning/thinking text chunk
	EventPipelineProgress                  // parallel tool: sub-agent task states changed
)

// Event carries data for a single agent event.
type Event struct {
	Kind                     EventKind
	DeltaText                string                // EventDelta
	ThinkingText             string                // EventThinkingDelta: reasoning chunk
	Blocks                   []domain.ContentBlock // EventStreamDone
	StopReason               string                // EventStreamDone / EventTurnDone
	InputTokens              int                   // EventStreamDone
	OutputTokens             int                   // EventStreamDone
	CacheCreationInputTokens int                   // EventStreamDone
	CacheReadInputTokens     int                   // EventStreamDone
	ToolUseID                string                // EventToolStart / EventToolDone
	ToolName                 string                // EventToolStart / EventToolDone
	ToolInput                map[string]any        // EventToolStart: tool input parameters
	ToolResult               string                // EventToolDone
	ToolIsError              bool                  // EventToolDone
	Err                      error                 // EventError
	AskPrompt                string                // EventAskUser: question text
	AskResponse              chan<- string         // EventAskUser: adapter sends answer here
	NewTitle                 string                // EventTitled
	NewTags                  string                // EventTitled
	ModelUsed                string                // EventTitled / EventCompacted
	RetryAttempt             int                   // EventRetrying
	RetryAfter               time.Duration         // EventRetrying
	RetryMessage             string                // EventRetrying
	Pipeline                 []PipelineTaskStatus  // EventPipelineProgress: every task, sorted by ID
}

// EventFunc is the callback signature for agent event delivery.
// Called synchronously from Submit's goroutine. The adapter handles
// thread safety on its side.
type EventFunc func(Event)

// LoopLimit is the maximum number of agent loop iterations per turn.
// Higher than 25 to accommodate long, tool-heavy audits/refactors.
const LoopLimit = 60

// maxEmptyResponses is the maximum number of consecutive empty model responses
// before the agent loop gives up and returns an actionable error.
const maxEmptyResponses = 3

// ---------------------------------------------------------------------------
// Store interface -- decouples agent from concrete store implementation
// ---------------------------------------------------------------------------

// Store is the interface the agent uses for persistence. Concrete
// implementations live in the store package (or main for now).
type Store interface {
	AppendMessage(sessionID, role, content string, tokens int) error
	AppendMessageBlocks(sessionID, role string, blocks []domain.ContentBlock, tokens int) error
	UpdateSessionTokens(sessionID string, inputTokens, outputTokens int) error
	UpdateSessionTitle(sessionID, title string) error
	UpdateSessionModel(sessionID, model string) error
	UpdateSessionTags(sessionID, tags string) error
	GetMessages(sessionID string) ([]domain.TranscriptMessage, error)
	CreateSession(projectPath, model string) (*domain.Session, error)
	SaveCompaction(sessionID, summaryText, summaryFormat string, cutoffSequence int) error
	LatestCompaction(sessionID string) (summaryText, summaryFormat string, cutoffSequence int, err error)
	GetMessagesAfterSequence(sessionID string, afterSequence int) ([]domain.TranscriptMessage, error)
	MessageMaxSequence(sessionID string) (int, error)
	BranchSession(fromSessionID string, atSequence int) (*domain.Session, error)
}

// ScheduledToolJobStore is an optional extension used by scheduling tools.
type ScheduledToolJobStore interface {
	CreateScheduledToolJob(toolName string, toolInput map[string]any, scheduledFor time.Time, recurrence string) (string, error)
	ListScheduledToolJobs(limit int) ([]store.ScheduledToolJob, error)
	CancelScheduledToolJob(id string) error
	UpdateScheduledToolJob(id string, toolInput map[string]any, scheduledFor *time.Time, recurrence *string) error
}

// ---------------------------------------------------------------------------
// Service -- standalone agent loop, drivable by any adapter
// ---------------------------------------------------------------------------

// Service encapsulates the agent conversation loop independent of any
// UI framework. Adapters (TUI, hub, future HTTP) call Submit() to drive
// the loop and receive progress via the callback.
type Service struct {
	mu sync.Mutex

	apiKey     string
	modelID    string
	modelLabel string
	prov       provider.Provider
	prefs      config.Preferences
	// sessionPermissionMode loosens the saved permission mode for this
	// session only (see SetSessionPermissionMode).
	sessionPermissionMode string

	store   Store
	session *domain.Session

	messages        []domain.TranscriptMessage
	inputTokens     int
	outputTokens    int
	lastInputTokens int
	agentLoopCount  int

	// emptyResponseCount tracks consecutive empty model responses.
	// Used to detect stagnation and break out of the agent loop.
	emptyResponseCount int

	running     bool
	canceled    bool
	cancelFunc  context.CancelFunc
	runCtx      context.Context // current running context, for sub-agent propagation
	titled      bool
	userRenamed bool // true when user manually renamed the session

	// Cwd is the working directory used for system prompts.
	Cwd string

	// Todos is the per-session in-memory todo list.
	todos tools.TodoList

	// planMode is true when the agent is in plan mode (write tools disabled).
	planMode bool

	// chatMode is the current agent interaction mode: "code", "ask", or "architect".
	// In "ask" mode, write tools are disabled (read-only).
	// In "architect" mode, the agent plans changes without executing them.
	chatMode string

	// repoMap is the cached codebase symbol map for context.
	repoMap string

	// isSubAgent is true when this Service is a sub-agent spawned by the task tool.
	isSubAgent bool

	// parentCtx is the parent's context for cancel propagation to sub-agents.
	parentCtx context.Context

	// Git state
	gitAvailable     bool
	gitRepoRoot      string
	checkpoints      []checkpoint.Change
	redoStack        []checkpoint.Change
	checkpointNumber int

	// braveAPIKey is the Brave Search API key from preferences.
	braveAPIKey    string
	textbeltAPIKey string

	// Per-task utility model overrides (resolved model IDs).
	modelCompact string // for compaction summaries
	modelTitle   string // for auto-title generation
	modelTags    string // for auto-tag generation
	modelConsult string // for second-opinion consult calls

	// disabledTools are excluded from model tool specs and execution.
	disabledTools map[string]bool

	// allowedTools is an optional allowlist of tool names. When non-nil,
	// only tools in this set are available to the agent. Used by workers
	// to enforce scope. nil means all tools are allowed.
	allowedTools map[string]bool

	// maxTokensPerTurn caps the total tokens (input + output) per agent turn.
	// 0 means unlimited.
	maxTokensPerTurn int

	// maxCostPerTurn caps the estimated cost (USD) per agent turn.
	// 0 means unlimited. Set from worker scope max_cost_per_day.
	maxCostPerTurn float64

	// maxIterations caps the agent loop iterations per turn.
	// Overrides the default LoopLimit. 0 means use the default.
	maxIterations int

	// pipelineTaskTimeout and pipelineTimeout override the parallel tool's
	// per-task and overall time limits. 0 means use the default.
	pipelineTaskTimeout time.Duration
	pipelineTimeout     time.Duration

	// mcpManager manages MCP server connections and tool routing.
	mcpManager *mcp.Manager

	// customTools holds user-defined tools for this agent.
	customTools *tools.CustomToolRegistry

	// tier1Applied tracks whether Tier 1 (tool result summarization) has been applied.
	tier1Applied bool

	// contextDocPath is the path to the per-session living context doc.
	contextDocPath string

	// thinkingBudget is the Anthropic extended-thinking token budget for this
	// agent. 0 disables. Inherited by sub-agents.
	thinkingBudget int

	// memory is the per-project persistent fact store.
	memory *tools.ProjectMemory

	// bgJobs tracks background shell commands for this session.
	bgJobs *tools.BackgroundRegistry

	// pushHubMemory is called to push shared facts to the hub.
	pushHubMemory func(facts map[string]string) error

	// hubDiscovery lists the workers this session's owner may use. It is nil
	// unless the worker is enrolled with a shared Hub.
	hubDiscovery func(context.Context, string) ([]tools.HubNodeInfo, error)

	// hubDispatch runs a prompt on another worker through the shared Hub.
	hubDispatch func(context.Context, tools.HubDispatchRequest) (tools.HubDispatchResult, error)

	// logger writes background errors to the muxd log file.
	logger *config.Logger
}

// NewService creates a new Service for the given session.
func NewService(apiKey, modelID, modelLabel string, store Store, session *domain.Session, prov provider.Provider) *Service {
	var inTok, outTok int
	if session != nil {
		inTok = session.InputTokens
		outTok = session.OutputTokens
	}
	return &Service{
		apiKey:        apiKey,
		modelID:       modelID,
		modelLabel:    modelLabel,
		prov:          prov,
		store:         store,
		session:       session,
		inputTokens:   inTok,
		outputTokens:  outTok,
		disabledTools: map[string]bool{},
		bgJobs:        tools.NewBackgroundRegistry(),
	}
}

// SetLogger sets the logger for background error logging.
func (a *Service) SetLogger(l *config.Logger) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.logger = l
}

// warnf logs something that went wrong but was handled; the Hub shows it
// at level warn.
func (a *Service) warnf(format string, args ...any) {
	if a.logger != nil {
		a.logger.Warnf(format, args...)
	}
}

// errorf logs a failure; the Hub shows it at level error.
func (a *Service) errorf(format string, args ...any) {
	if a.logger != nil {
		a.logger.Errorf(format, args...)
	}
}

// debugf writes a routine detail to the local log file only; the Hub's Logs
// page never sees it.
func (a *Service) debugf(format string, args ...any) {
	if a.logger != nil {
		a.logger.Debugf(format, args...)
	}
}
