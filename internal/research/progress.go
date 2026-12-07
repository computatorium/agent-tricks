package research

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Progress reports one source starting or finishing, for the command to show.
type Progress struct {
	Source  string
	Done    bool
	Count   int
	Reason  string // set when the source failed or was left behind
	Elapsed time.Duration
}

type progressKey struct{}

type progressSink struct {
	mu   sync.Mutex
	send func(Progress)
}

// WithProgress makes searches under ctx report each source. The callback runs
// one call at a time, on the source's own goroutine, so it must return quickly.
func WithProgress(ctx context.Context, send func(Progress)) context.Context {
	return context.WithValue(ctx, progressKey{}, &progressSink{send: send})
}

func announce(ctx context.Context, p Progress) {
	if sink, ok := ctx.Value(progressKey{}).(*progressSink); ok {
		sink.mu.Lock()
		defer sink.mu.Unlock()
		sink.send(p)
	}
}

// sourceBudget is how long one source may take before the search goes on
// without it: a few seconds, plus the spacing the source itself asks for.
func sourceBudget(name string) time.Duration {
	budget := 5 * time.Second
	if idx, ok := indexNamed(name); ok {
		budget += idx.Spacing
	}
	return budget
}

func indexNamed(name string) (Index, bool) {
	for _, idx := range Indexes {
		if idx.Name == name {
			return idx, true
		}
	}
	return Index{}, false
}

// methodOf says how a result of the source was retrieved.
func methodOf(name string, fromCache bool) string {
	if fromCache {
		return "cache"
	}
	if idx, ok := indexNamed(name); ok {
		return idx.Method.String()
	}
	return MethodAPI.String()
}

// reasonText turns a source's failure into one line that says what happened
// and what to do, without a Go type name or a bare system error.
func reasonText(err error, budget time.Duration) string {
	var pause EnginePause
	var wait sourcePause
	var status int
	text := err.Error()
	switch {
	case errors.As(err, &pause):
		return text + "; it will be tried again after the pause"
	case errors.As(err, &wait):
		return text + "; try again after that time"
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Sprintf("no answer within %s; the results did not wait for it; search again or narrow with --source", budget.Round(time.Second))
	case errors.Is(err, errLate):
		return "still pending when results were returned; name it with --source to wait for it"
	case errors.Is(err, errAccessWall):
		return text + "; it asks for a login or a human check, which ax never does"
	}
	if _, scan := fmt.Sscanf(text, "HTTP %d", &status); scan == nil {
		switch {
		case status == http.StatusTooManyRequests:
			return text + "; rate limited, try again later"
		case status >= 500:
			return text + "; the service is down, try again later or use another --source"
		case status == http.StatusForbidden || status == http.StatusUnauthorized:
			return text + "; the service refused this client, name another --source"
		}
	}
	if strings.Contains(text, "no such host") || strings.Contains(text, "connection refused") || strings.Contains(text, "dial tcp") {
		return "cannot reach the service; check the network connection or search offline with ax research find"
	}
	return text
}

var errLate = errors.New("index still pending after enough results arrived")
