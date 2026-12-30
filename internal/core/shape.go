package core

import (
	"fmt"
	"strconv"
	"strings"

	"agenttricks/internal/failure"
)

type Shape struct {
	Raw    string   `json:"raw"`
	Fields []string `json:"fields"`
}

// shapeExamples are valid shapes shown in every shape error.
const shapeExamples = ".x2, 2x5, 2x_x5"

// normalizeShape is the one place the grammar's forgiveness lives: surrounding
// space is ignored and x is case-insensitive. The Pi extension mirrors it.
func normalizeShape(s string) string {
	return strings.ToLower(strings.TrimSpace(s))
}

// LooksLikeShape reports whether s is made only of shape characters, so the
// command line can tell a shape from a workflow or command name. It does not
// say the shape is valid; ParseShape does.
func LooksLikeShape(s string) bool {
	s = normalizeShape(s)
	return s != "" && strings.Trim(s, "0123456789_.x") == ""
}

func ParseShape(s string) (Shape, error) {
	s = normalizeShape(s)
	fields := strings.Split(s, "x")
	if left, right, ok := strings.Cut(s, "_x_"); ok && left != "" && right != "" && !strings.ContainsAny(left+right, "x_") {
		fields = []string{left, "_", right}
	}
	if _, err := parseShapeFields(fields); err != nil {
		return Shape{}, shapeError(s, err)
	}
	return Shape{Raw: s, Fields: fields}, nil
}

// shapeError says what is wrong, shows valid examples and, when a small repair
// makes the input valid, offers that form.
func shapeError(s string, cause error) error {
	why := fmt.Sprintf("%v; valid shapes look like %s", cause, shapeExamples)
	near := nearestShape(s)
	if near != "" {
		why += fmt.Sprintf(" (did you mean %q?)", near)
	}
	e := failure.New(fmt.Sprintf("invalid shape %q", s), why).Misuse()
	if near != "" {
		return e.WithHint("ax plan %s build -- TASK", near)
	}
	return e.WithHint("ax plan 2x5 build -- TASK; ax help plan explains shapes")
}

// nearestShape repairs the common slips: another letter or a symbol where x
// belongs, a bare underscore beside an x, or more than three fields.
func nearestShape(s string) string {
	var fixed strings.Builder
	for _, r := range s {
		switch {
		case r >= '0' && r <= '9', r == '_', r == '.':
			fixed.WriteRune(r)
		default:
			fixed.WriteByte('x')
		}
	}
	candidate := strings.ReplaceAll(fixed.String(), "_x_", "x_x")
	candidate = strings.ReplaceAll(candidate, "_x", "x_x")
	fields := strings.Split(candidate, "x")
	for len(fields) > 1 && fields[len(fields)-1] == "" {
		fields = fields[:len(fields)-1]
	}
	if len(fields) > 3 {
		fields = fields[:3]
	}
	candidate = strings.Join(fields, "x")
	if candidate == s || candidate == "" {
		return ""
	}
	if _, err := ParseShape(candidate); err != nil {
		return ""
	}
	return candidate
}

// NearestShape suggests the valid shape closest to a mistyped word, or "" when
// no small repair makes it valid.
func NearestShape(word string) string { return nearestShape(normalizeShape(word)) }

// LooksLikeShapeTypo reports whether a word that is not shape-shaped is one
// repair away from a shape: it holds a digit and NearestShape finds a valid
// form, as in "2y5". The caller checks workflow and command names first.
func LooksLikeShapeTypo(word string) bool {
	word = normalizeShape(word)
	return !LooksLikeShape(word) && strings.ContainsAny(word, "0123456789") && nearestShape(word) != ""
}

// NotShapeError is the error for a word that is neither a shape nor a known
// workflow: it names the word, shows examples and offers the nearest shape.
func NotShapeError(word string) error {
	word = strings.TrimSpace(word)
	why := "valid shapes look like " + shapeExamples
	near := NearestShape(word)
	if near != "" {
		why += fmt.Sprintf(" (did you mean %q?)", near)
	}
	e := failure.New(fmt.Sprintf("not a shape: %q", word), why).Misuse()
	if near != "" {
		return e.WithHint("ax plan %s build -- TASK", near)
	}
	return e.WithHint("ax plan 2x5 build -- TASK; ax help plan explains shapes")
}

// shapeTypesCount reports whether the user wrote a count in the shape.
func shapeTypesCount(fields []string) bool {
	for _, field := range fields {
		if strings.ContainsAny(field, "0123456789") {
			return true
		}
	}
	return false
}

func parseShapeFields(fields []string) ([3]int, error) {
	var counts [3]int
	if len(fields) == 0 || len(fields) > len(counts) || len(strings.Join(fields, "")) == 0 {
		return counts, fmt.Errorf("expected one to three fields separated by x")
	}
	for i, field := range fields {
		switch field {
		case "", "_":
			continue
		case ".":
			if i == 0 {
				continue
			}
			return counts, fmt.Errorf("the current agent (.) belongs in the first field")
		}
		for _, c := range field {
			if c < '0' || c > '9' {
				return counts, fmt.Errorf("field %d must be a count, _, or an empty field", i+1)
			}
		}
		count, err := strconv.Atoi(field)
		if err != nil {
			return counts, fmt.Errorf("field %d count is out of range", i+1)
		}
		counts[i] = count
	}
	return counts, nil
}
