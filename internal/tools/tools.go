// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package tools

import (
	"context"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/batalabs/muxd/internal/provider"
)

const (
	bashWaitDelay = 5 * time.Second
	maxToolText   = 50 << 10
	maxFileRead   = 16 << 20
)

// nowFunc is overridable in tests.
var nowFunc = time.Now

// TodoList holds an in-memory per-session task list.
type TodoList struct {
	mu    sync.Mutex
	Items []TodoItem
}

// TodoItem is a single item in the task list.
type TodoItem struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Status      string `json:"status"` // "pending", "in_progress", "completed"
	Description string `json:"description,omitempty"`
}

// ScheduledJobInfo is a lightweight representation of a scheduled tool job
// for the tool layer. Decoupled from the store.ScheduledToolJob type.
type ScheduledJobInfo struct {
	ID           string
	ToolName     string
	ToolInput    map[string]any
	ScheduledFor time.Time
	Recurrence   string
	Status       string
	CreatedAt    time.Time
}

// MCPManager is the interface for the MCP tool invocation layer.
// Defined here to avoid circular imports between tools and mcp packages.
type MCPManager interface {
	CallTool(ctx context.Context, serverName, toolName string, args map[string]any) (string, bool)
}

// PipelineTaskInput is the input format for RunPipeline.
type PipelineTaskInput struct {
	ID          string   `json:"id"`
	Description string   `json:"description"`
	Prompt      string   `json:"prompt"`
	DependsOn   []string `json:"depends_on,omitempty"`
}

// PipelineResultInfo holds the result of a pipeline task.
type PipelineResultInfo struct {
	ID          string
	Description string
	Output      string
	Status      string // "pending", "running", "done", "failed", "timed_out", "canceled", "skipped"
	Activity    string // current tool/action (e.g. "Reading store.go")
	Duration    time.Duration
	Err         error
}

// ToolContext provides shared state to tool implementations.
type ToolContext struct {
	Ctx                context.Context
	Cwd                string
	Todos              *TodoList
	Memory             *ProjectMemory
	PlanMode           *bool
	Disabled           map[string]bool
	ScheduledAllowed   map[string]bool
	SpawnAgent         func(description, prompt string) (string, error)
	RunPipeline        func(ctx context.Context, tasks []PipelineTaskInput, onProgress func(map[string]*PipelineResultInfo, map[string][]string)) (map[string]*PipelineResultInfo, error)
	PipelineProgress   func(results map[string]*PipelineResultInfo, deps map[string][]string) // delivers parallel tool progress to the turn's event stream; may be nil
	ScheduleTool       func(toolName string, input map[string]any, scheduledFor time.Time, recurrence string) (string, error)
	ListScheduledJobs  func(toolName string, limit int) ([]ScheduledJobInfo, error)
	CancelScheduledJob func(id string) error
	UpdateScheduledJob func(id string, toolInput map[string]any, scheduledFor *time.Time, recurrence *string) error
	ConsultFunc        func(summary string) (model string, response string, err error)
	PushHubMemory      func(facts map[string]string) error
	BraveAPIKey        string
	TextbeltAPIKey     string
	MCP                MCPManager
	SessionID          string                                                                       // session running this tool call
	HubDiscovery       func(ctx context.Context, sessionID string) ([]HubNodeInfo, error)           // lists workers the session owner may use; nil unless enrolled with a shared Hub
	HubDispatch        func(ctx context.Context, req HubDispatchRequest) (HubDispatchResult, error) // runs a prompt on another worker; nil unless enrolled with a shared Hub
	CustomTools        *CustomToolRegistry
	Background         *BackgroundRegistry
}

// ToolFunc is the signature for tool execution functions.
type ToolFunc func(input map[string]any, ctx *ToolContext) (string, error)

// ToolDef binds a provider-agnostic tool specification to its implementation.
type ToolDef struct {
	Spec    provider.ToolSpec
	Execute ToolFunc
}

// Getwd is the function used to determine the current working directory.
// Override in tests to control the working directory.
var Getwd = os.Getwd

// allToolsCacheMu protects allToolsCacheData.
var allToolsCacheMu sync.Mutex

var allToolsCacheData []ToolDef

// AllTools returns the cached list of tool definitions.
// PTC (AllowedCallers) and Tool Search (DeferLoading) infrastructure is in the
// provider layer but disabled by default. Set these fields on individual tools
// to enable once compatibility with your model is confirmed.
func AllTools() []ToolDef {
	allToolsCacheMu.Lock()
	defer allToolsCacheMu.Unlock()

	if allToolsCacheData != nil {
		return allToolsCacheData
	}

	allToolsCacheData = []ToolDef{
		fileReadTool(),
		fileWriteTool(),
		fileEditTool(),
		bashTool(),
		grepTool(),
		globTool(),
		listFilesTool(),
		askUserTool(),
		todoReadTool(),
		todoWriteTool(),
		webSearchTool(),
		webFetchTool(),
		httpRequestTool(),
		smsSendTool(),
		smsStatusTool(),
		smsScheduleTool(),
		logReadTool(),
		patchApplyTool(),
		planEnterTool(),
		planExitTool(),
		taskTool(),
		gitStatusTool(),
		memoryReadTool(),
		memoryWriteTool(),
		scheduleTaskTool(),
		scheduleListTool(),
		scheduleCancelTool(),
		hubDiscoveryTool(),
		hubDispatchTool(),
		toolCreateDef(),
		toolRegisterDef(),
		toolListCustomDef(),
		consultToolDef(),
		thinkTool(),
		parallelToolDef(),
		lspTool(),
		goLSPTool(), // backward compat — delegates to lspTool with language=go
		bashBackgroundTool(),
		bashOutputTool(),
		bashKillTool(),
		bashListTool(),
	}

	return allToolsCacheData
}

// AllToolSpecs returns the provider-agnostic tool specifications.
func AllToolSpecs() []provider.ToolSpec {
	tools := AllTools()
	specs := make([]provider.ToolSpec, len(tools))
	for i, t := range tools {
		specs[i] = t.Spec
	}
	return specs
}

// allToolsByNameMu protects allToolsByNameData.
var allToolsByNameMu sync.Mutex

var allToolsByNameData map[string]ToolDef

// FindTool looks up a tool by name.
func FindTool(name string) (ToolDef, bool) {
	allToolsByNameMu.Lock()
	defer allToolsByNameMu.Unlock()

	if allToolsByNameData == nil {
		tools := AllTools()
		allToolsByNameData = make(map[string]ToolDef, len(tools))
		for _, t := range tools {
			allToolsByNameData[t.Spec.Name] = t
		}
	}

	t, ok := allToolsByNameData[name]
	return t, ok
}

// FindToolWithCustom looks up a tool by name, checking built-in tools first
// and then the provided custom tool registry.
func FindToolWithCustom(name string, registry *CustomToolRegistry) *ToolDef {
	if t, ok := FindTool(name); ok {
		return &t
	}
	if registry == nil {
		return nil
	}
	def := registry.Find(name)
	if def == nil {
		return nil
	}
	td := ToolDef{
		Spec: def.ToSpec(),
		Execute: func(input map[string]any, ctx *ToolContext) (string, error) {
			return registry.Execute(def.Name, input, ctx.Cwd)
		},
	}
	return &td
}

// ToolNames returns all built-in tool names, sorted alphabetically.
func ToolNames() []string {
	all := AllTools()
	names := make([]string, 0, len(all))
	for _, t := range all {
		names = append(names, t.Spec.Name)
	}
	sort.Strings(names)
	return names
}

// ToolDisplayName returns a user-facing alias for a tool name.
func ToolDisplayName(name string) string {
	switch name {
	case "web_search":
		return "web_search_brave"
	default:
		return name
	}
}

// NormalizeToolName maps user-facing aliases back to canonical tool names.
func NormalizeToolName(name string) string {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "web_search_brave":
		return "web_search"
	default:
		return strings.ToLower(strings.TrimSpace(name))
	}
}

// ToolRiskTags returns a small set of risk tags for UI display.
func ToolRiskTags(name string) []string {
	if strings.HasPrefix(name, "mcp__") {
		return []string{"mcp"}
	}
	switch name {
	case "bash", "bash_background", "tool_create", "tool_register":
		return []string{"shell", "write"}
	case "file_write", "file_edit", "patch_apply":
		return []string{"write"}
	case "http_request":
		return []string{"network", "write"}
	case "web_fetch", "web_search":
		return []string{"network"}
	case "sms_send":
		return []string{"network", "write"}
	case "sms_schedule":
		return []string{"write"}
	case "sms_status":
		return []string{"network"}
	default:
		return nil
	}
}

// ToolProfileDisabledSet returns disabled tools for a named preset profile.
// Profiles: safe, coder, research.
func ToolProfileDisabledSet(profile string) map[string]bool {
	profile = strings.ToLower(strings.TrimSpace(profile))
	disabled := map[string]bool{}
	switch profile {
	case "safe":
		disableShellTools(disabled)
		disabled["web_fetch"] = true
		disabled["web_search"] = true
		disabled["sms_send"] = true
		disabled["sms_status"] = true
		disabled["sms_schedule"] = true
		disabled["http_request"] = true
	case "coder":
		// Keep all enabled by default.
	case "research":
		disabled["file_write"] = true
		disabled["file_edit"] = true
		disabled["patch_apply"] = true
		disableShellTools(disabled)
	}
	return disabled
}

// disableShellTools disables every tool that can run arbitrary shell commands.
func disableShellTools(disabled map[string]bool) {
	for _, name := range []string{"bash", "bash_background", "tool_create", "tool_register"} {
		disabled[name] = true
	}
}

func limitToolText(text string) string {
	if len(text) <= maxToolText {
		return text
	}
	n := maxToolText
	for n > 0 && (text[n]&0xc0) == 0x80 {
		n--
	}
	return text[:n] + "\n... (truncated at 50KB)"
}
