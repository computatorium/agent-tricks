package logs

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
)

// The cache is a compact binary file, not JSON: a busy machine holds hundreds
// of thousands of events and decoding them must cost next to nothing. Numbers
// are varints, floats are 8 bytes, and each file record carries its own string
// table because the same model, session and project repeat on most events.
//
//	magic "axev", version
//	files: count, then per file
//	  path, harness, root, size, mtime, offset, flags, parser state (JSON)
//	  strings: count, each
//	  events: count, each
//	    time, provider, model, surface, tier, uid, session, project, billing (string indexes),
//	    input, output, cache read, cache write, cache write 1h, reasoning, flags, cost if flagged
//	  limit windows: count, each
//	    time, plan (string index), minutes, used, resets, credit flags, balance
var cacheMagic = []byte("axev")

const (
	fileSubagent = 1

	eventHasCost  = 1
	eventSubagent = 2

	creditPresent    = 1
	creditHas        = 2
	creditUnlimited  = 4
	creditHasBalance = 8
)

var errCorrupt = errors.New("corrupt usage cache")

type stringTable struct {
	index map[string]uint64
	list  []string
}

// add returns the table index of text; 0 is the empty string, which is not stored.
func (t *stringTable) add(text string) uint64 {
	if text == "" {
		return 0
	}
	if id, ok := t.index[text]; ok {
		return id
	}
	t.list = append(t.list, text)
	id := uint64(len(t.list))
	t.index[text] = id
	return id
}

type writer struct{ buf []byte }

func (w *writer) uvarint(v uint64) { w.buf = binary.AppendUvarint(w.buf, v) }
func (w *writer) varint(v int64)   { w.buf = binary.AppendVarint(w.buf, v) }
func (w *writer) float(v float64) {
	w.buf = binary.LittleEndian.AppendUint64(w.buf, math.Float64bits(v))
}
func (w *writer) bytes(b []byte) { w.uvarint(uint64(len(b))); w.buf = append(w.buf, b...) }
func (w *writer) text(s string)  { w.uvarint(uint64(len(s))); w.buf = append(w.buf, s...) }

// encodeFiles serialises file records, in path order so the output is stable.
func encodeFiles(files map[string]*fileRec) ([]byte, error) {
	paths := make([]string, 0, len(files))
	for path := range files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	w := &writer{buf: append([]byte(nil), cacheMagic...)}
	w.uvarint(cacheVersion)
	w.uvarint(uint64(len(paths)))
	for _, path := range paths {
		if err := encodeFile(w, path, files[path]); err != nil {
			return nil, err
		}
	}
	return w.buf, nil
}

func encodeFile(w *writer, path string, rec *fileRec) error {
	state, err := json.Marshal(rec.State)
	if err != nil {
		return fmt.Errorf("encode state of %s: %w", path, err)
	}
	var flags uint64
	if rec.Subagent {
		flags |= fileSubagent
	}
	w.text(path)
	w.text(rec.Harness)
	w.text(rec.Root)
	w.varint(rec.Size)
	w.varint(rec.MTime)
	w.varint(rec.Offset)
	w.uvarint(flags)
	w.bytes(state)

	table := &stringTable{index: map[string]uint64{}}
	body := &writer{}
	encodeEvents(body, table, rec.Records)
	encodeWindows(body, table, rec.State.Windows)
	w.uvarint(uint64(len(table.list)))
	for _, s := range table.list {
		w.text(s)
	}
	w.buf = append(w.buf, body.buf...)
	return nil
}

func encodeEvents(w *writer, table *stringTable, records []record) {
	w.uvarint(uint64(len(records)))
	for _, r := range records {
		w.varint(r.Time)
		for _, s := range []string{r.Provider, r.Model, r.Surface, r.Tier, r.UID, r.Session, r.Project, r.Billing} {
			w.uvarint(table.add(s))
		}
		for _, n := range []int64{r.Input, r.Output, r.CacheRead, r.CacheWrite, r.CacheHour, r.Reasoning} {
			w.varint(n)
		}
		var flags uint64
		if r.HasCost {
			flags |= eventHasCost
		}
		if r.Subagent {
			flags |= eventSubagent
		}
		w.uvarint(flags)
		if r.HasCost {
			w.float(r.Cost)
		}
	}
}

func encodeWindows(w *writer, table *stringTable, windows []limitWindow) {
	w.uvarint(uint64(len(windows)))
	for _, win := range windows {
		w.varint(win.Time)
		w.uvarint(table.add(win.Plan))
		w.varint(int64(win.Minutes))
		w.float(win.Used)
		w.varint(win.Resets)
		var flags uint64
		var balance float64
		if c := win.Credits; c != nil {
			flags, balance = creditPresent, c.Balance
			for _, set := range []struct {
				on  bool
				bit uint64
			}{{c.Has, creditHas}, {c.Unlimited, creditUnlimited}, {c.HasBalance, creditHasBalance}} {
				if set.on {
					flags |= set.bit
				}
			}
		}
		w.uvarint(flags)
		w.float(balance)
	}
}

// reader decodes with a sticky error, so a truncated or damaged file never
// panics and the caller checks once.
type reader struct {
	data []byte
	err  error
}

func (r *reader) fail() { r.err = errCorrupt }

func (r *reader) uvarint() uint64 {
	v, n := binary.Uvarint(r.data)
	if n <= 0 {
		r.fail()
		return 0
	}
	r.data = r.data[n:]
	return v
}

func (r *reader) varint() int64 {
	v, n := binary.Varint(r.data)
	if n <= 0 {
		r.fail()
		return 0
	}
	r.data = r.data[n:]
	return v
}

func (r *reader) float() float64 {
	if len(r.data) < 8 {
		r.fail()
		return 0
	}
	v := math.Float64frombits(binary.LittleEndian.Uint64(r.data))
	r.data = r.data[8:]
	return v
}

func (r *reader) bytes() []byte {
	n := r.uvarint()
	if n > uint64(len(r.data)) {
		r.fail()
		return nil
	}
	b := r.data[:n]
	r.data = r.data[n:]
	return b
}

func (r *reader) text() string { return string(r.bytes()) }

// count reads an element count and rejects one that cannot fit in the rest of
// the data, so a damaged count cannot allocate gigabytes.
func (r *reader) count() int {
	n := r.uvarint()
	if n > uint64(len(r.data)) {
		r.fail()
		return 0
	}
	return int(n)
}

// decodeFiles parses a cache. Any structural damage fails the whole cache.
func decodeFiles(data []byte) (map[string]*fileRec, error) {
	r := &reader{data: data}
	if len(data) < len(cacheMagic) || string(data[:len(cacheMagic)]) != string(cacheMagic) {
		return nil, errCorrupt
	}
	r.data = data[len(cacheMagic):]
	if version := r.uvarint(); r.err != nil || version != cacheVersion {
		return nil, fmt.Errorf("%w: unreadable or another version", errCorrupt)
	}
	files := map[string]*fileRec{}
	total := r.count()
	for range total {
		path := r.text()
		rec := decodeFile(r)
		if r.err != nil {
			return nil, r.err
		}
		files[path] = rec
	}
	if r.err != nil || len(r.data) != 0 {
		return nil, fmt.Errorf("%w: missing or trailing data", errCorrupt)
	}
	return files, nil
}

func decodeFile(r *reader) *fileRec {
	rec := &fileRec{Harness: r.text(), Root: r.text(), Size: r.varint(), MTime: r.varint(), Offset: r.varint()}
	rec.Subagent = r.uvarint()&fileSubagent != 0
	if state := r.bytes(); r.err == nil && json.Unmarshal(state, &rec.State) != nil {
		r.fail()
	}
	strs := make([]string, r.count())
	for i := range strs {
		strs[i] = r.text()
	}
	str := func() string {
		id := r.uvarint()
		switch {
		case id == 0:
			return ""
		case id > uint64(len(strs)):
			r.fail()
			return ""
		}
		return strs[id-1]
	}
	decodeEvents(r, rec, str)
	decodeWindows(r, rec, str)
	return rec
}

func decodeEvents(r *reader, rec *fileRec, str func() string) {
	rec.Records = make([]record, 0, r.count())
	for r.err == nil && len(rec.Records) < cap(rec.Records) {
		e := record{Time: r.varint()}
		e.Provider, e.Model, e.Surface, e.Tier = str(), str(), str(), str()
		e.UID, e.Session, e.Project, e.Billing = str(), str(), str(), str()
		e.Input, e.Output, e.CacheRead = r.varint(), r.varint(), r.varint()
		e.CacheWrite, e.CacheHour, e.Reasoning = r.varint(), r.varint(), r.varint()
		flags := r.uvarint()
		e.Subagent = flags&eventSubagent != 0
		if e.HasCost = flags&eventHasCost != 0; e.HasCost {
			e.Cost = r.float()
		}
		rec.Records = append(rec.Records, e)
	}
}

func decodeWindows(r *reader, rec *fileRec, str func() string) {
	count := r.count()
	for range count {
		w := limitWindow{Time: r.varint(), Plan: str(), Minutes: int(r.varint()), Used: r.float(), Resets: r.varint()}
		flags, balance := r.uvarint(), r.float()
		if flags&creditPresent != 0 {
			w.Credits = &creditRecord{Has: flags&creditHas != 0, Unlimited: flags&creditUnlimited != 0,
				HasBalance: flags&creditHasBalance != 0, Balance: balance}
		}
		if r.err != nil {
			return
		}
		rec.State.Windows = append(rec.State.Windows, w)
	}
}
