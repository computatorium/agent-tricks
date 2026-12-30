package dash

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agenttricks/internal/host"
	"agenttricks/internal/planning"
	"agenttricks/internal/settings"
)

func TestTeamPreviewUsesScopedDefaultsWithoutRunning(t *testing.T) {
	h := webTestHandler(t)
	request := func(method, path, body string, value any) {
		t.Helper()
		w := webTestResponse(h, webTestRequest(h, method, path, body))
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), value) != nil {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	var view webView
	request("GET", "/api/view?screen=team", "", &view)
	if view.Team == nil || len(view.Team.Hosts) != len(host.List()) || len(view.Widgets)+len(view.Layout) > 0 {
		t.Fatalf("wrong team options %+v", view.Team)
	}
	path, err := settings.Path(h.m.o.Project, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("[workflow.review]\nmax_parallel = 7\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var preview webPreview
	request("POST", "/api/team", `{"task":"Review Sam's work","checks":["this-command-does-not-exist"],"overrides":{"effort":["reviewer=high"]}}`, &preview)
	p := preview.Plan
	if p.Recommended == nil || p.Workflow != "review" || p.MaxParallel != 7 || p.Estimates == nil || len(p.Nodes) == 0 || p.Prompts != nil {
		t.Fatalf("preview of recommended team: %+v", p)
	}
	if !strings.Contains(preview.Commands["run"], planning.Quote(p.Task)) || !strings.Contains(preview.Commands["expand"], "--check ") {
		t.Fatal(preview.Commands)
	}
	if len(h.m.kick) != 0 {
		t.Fatal("preview requested a refresh")
	}
	request("POST", "/api/team", `{"task":"Prepare a patch","shape":"2x2","workflow":"build+review","overrides":{"max-parallel":["2"]}}`, &preview)
	if len(preview.Plan.Warnings) == 0 || len(preview.Plan.Workflows) != 2 || preview.Plan.MaxParallel != 2 {
		t.Fatalf("preview missed limit or workflow: %+v", preview.Plan)
	}
}

func TestTeamPreviewRejectsUnsupportedAndOversizedRequests(t *testing.T) {
	h := webTestHandler(t)
	for _, body := range []string{
		`{}`, `{"task":"   "}`, `{"task":"test","harness":"missing"}`, `{"task":"test","shape":"2y5"}`,
		`{"task":"test","shape":".x257"}`, `{"task":"test","overrides":{"agents":["99999999"]}}`,
		`{"task":"test","checks":["go test && exit"]}`, `{"task":"test","overrides":{"usage.keys":["secret"]}}`,
		`{"task":"test","run":true}`, `{"task":"test","project":".."}`, `{"task":"` + strings.Repeat("a", 17000) + `"}`,
	} {
		w := webTestResponse(h, webTestRequest(h, "POST", "/api/team", body))
		if w.Code != http.StatusBadRequest {
			t.Errorf("%d on %.90s", w.Code, body)
		}
	}
	r := webTestRequest(h, "POST", "/api/team", `{"task":"test"}`)
	r.Header.Del("Origin")
	if webTestResponse(h, r).Code != http.StatusForbidden {
		t.Fatal("a preview without origin succeeded")
	}
}
