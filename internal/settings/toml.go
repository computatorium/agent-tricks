package settings

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type valueKind uint8

const (
	stringValue valueKind = iota
	integerValue
	booleanValue
	arrayValue
)

type assignment struct {
	path                 []string
	value                string
	kind                 valueKind
	line                 int
	keyStart, keyEnd     int
	valueStart, valueEnd int
}

type tableKind uint8

const (
	implicitTable tableKind = iota + 1
	explicitTable
	dottedTable
	valueNode
)

type section struct {
	path   []string
	insert int
}

type document struct {
	path     string
	text     string
	keys     []assignment
	sections map[string]section
	nodes    map[string]tableKind
}

type parser struct {
	input string
	pos   int
	line  int
}

func parseDocument(path, input string) (document, error) {
	d := document{
		path: path, text: input,
		sections: map[string]section{"": {}},
		nodes:    make(map[string]tableKind),
	}
	if !utf8.ValidString(input) {
		return d, fmt.Errorf("%s: config must be UTF-8", path)
	}
	for i := 0; i < len(input); i++ {
		ch := input[i]
		if ch == '\r' && i+1 < len(input) && input[i+1] == '\n' {
			continue
		}
		if (ch < ' ' && ch != '\t' && ch != '\n') || ch == 0x7f {
			return d, fmt.Errorf("%s:%d: invalid control character", path, strings.Count(input[:i], "\n")+1)
		}
	}

	p := parser{input: input, line: 1}
	var table []string
	for {
		p.skipLayout()
		if p.pos == len(input) {
			return d, nil
		}
		line := p.line
		var err error
		switch p.peek() {
		case '[':
			p.pos++
			table, _, _, err = p.path(']')
			if err == nil {
				err = p.endLine()
			}
			if err == nil {
				err = d.addSection(table, p.pos)
			}
		default:
			var item assignment
			item, err = p.assignment()
			if err == nil {
				item.path = append(slices.Clone(table), item.path...)
				item.line = line
				err = d.addAssignment(table, item, p.pos)
			} else {
				line = p.line
			}
		}
		if err != nil {
			return d, fmt.Errorf("%s:%d: %w", path, line, err)
		}
	}
}

func pathID(parts []string) string {
	return strings.Join(parts, "\x00")
}

func (d *document) addSection(parts []string, insert int) error {
	for i := 1; i < len(parts); i++ {
		id := pathID(parts[:i])
		switch d.nodes[id] {
		case 0:
			d.nodes[id] = implicitTable
		case valueNode:
			return fmt.Errorf("%s is already a value", formatPath(parts[:i]))
		}
	}
	id := pathID(parts)
	if state := d.nodes[id]; state != 0 && state != implicitTable {
		return fmt.Errorf("%s is already defined", formatPath(parts))
	}
	d.nodes[id] = explicitTable
	d.sections[id] = section{parts, insert}
	return nil
}

func (d *document) addAssignment(table []string, item assignment, insert int) error {
	for i := len(table) + 1; i < len(item.path); i++ {
		id := pathID(item.path[:i])
		switch d.nodes[id] {
		case 0, implicitTable:
			d.nodes[id] = dottedTable
		case valueNode, explicitTable:
			return fmt.Errorf("%s is already defined", formatPath(item.path[:i]))
		}
	}
	id := pathID(item.path)
	if d.nodes[id] != 0 {
		return fmt.Errorf("%s is already defined", formatPath(item.path))
	}
	d.nodes[id] = valueNode
	d.keys = append(d.keys, item)
	d.sections[pathID(table)] = section{table, insert}
	return nil
}

func (p *parser) peek() byte {
	if p.pos == len(p.input) {
		return 0
	}
	return p.input[p.pos]
}

func (p *parser) skipSpace() {
	for p.peek() == ' ' || p.peek() == '\t' {
		p.pos++
	}
}

func (p *parser) skipComment() {
	if p.peek() == '#' {
		for p.peek() != 0 && p.peek() != '\n' && p.peek() != '\r' {
			p.pos++
		}
	}
}

func (p *parser) nextLine() bool {
	if p.peek() == '\r' {
		p.pos++
	}
	if p.peek() != '\n' {
		return false
	}
	p.pos++
	p.line++
	return true
}

func (p *parser) skipLayout() {
	for {
		p.skipSpace()
		p.skipComment()
		if !p.nextLine() {
			return
		}
	}
}

func (p *parser) endLine() error {
	p.skipSpace()
	p.skipComment()
	if p.peek() == 0 || p.nextLine() {
		return nil
	}
	return fmt.Errorf("expected end of line")
}

func bareKey(ch byte) bool {
	return ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' ||
		ch >= '0' && ch <= '9' || ch == '_' || ch == '-'
}

func (p *parser) path(terminal byte) (parts []string, start, end int, err error) {
	for {
		p.skipSpace()
		start = p.pos
		var part string
		if p.peek() == '"' || p.peek() == '\'' {
			part, err = p.quoted()
			if err != nil {
				return
			}
			if strings.ContainsFunc(part, unicode.IsControl) {
				err = fmt.Errorf("control character in key")
				return
			}
		} else {
			for bareKey(p.peek()) {
				p.pos++
			}
			if p.pos == start {
				err = fmt.Errorf("expected a key")
				return
			}
			part = p.input[start:p.pos]
		}
		parts = append(parts, part)
		end = p.pos
		p.skipSpace()
		switch p.peek() {
		case terminal:
			p.pos++
			return
		case '.':
			p.pos++
		default:
			err = fmt.Errorf("expected '.' or %q after key", terminal)
			return
		}
	}
}

func (p *parser) quoted() (string, error) {
	start := p.pos
	quote := p.peek()
	p.pos++
	for {
		switch ch := p.peek(); ch {
		case 0, '\r', '\n':
			return "", fmt.Errorf("unterminated string")
		case quote:
			p.pos++
			if quote == '\'' {
				return p.input[start+1 : p.pos-1], nil
			}
			value, err := strconv.Unquote(p.input[start:p.pos])
			if err != nil {
				return "", fmt.Errorf("invalid string escape")
			}
			return value, nil
		case '\\':
			if quote == '"' {
				p.pos++
				if p.peek() == 0 || !strings.ContainsRune(`"\btnfruU`, rune(p.peek())) {
					return "", fmt.Errorf("invalid string escape")
				}
			}
		}
		p.pos++
	}
}

func (p *parser) assignment() (item assignment, err error) {
	item.path, item.keyStart, item.keyEnd, err = p.path('=')
	if err != nil {
		return
	}
	p.skipSpace()
	item.valueStart = p.pos
	item.value, item.kind, err = p.value()
	item.valueEnd = p.pos
	if err == nil {
		err = p.endLine()
	}
	return
}

func (p *parser) value() (string, valueKind, error) {
	switch p.peek() {
	case '"', '\'':
		value, err := p.quoted()
		return value, stringValue, err
	case '[':
		items, err := p.array()
		if err != nil {
			return "", arrayValue, err
		}
		value, err := json.Marshal(items)
		return string(value), arrayValue, err
	}
	start := p.pos
	for p.peek() != 0 && !strings.ContainsRune(" \t\r\n#", rune(p.peek())) {
		p.pos++
	}
	token := p.input[start:p.pos]
	if token == "true" || token == "false" {
		return token, booleanValue, nil
	}
	if n, ok := decimalInteger(token); ok {
		return strconv.FormatInt(n, 10), integerValue, nil
	}
	return "", stringValue, fmt.Errorf("expected a quoted string, boolean, decimal integer, or string array")
}

func decimalInteger(token string) (int64, bool) {
	digits := strings.TrimPrefix(strings.TrimPrefix(token, "+"), "-")
	if digits == "" || len(digits) > 1 && digits[0] == '0' {
		return 0, false
	}
	digit := func(ch byte) bool { return ch >= '0' && ch <= '9' }
	for i := 0; i < len(digits); i++ {
		if digit(digits[i]) {
			continue
		}
		if digits[i] != '_' || i == 0 || i+1 == len(digits) || !digit(digits[i-1]) || !digit(digits[i+1]) {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(strings.ReplaceAll(token, "_", ""), 10, 64)
	return n, err == nil
}

func (p *parser) array() ([]string, error) {
	p.pos++
	items := []string{}
	for {
		p.skipLayout()
		if p.peek() == ']' {
			p.pos++
			return items, nil
		}
		if p.peek() != '"' && p.peek() != '\'' {
			return nil, fmt.Errorf("expected a quoted array item or ']'")
		}
		item, err := p.quoted()
		if err != nil {
			return nil, err
		}
		items = append(items, item)
		p.skipLayout()
		switch p.peek() {
		case ']':
			p.pos++
			return items, nil
		case ',':
			p.pos++
		default:
			return nil, fmt.Errorf("expected ',' or ']' after array item")
		}
	}
}

func formatPath(parts []string) string {
	keys := make([]string, len(parts))
	for i, part := range parts {
		if part != "" && !strings.ContainsFunc(part, func(ch rune) bool {
			return ch >= utf8.RuneSelf || !bareKey(byte(ch))
		}) {
			keys[i] = part
		} else {
			keys[i] = quote(part)
		}
	}
	return strings.Join(keys, ".")
}

func quote(value string) string {
	data, _ := json.Marshal(value)
	return string(data)
}
