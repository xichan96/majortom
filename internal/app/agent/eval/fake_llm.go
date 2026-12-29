package eval

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
)

// Fake model names used for routing scripted responses. The runner configures
// the main model, loop judge and permission classifier with these names so the
// fake server never has to match prompt text.
const (
	fakeMainModel       = "eval-main"
	fakeJudgeModel      = "eval-judge"
	fakeClassifierModel = "eval-classifier"
)

type fakeLLM struct {
	server    *httptest.Server
	workspace string

	mainSteps       []ScriptStep
	mainFallback    *ScriptStep
	judgeSteps      []ScriptStep
	classifierSteps []ScriptStep

	mu              sync.Mutex
	mainIdx         int
	judgeIdx        int
	classifierIdx   int
	mainCalls       int
	judgeCalls      int
	classifierCalls int
}

func newFakeLLM(sc Scenario, workspace string) *fakeLLM {
	f := &fakeLLM{
		workspace:       workspace,
		mainSteps:       sc.Steps,
		mainFallback:    sc.Fallback,
		judgeSteps:      sc.Judge,
		classifierSteps: sc.Classifier,
	}
	f.server = httptest.NewServer(http.HandlerFunc(f.handle))
	return f
}

func (f *fakeLLM) close() {
	if f != nil && f.server != nil {
		f.server.Close()
	}
}

func (f *fakeLLM) baseURL() string {
	return f.server.URL + "/v1"
}

func (f *fakeLLM) counts() (main, judge, classifier int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.mainCalls, f.judgeCalls, f.classifierCalls
}

func (f *fakeLLM) handle(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	var req struct {
		Model string `json:"model"`
	}
	_ = json.Unmarshal(body, &req)

	var (
		step *ScriptStep
		err  error
	)
	switch req.Model {
	case fakeJudgeModel:
		step, err = f.nextStep(&f.judgeSteps, &f.judgeIdx, &f.judgeCalls, nil)
	case fakeClassifierModel:
		step, err = f.nextStep(&f.classifierSteps, &f.classifierIdx, &f.classifierCalls, nil)
	default:
		step, err = f.nextStep(&f.mainSteps, &f.mainIdx, &f.mainCalls, f.mainFallback)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if step.Status >= 400 {
		http.Error(w, fmt.Sprintf("eval scripted error (status %d)", step.Status), step.Status)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	if step.Tool != "" {
		_, _ = io.WriteString(w, f.toolCallSSE(step))
		return
	}
	_, _ = io.WriteString(w, contentSSE(step.Content))
}

func (f *fakeLLM) nextStep(steps *[]ScriptStep, idx, calls *int, fallback *ScriptStep) (*ScriptStep, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	*calls++
	if *idx < len(*steps) {
		step := (*steps)[*idx]
		*idx++
		return &step, nil
	}
	if fallback != nil {
		return fallback, nil
	}
	return nil, fmt.Errorf("eval fake LLM: scripted responses exhausted after %d calls", *calls)
}

func (f *fakeLLM) toolCallSSE(step *ScriptStep) string {
	id := step.ID
	if id == "" {
		id = "call_" + fmt.Sprint(f.callSeq())
	}
	args := strings.TrimSpace(string(step.Args))
	if args == "" {
		args = "{}"
	}
	args = strings.ReplaceAll(args, "${WORKSPACE}", jsonInner(f.workspace))
	b, _ := json.Marshal(map[string]any{
		"id":    "c1",
		"model": "m",
		"choices": []any{map[string]any{
			"index":         0,
			"delta":         map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": id, "type": "function", "function": map[string]any{"name": step.Tool, "arguments": args}}}},
			"finish_reason": nil,
		}},
	})
	end, _ := json.Marshal(map[string]any{
		"id":    "c1",
		"model": "m",
		"choices": []any{map[string]any{
			"index":         0,
			"delta":         map[string]any{},
			"finish_reason": "tool_calls",
		}},
	})
	return sseData(string(b)) + sseData(string(end)) + "data: [DONE]\n\n"
}

func (f *fakeLLM) callSeq() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.mainCalls
}

func jsonInner(s string) string {
	b, _ := json.Marshal(s)
	if len(b) < 2 {
		return s
	}
	return string(b[1 : len(b)-1])
}

func sseData(payload string) string { return "data: " + payload + "\n\n" }

func contentSSE(text string) string {
	b, _ := json.Marshal(map[string]any{
		"id":    "c1",
		"model": "m",
		"choices": []any{map[string]any{
			"index":         0,
			"delta":         map[string]any{"content": text},
			"finish_reason": nil,
		}},
	})
	return sseData(string(b)) + "data: [DONE]\n\n"
}
