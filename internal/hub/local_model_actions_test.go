// Copyright (c) 2026 muxd.sh by Bata Labs
// SPDX-License-Identifier: MIT

package hub

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/batalabs/muxd/internal/config"
)

// localModelPost runs one Models page action for id ("" for add).
func localModelPost(h *Hub, action, id string, form url.Values, mutate func(*http.Request)) *httptest.ResponseRecorder {
	path := "/local/models"
	if action != "save" {
		path += "/" + id + "/" + action
	}
	r := localModelRequestTo(http.MethodPost, path, form.Encode())
	r.SetPathValue("id", id)
	if mutate != nil {
		mutate(r)
	}
	w := httptest.NewRecorder()
	switch action {
	case "save":
		h.saveLocalModel(w, r)
	case "default":
		h.setDefaultLocalModel(w, r)
	case "delete":
		h.removeLocalModel(w, r)
	}
	return w
}

func TestHub_LocalModelActions_requireLocalOrigin(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*http.Request)
		want   int
	}{
		{"cross-site origin is refused", func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, http.StatusForbidden},
		{"missing origin is refused", func(r *http.Request) { r.Header.Del("Origin") }, http.StatusForbidden},
		{"non-loopback client is hidden", func(r *http.Request) { r.RemoteAddr = "192.0.2.1:5000" }, http.StatusNotFound},
		{"other host header is hidden", func(r *http.Request) { r.Host = "localhost:4097" }, http.StatusNotFound},
	}
	for _, action := range []string{"save", "default", "delete"} {
		for _, tt := range tests {
			t.Run(action+": "+tt.name, func(t *testing.T) {
				h := newLocalModelHub(t)
				postLocalModel(t, h, url.Values{"provider": {"ollama"}, "model": {"first"}})
				id := localModelRows(t)[0].ID
				form := url.Values{"provider": {"ollama"}, "model": {"second"}}
				w := localModelPost(h, action, id, form, tt.mutate)
				if w.Code != tt.want {
					t.Fatalf("HTTP %d, want %d", w.Code, tt.want)
				}
				if rows := localModelRows(t); len(rows) != 1 || rows[0].Model != "first" {
					t.Fatalf("refused request changed the list: %+v", rows)
				}
			})
		}
	}
	t.Run("built-in Hub only", func(t *testing.T) {
		h := newLocalModelHub(t)
		h.stopLocal = nil
		w := localModelPost(h, "save", "", url.Values{"provider": {"ollama"}, "model": {"x"}}, nil)
		if w.Code != http.StatusNotFound {
			t.Fatalf("HTTP %d, want 404", w.Code)
		}
	})
}

func TestHub_LocalModelActions_lifecycle(t *testing.T) {
	h := newLocalModelHub(t)
	var reloaded []string
	h.SetLocalModelReloader(func(p config.Preferences) error {
		reloaded = append(reloaded, p.Provider+"/"+p.Model)
		return nil
	})

	// The first model becomes the default; later ones do not.
	postLocalModel(t, h, url.Values{"provider": {"ollama"}, "model": {"qwen"}})
	location := postLocalModel(t, h, url.Values{"provider": {zaiCodingChoice}, "model": {"glm-5.3"}, "key": {"plan-key"}})
	if location != "/local/models?saved=1" {
		t.Fatalf("adding a second model redirected to %q", location)
	}
	rows := localModelRows(t)
	if len(rows) != 2 || !rows[0].Default || rows[1].Default || rows[1].KeyStatus != "key saved" {
		t.Fatalf("rows after adding %+v", rows)
	}
	if len(reloaded) != 0 {
		t.Fatalf("adding a non-default model reloaded the worker: %v", reloaded)
	}
	zaiID := rows[1].ID

	t.Run("a duplicate edit is refused", func(t *testing.T) {
		w := localModelPost(h, "save", "", url.Values{"id": {zaiID}, "provider": {"ollama"}, "model": {"qwen"}}, nil)
		if w.Code != http.StatusConflict {
			t.Fatalf("HTTP %d, want 409", w.Code)
		}
	})

	t.Run("an unknown id is not found", func(t *testing.T) {
		for _, action := range []string{"default", "delete"} {
			if w := localModelPost(h, action, "missing", nil, nil); w.Code != http.StatusNotFound {
				t.Fatalf("%s: HTTP %d, want 404", action, w.Code)
			}
		}
	})

	t.Run("set default writes prefs and reloads the worker", func(t *testing.T) {
		w := localModelPost(h, "default", zaiID, nil, func(r *http.Request) { r.Header.Set("Accept", "application/json") })
		if w.Code != http.StatusOK {
			t.Fatalf("HTTP %d: %s", w.Code, w.Body.String())
		}
		var view localModelView
		if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		if !view.Applied || !view.Defaulted || view.Page != "local_models" || defaultRow(view.Models).ID != zaiID {
			t.Fatalf("view %+v", view)
		}
		prefs := config.LoadPreferences()
		if prefs.Provider != "zai" || prefs.Model != "glm-5.3" || !prefs.ZAICodingPlan {
			t.Fatalf("prefs %s/%s plan %v", prefs.Provider, prefs.Model, prefs.ZAICodingPlan)
		}
		if got, err := config.LoadProviderAPIKey(prefs, "zai"); err != nil || got != "plan-key" {
			t.Fatal("worker would not find the default model's key")
		}
		if len(reloaded) != 1 || reloaded[0] != "zai/glm-5.3" {
			t.Fatalf("reloads %v", reloaded)
		}
	})

	t.Run("editing the default keeps it default and reloads", func(t *testing.T) {
		postLocalModel(t, h, url.Values{"id": {zaiID}, "provider": {zaiCodingChoice}, "model": {"glm-5.4"}})
		row := defaultRow(localModelRows(t))
		if row == nil || row.ID != zaiID || row.Model != "glm-5.4" || row.KeyStatus != "key saved" {
			t.Fatalf("default after edit %+v", row)
		}
		if reloaded[len(reloaded)-1] != "zai/glm-5.4" {
			t.Fatalf("reloads %v", reloaded)
		}
	})

	t.Run("removing the default promotes the next model", func(t *testing.T) {
		w := localModelPost(h, "delete", zaiID, nil, nil)
		if w.Code != http.StatusSeeOther || !strings.Contains(w.Header().Get("Location"), "removed=1") {
			t.Fatalf("HTTP %d to %q", w.Code, w.Header().Get("Location"))
		}
		rows := localModelRows(t)
		if len(rows) != 1 || !rows[0].Default || rows[0].Model != "qwen" {
			t.Fatalf("rows after removing the default %+v", rows)
		}
		if reloaded[len(reloaded)-1] != "ollama/qwen" {
			t.Fatalf("reloads %v", reloaded)
		}
		if _, err := config.GetCredential(config.SavedModelKeyService, zaiID); err == nil {
			t.Fatal("removed model's key is still in the credential store")
		}
	})

	t.Run("removing the last model leaves none", func(t *testing.T) {
		id := localModelRows(t)[0].ID
		if w := localModelPost(h, "delete", id, nil, nil); w.Code != http.StatusSeeOther {
			t.Fatalf("HTTP %d", w.Code)
		}
		view, err := buildLocalModelView(config.LoadPreferences(), url.Values{"removed": {"1"}})
		if err != nil {
			t.Fatal(err)
		}
		if len(view.Models) != 0 || view.Active != "" || !strings.Contains(view.Notice, "Add a model") {
			t.Fatalf("empty view %+v", view)
		}
		if prefs := config.LoadPreferences(); prefs.Model != "" {
			t.Fatalf("prefs still select %q", prefs.Model)
		}
	})
}

func TestHub_LocalModels_keyNeverLeaves(t *testing.T) {
	const secret = "sk-fixture-never-shown-1234"
	h := newLocalModelHub(t)
	postLocalModel(t, h, url.Values{"provider": {"openai"}, "model": {"gpt-5"}, "key": {secret}})
	for _, accept := range []string{"text/html", "application/json"} {
		r := localModelRequest(http.MethodGet, "")
		r.Header.Set("Accept", accept)
		w := httptest.NewRecorder()
		h.localModelsPage(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: HTTP %d", accept, w.Code)
		}
		if strings.Contains(w.Body.String(), secret) || strings.Contains(w.Body.String(), "sk-fixture") {
			t.Fatalf("%s page contains the API key", accept)
		}
		if !strings.Contains(w.Body.String(), "gpt-5") {
			t.Fatalf("%s page does not list the model", accept)
		}
	}
	w := localModelPost(h, "default", localModelRows(t)[0].ID, nil, func(r *http.Request) { r.Header.Set("Accept", "application/json") })
	if strings.Contains(w.Body.String(), secret) {
		t.Fatal("action JSON contains the API key")
	}
	for _, name := range []string{"config.json", "models.json"} {
		raw, err := os.ReadFile(filepath.Join(config.ConfigDir(), name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), secret) {
			t.Fatalf("%s holds the API key in plain text", name)
		}
	}
}

func TestHub_SaveLocalModel_validation(t *testing.T) {
	tests := []struct {
		name string
		form url.Values
		want int
	}{
		{"unknown provider", url.Values{"provider": {"nope"}, "model": {"m"}}, http.StatusBadRequest},
		{"empty model", url.Values{"provider": {"ollama"}, "model": {""}}, http.StatusBadRequest},
		{"bad Ollama URL", url.Values{"provider": {"ollama"}, "model": {"m"}, "ollama_url": {"ftp://x"}}, http.StatusBadRequest},
		{"cloud provider without any key", url.Values{"provider": {"openai"}, "model": {"gpt-5"}}, http.StatusBadRequest},
		{"key with a newline", url.Values{"provider": {"openai"}, "model": {"gpt-5"}, "key": {"a\nb"}}, http.StatusBadRequest},
		{"unknown id", url.Values{"id": {"missing"}, "provider": {"ollama"}, "model": {"m"}}, http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := newLocalModelHub(t)
			if w := localModelPost(h, "save", "", tt.form, nil); w.Code != tt.want {
				t.Fatalf("HTTP %d, want %d: %s", w.Code, tt.want, w.Body.String())
			}
		})
	}
}

func TestBuildLocalModelView_unlistedActiveModel(t *testing.T) {
	newLocalModelHub(t)
	if err := config.SaveSavedModels([]config.SavedModel{{ID: "a", Provider: "ollama", Model: "qwen"}}); err != nil {
		t.Fatal(err)
	}
	prefs := config.DefaultPreferences()
	prefs.Provider, prefs.Model = "ollama", "typed-in-terminal"
	view, err := buildLocalModelView(prefs, nil)
	if err != nil {
		t.Fatal(err)
	}
	if view.Active == "" || view.Models[0].Default {
		t.Fatalf("view %+v", view)
	}
}

func TestLocalModelNotice(t *testing.T) {
	tests := []struct {
		name  string
		view  localModelView
		empty bool
		want  string
	}{
		{"nothing", localModelView{}, false, ""},
		{"first save", localModelView{Saved: true}, false, "Run muxd in your terminal"},
		{"applied", localModelView{Defaulted: true, Applied: true}, false, "Open terminals use the default"},
		{"restart", localModelView{Saved: true, Restart: true}, false, "muxd stop"},
		{"removed last", localModelView{Removed: true}, true, "Add a model"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := localModelNotice(tt.view, tt.empty)
			if (tt.want == "" && got != "") || !strings.Contains(got, tt.want) {
				t.Fatalf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLocalModelPage_templateFallback(t *testing.T) {
	newLocalModelHub(t)
	tests := []struct {
		name   string
		models []config.SavedModel
		want   []string
	}{
		{"empty list explains what to do", []config.SavedModel{}, []string{"No models yet", `action="/local/models"`, "Add model"}},
		{"rows offer default, edit and remove", []config.SavedModel{
			{ID: "a", Provider: "ollama", Model: "qwen"}, {ID: "b", Provider: "zai", Model: "glm-5.3", ZAICodingPlan: true},
		}, []string{"qwen", "Default", `action="/local/models/b/default"`, `action="/local/models/b/delete"`, `value="zai-coding" selected`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := config.SaveSavedModels(tt.models); err != nil {
				t.Fatal(err)
			}
			prefs := config.DefaultPreferences()
			if len(tt.models) > 0 {
				config.ActivateSavedModel(&prefs, tt.models[0])
			}
			view, err := buildLocalModelView(prefs, nil)
			if err != nil {
				t.Fatal(err)
			}
			var out strings.Builder
			if err := localModelPage.Execute(&out, view); err != nil {
				t.Fatal(err)
			}
			for _, want := range tt.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("page lacks %q", want)
				}
			}
		})
	}
}
