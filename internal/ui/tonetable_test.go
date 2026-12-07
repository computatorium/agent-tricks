package ui

import (
	"bytes"
	"strings"
	"testing"
)

func TestToneTablePaintsOnlyTheCellsThatAskAndKeepsColumnsAligned(t *testing.T) {
	rows := [][]string{{"work", "signed-in"}, {"home", "signed-out"}}
	tone := func(row, column int) Tone {
		if column == 1 && row == 0 {
			return ToneGood
		}
		if column == 1 {
			return ToneBad
		}
		return ToneNormal
	}

	var plain bytes.Buffer
	New(&plain, Caps{Width: 80}).ToneTable([]string{"NAME", "LOGIN"}, rows, tone)
	if want := "NAME  LOGIN\nwork  signed-in\nhome  signed-out\n"; plain.String() != want {
		t.Errorf("without colour:\n%q\nwant\n%q", plain.String(), want)
	}

	var colour bytes.Buffer
	New(&colour, Caps{Terminal: true, Color: true, Width: 80}).ToneTable([]string{"NAME", "LOGIN"}, rows, tone)
	lines := strings.Split(strings.TrimRight(colour.String(), "\n"), "\n")
	if len(lines) != 4 { // header, rule, two rows
		t.Fatalf("lines = %q", lines)
	}
	good, bad := LookOf(ToneGood, Depth16).SGR(Depth16)+"signed-in", LookOf(ToneBad, Depth16).SGR(Depth16)+"signed-out"
	if !strings.Contains(lines[2], good) || !strings.Contains(lines[3], bad) {
		t.Errorf("rows are not painted by tone:\n%q\n%q", lines[2], lines[3])
	}
	if !strings.HasPrefix(lines[2], "work  ") {
		t.Errorf("a cell that asked for no tone was painted: %q", lines[2])
	}
}
