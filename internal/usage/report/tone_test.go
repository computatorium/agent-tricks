package report

import (
	"testing"

	"agenttricks/internal/ui"
)

func TestReportTonesAreTheSharedTones(t *testing.T) {
	pairs := []struct{ report, shared ui.Tone }{
		{ToneNormal, ui.ToneNormal}, {ToneStrong, ui.ToneStrong}, {ToneDim, ui.ToneDim}, {ToneFaint, ui.ToneFaint},
		{ToneGood, ui.ToneGood}, {ToneWarn, ui.ToneWarn}, {ToneBad, ui.ToneBad}, {ToneAccent, ui.ToneAccent},
		{ToneHeading, ui.ToneHeading}, {ToneLabel, ui.ToneLabel},
	}
	for _, pair := range pairs {
		if pair.report != pair.shared {
			t.Errorf("report tone %d differs from ui tone %d", pair.report, pair.shared)
		}
	}
}

func TestPartsPaintFaintDifferentlyFromDim(t *testing.T) {
	p, _ := printer(ui.Caps{Color: true, Depth: ui.DepthTrueColor})
	dim, faint := P(ToneDim, "x").Paint(p), P(ToneFaint, "x").Paint(p)
	if dim == faint {
		t.Errorf("dim and faint both paint %q", dim)
	}
	plain, _ := printer(ui.Caps{})
	if got := P(ToneBad, "x").Paint(plain); got != "x" {
		t.Errorf("plain output = %q", got)
	}
}
