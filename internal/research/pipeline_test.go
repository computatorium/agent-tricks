package research

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestChooseMixFollowsTheQuestion(t *testing.T) {
	tests := []struct {
		question string
		want     []Group
		reason   string
	}{
		{"Eiffel Tower height", []Group{GroupReference, GroupWeb, GroupPapers}, "no topic cue"},
		{"Which library implements incremental parsing?", []Group{GroupCode, GroupPackages, GroupDiscussion}, `"implement"`},
		{"RFC for HTTP caching", []Group{GroupStandards, GroupDocs}, `"rfc"`},
		{"clinical trial evidence for vitamin D", []Group{GroupPapers}, `"evidence"`},
		{"federal tax regulation changes", []Group{GroupGovernment, GroupData}, `"regulation"`},
		{"latest Go release news", []Group{GroupNews}, `"news"`},
	}
	for _, tc := range tests {
		m := ChooseMix(tc.question)
		for _, g := range append(tc.want, GroupReference, GroupWeb) {
			if !m.Contains(g) {
				t.Errorf("%q: mix %v lacks %s", tc.question, m.Groups, g)
			}
		}
		if !strings.Contains(m.Reason, tc.reason) {
			t.Errorf("%q: reason %q", tc.question, m.Reason)
		}
	}
}

func TestSourcesOfTheSameWorkCountOnce(t *testing.T) {
	seen := make(sourceNumbers)
	urls := []string{
		"https://doi.org/10.1000/ABC.1",
		"https://dx.doi.org/10.1000/abc.1",
		"https://arxiv.org/abs/2101.00001v2",
		"https://arxiv.org/pdf/2101.00001v1.pdf",
		"https://example.org/other",
	}
	n := 0
	for _, u := range urls {
		if id := seen.number(Source{URL: u}, n+1); id > n {
			n = id
		}
	}
	if n != 3 {
		t.Fatalf("counted %d distinct works, want 3", n)
	}
}

func TestReasonTextSaysWhatToDo(t *testing.T) {
	tests := []struct {
		err  error
		want string
	}{
		{context.DeadlineExceeded, "did not wait for it"},
		{errLate, "--source"},
		{errors.New("HTTP 429 Too Many Requests"), "rate limited"},
		{errors.New("HTTP 503 Service Unavailable"), "try again later"},
		{EnginePause{"bing", time.Now().Add(time.Hour), "HTTP 429"}, "pause"},
		{errAccessWall, "never does"},
	}
	for _, tc := range tests {
		if got := reasonText(tc.err, 5*time.Second); !strings.Contains(got, tc.want) {
			t.Errorf("%v: %q lacks %q", tc.err, got, tc.want)
		}
	}
}

func TestProgressReportsEachSourceOnce(t *testing.T) {
	var started, finished []string // the sink serializes calls, so no lock is needed
	ctx := WithProgress(t.Context(), func(p Progress) {
		if p.Done {
			finished = append(finished, p.Source)
		} else {
			started = append(started, p.Source)
		}
	})
	s := Search{Query: "topic", Providers: []string{"crossref", "datacite"}}
	client := &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		return response(r, 503, "text/plain", ""), nil
	})}
	_, _, _ = Find(ctx, client, s, 3) // both sources fail; only the events matter here
	if len(started) != 2 || len(finished) != 2 {
		t.Fatal(started, finished)
	}
}
