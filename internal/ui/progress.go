package ui

import (
	"sync"
	"time"
)

var spinnerFrames = [2][]string{
	{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"},
	{"|", "/", "-", "\\"},
}

const frameInterval = 90 * time.Millisecond

// Progress announces work that may take a while and returns a function to call
// when it ends. Nothing shows until the work has run for 150 ms, so fast
// commands stay quiet; without motion it never writes, so agents and pipes see
// only results. Point a Printer at stderr to keep progress out of results.
func (p *Printer) Progress(label string) (done func()) {
	return p.ProgressLive(func() string { return label })
}

// ProgressLive is Progress with a label read on every frame, for work whose
// status changes while it runs. The spinner reads the label in a goroutine.
func (p *Printer) ProgressLive(label func() string) (done func()) {
	if !p.caps.Motion || !p.caps.Terminal {
		return func() {}
	}
	stop := make(chan struct{})
	finished := make(chan struct{})
	go p.spin(label, stop, finished)
	var once sync.Once
	return func() {
		once.Do(func() {
			close(stop)
			<-finished
		})
	}
}

func (p *Printer) spin(label func() string, stop <-chan struct{}, finished chan<- struct{}) {
	defer close(finished)
	select {
	case <-stop:
		return
	case <-time.After(p.delay):
	}
	frames := spinnerFrames[1]
	if p.caps.Unicode {
		frames = spinnerFrames[0]
	}
	ticker := time.NewTicker(frameInterval)
	defer ticker.Stop()
	for i := 0; ; i++ {
		p.write("\r\x1b[K" + p.Paint(StyleCyan, frames[i%len(frames)]) + " " + Clean(label()))
		select {
		case <-stop:
			p.write("\r\x1b[K")
			return
		case <-ticker.C:
		}
	}
}
