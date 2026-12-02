// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package agent

import (
	"context"
	"fmt"
	"runtime/debug"
	"sync"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/tools"
)

// executeToolBatch runs the tool_use blocks of one assistant turn and returns
// their tool_result blocks in order. It returns ok=false when the run was
// canceled before every result was collected.
func (a *Service) executeToolBatch(ctx context.Context, toolUseBlocks []domain.ContentBlock, toolCtx *tools.ToolContext, cwd string, onEvent EventFunc) ([]domain.ContentBlock, bool) {
	// Check if any tool requires sequential execution.
	permMode := a.permissionMode()
	hasSequential := false
	for _, b := range toolUseBlocks {
		if b.ToolName == "ask_user" || b.ToolName == "plan_enter" || b.ToolName == "plan_exit" || b.ToolName == "task" {
			hasSequential = true
			break
		}
		var custom *tools.CustomToolRegistry
		if toolCtx != nil {
			custom = toolCtx.CustomTools
		}
		if toolNeedsApproval(permMode, b.ToolName, cwd, b.ToolInput, custom) && !a.headless() {
			hasSequential = true
			break
		}
	}
	if hasSequential {
		return a.executeToolsSequential(ctx, toolUseBlocks, toolCtx, cwd, onEvent)
	}
	return a.executeToolsParallel(toolUseBlocks, toolCtx, onEvent)
}

// isCanceled reports whether the current run was canceled by the user.
func (a *Service) isCanceled() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.canceled
}

// executeToolsSequential runs tools one at a time. It is used when a tool
// blocks for user input (ask_user) or needs interactive approval.
func (a *Service) executeToolsSequential(ctx context.Context, toolUseBlocks []domain.ContentBlock, toolCtx *tools.ToolContext, cwd string, onEvent EventFunc) ([]domain.ContentBlock, bool) {
	var toolResults []domain.ContentBlock
	for _, b := range toolUseBlocks {
		if a.isCanceled() {
			return nil, false
		}

		onEvent(Event{
			Kind:      EventToolStart,
			ToolUseID: b.ToolUseID,
			ToolName:  b.ToolName,
			ToolInput: b.ToolInput,
		})

		var result string
		var isError bool

		if b.ToolName == "ask_user" {
			answer, ok := a.askUser(ctx, b, onEvent)
			if !ok {
				return nil, false
			}
			result = answer
		} else {
			result, isError = a.runTool(b, toolCtx, cwd, onEvent)
		}

		onEvent(Event{
			Kind:        EventToolDone,
			ToolUseID:   b.ToolUseID,
			ToolName:    b.ToolName,
			ToolResult:  result,
			ToolIsError: isError,
		})

		toolResults = append(toolResults, domain.ContentBlock{
			Type:       "tool_result",
			ToolUseID:  b.ToolUseID,
			ToolName:   b.ToolName,
			ToolResult: result,
			IsError:    isError,
		})
	}
	return toolResults, true
}

// askUser emits an EventAskUser for an ask_user tool call and blocks until
// the user answers. It returns ok=false if ctx is done first.
func (a *Service) askUser(ctx context.Context, b domain.ContentBlock, onEvent EventFunc) (string, bool) {
	question, _ := b.ToolInput["question"].(string)
	if question == "" {
		question = "The agent wants your input."
	}
	respCh := make(chan string, 1)
	onEvent(Event{
		Kind:        EventAskUser,
		AskPrompt:   question,
		AskResponse: respCh,
	})
	// Block until the user responds or the run is canceled. Cancel() and a
	// replacing Submit both cancel ctx, as does the caller's parent context.
	select {
	case answer := <-respCh:
		return answer, true
	case <-ctx.Done():
		return "", false
	}
}

// executeToolsParallel runs all tools concurrently and collects their results
// in input order. A panicking tool yields an error result instead of crashing.
// It always waits for started tools, so none can emit an event after it
// returns; on cancel it starts no further tools and returns ok=false.
func (a *Service) executeToolsParallel(toolUseBlocks []domain.ContentBlock, toolCtx *tools.ToolContext, onEvent EventFunc) ([]domain.ContentBlock, bool) {
	toolResults := make([]domain.ContentBlock, len(toolUseBlocks))
	var wg sync.WaitGroup

	for i, b := range toolUseBlocks {
		if a.isCanceled() {
			wg.Wait()
			return nil, false
		}

		wg.Add(1)
		go func(idx int, block domain.ContentBlock) {
			defer wg.Done()
			defer func() {
				if r := recover(); r != nil {
					stack := debug.Stack()
					a.errorf("tool panic in %s: %v\n%s", block.ToolName, r, stack)
					errMsg := fmt.Sprintf("Tool %s panicked: %v", block.ToolName, r)
					onEvent(Event{
						Kind:        EventToolDone,
						ToolUseID:   block.ToolUseID,
						ToolName:    block.ToolName,
						ToolResult:  errMsg,
						ToolIsError: true,
					})
					toolResults[idx] = domain.ContentBlock{
						Type:       "tool_result",
						ToolUseID:  block.ToolUseID,
						ToolName:   block.ToolName,
						ToolResult: errMsg,
						IsError:    true,
					}
				}
			}()

			onEvent(Event{
				Kind:      EventToolStart,
				ToolUseID: block.ToolUseID,
				ToolName:  block.ToolName,
				ToolInput: block.ToolInput,
			})

			result, isError := ExecuteToolCall(block, toolCtx)

			onEvent(Event{
				Kind:        EventToolDone,
				ToolUseID:   block.ToolUseID,
				ToolName:    block.ToolName,
				ToolResult:  result,
				ToolIsError: isError,
			})

			toolResults[idx] = domain.ContentBlock{
				Type:       "tool_result",
				ToolUseID:  block.ToolUseID,
				ToolName:   block.ToolName,
				ToolResult: result,
				IsError:    isError,
			}
		}(i, b)
	}
	wg.Wait()
	return toolResults, true
}
