package daemon

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/domain"
	"github.com/batalabs/muxd/internal/provider"
	"github.com/batalabs/muxd/internal/tools"
)

type worktreeTestProvider struct {
	thinkingStubProvider
	stream func([]domain.TranscriptMessage, provider.StreamCallbacks) ([]domain.ContentBlock, string, provider.Usage, error)
}

func (p worktreeTestProvider) StreamMessage(_ context.Context, _, _ string, history []domain.TranscriptMessage, _ []provider.ToolSpec, _ string, callbacks provider.StreamCallbacks) ([]domain.ContentBlock, string, provider.Usage, error) {
	return p.stream(history, callbacks)
}

func TestScheduledAgentTaskReturnsProviderFailure(t *testing.T) {
	s, _ := newTestServer(t)
	s.SetAgentFactory(stubAgentFactory())
	rejected := errors.New("scheduled provider rejected the request")
	s.provider = worktreeTestProvider{stream: func(_ []domain.TranscriptMessage, cb provider.StreamCallbacks) ([]domain.ContentBlock, string, provider.Usage, error) {
		cb.OnText("partial output")
		return nil, "", provider.Usage{}, rejected
	}}
	out, failed, err := s.executeScheduledAgentTask(tools.ScheduledToolCall{ToolInput: map[string]any{"prompt": "run the scheduled check"}})
	if !failed || !errors.Is(err, rejected) || !strings.Contains(out, "partial output") {
		t.Errorf("scheduled result = %q, failed = %v, error = %v", out, failed, err)
	}
}

func TestSessionUndoRedoRestoresAgentChanges(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("Git unavailable")
	}
	repo := t.TempDir()
	t.Chdir(repo)
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, value string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, name), []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	check := func(name, want string) {
		t.Helper()
		got, err := os.ReadFile(filepath.Join(repo, name))
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q (%v), want %q", name, got, err, want)
		}
	}
	git("init", "-q")
	write("tracked.txt", "committed")
	git("add", "tracked.txt")
	git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "base")
	write("tracked.txt", "staged")
	git("add", "tracked.txt")
	write("tracked.txt", "working copy")
	write("user.txt", "user work")

	s, st := newTestServer(t)
	s.SetAgentFactory(stubAgentFactory())
	s.SetDetectGitRepo(func(string) (string, bool) { return repo, true })
	s.prefs.PermissionsMode = "accept-edits"
	s.provider = worktreeTestProvider{stream: func(history []domain.TranscriptMessage, _ provider.StreamCallbacks) ([]domain.ContentBlock, string, provider.Usage, error) {
		last := history[len(history)-1]
		if len(last.Blocks) > 0 && last.Blocks[0].Type == "tool_result" {
			return []domain.ContentBlock{{Type: "text", Text: "done"}}, "end_turn", provider.Usage{}, nil
		}
		if last.TextContent() == "revise the generated file" {
			return []domain.ContentBlock{
				{Type: "tool_use", ToolUseID: "revise", ToolName: "file_write", ToolInput: map[string]any{"path": filepath.Join(repo, "created.txt"), "content": "revised file"}},
			}, "tool_use", provider.Usage{}, nil
		}
		return []domain.ContentBlock{
			{Type: "tool_use", ToolUseID: "tracked", ToolName: "file_write", ToolInput: map[string]any{"path": filepath.Join(repo, "tracked.txt"), "content": "agent edit"}},
			{Type: "tool_use", ToolUseID: "created", ToolName: "file_write", ToolInput: map[string]any{"path": filepath.Join(repo, "created.txt"), "content": "agent file"}},
		}, "tool_use", provider.Usage{}, nil
	}}
	session, err := st.CreateSession(repo, "test")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	s.registerRoutes(mux)
	call := func(action, body string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, newAuthedRequest(s, http.MethodPost, "/api/sessions/"+session.ID+"/"+action, strings.NewReader(body)))
		if w.Code != want {
			t.Fatalf("%s = HTTP %d, want %d: %s", action, w.Code, want, w.Body)
		}
	}
	call("submit", `{"text":"edit both files"}`, http.StatusOK)
	check("tracked.txt", "agent edit")
	check("created.txt", "agent file")

	write("tracked.txt", "subsequent edit")
	call("undo", "", http.StatusConflict)
	check("tracked.txt", "subsequent edit")
	check("created.txt", "agent file")
	write("tracked.txt", "agent edit")
	write("later.txt", "later user work")

	call("undo", "", http.StatusOK)
	check("tracked.txt", "working copy")
	if _, err := os.Stat(filepath.Join(repo, "created.txt")); !os.IsNotExist(err) {
		t.Fatalf("created file should be absent after undo, got %v", err)
	}
	call("redo", "", http.StatusOK)
	check("tracked.txt", "agent edit")
	check("created.txt", "agent file")
	check("user.txt", "user work")
	check("later.txt", "later user work")
	if got := git("show", ":tracked.txt"); got != "staged" {
		t.Errorf("index = %q, want staged", got)
	}

	call("submit", `{"text":"revise the generated file"}`, http.StatusOK)
	check("created.txt", "revised file")
	call("undo", "", http.StatusOK)
	check("created.txt", "agent file")
	call("undo", "", http.StatusOK)
	if _, err := os.Stat(filepath.Join(repo, "created.txt")); !os.IsNotExist(err) {
		t.Fatalf("created file should be absent after both undos, got %v", err)
	}
	call("redo", "", http.StatusOK)
	call("redo", "", http.StatusOK)
	check("created.txt", "revised file")

	git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "-qm", "advance HEAD")
	call("undo", "", http.StatusConflict)
	check("created.txt", "revised file")
}
