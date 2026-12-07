package workflow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"agenttricks/internal/core"
	"agenttricks/internal/host"
)

func (x *execution) assignment(ctx context.Context, a core.Assignment, owned, lastFinding, evidence string) (result session, err error) {
	o, work, path := x.opts, x.work, x.path
	dir := work
	mayEdit := x.writes && writable(a.Role)
	if mayEdit {
		tmp, e := os.MkdirTemp(path, "worker-*")
		if e != nil {
			return session{}, e
		}
		defer func() {
			if !errors.Is(err, errSubmoduleEdits) {
				os.RemoveAll(tmp)
			}
		}()
		if _, e = clone(ctx, work, tmp, true); e != nil {
			return session{}, e
		}
		dir = tmp
	}
	children := x.children[a.ID]
	packetResearch := x.plan.ResearchID != "" && isResearchWorkflow(x.plan.Workflow) && a.Role == "researcher" || x.group != nil
	prompt := x.assignmentPrompt(a, owned, lastFinding, evidence, children, packetResearch)
	if a.Role == "reviewer" {
		review, note, remove, err := reviewWorkspace(ctx, work, path, x.cp.Base, x.writes || x.cp.ReviewInput != "")
		if err != nil {
			return session{}, err
		}
		defer remove()
		dir = review
		prompt += "\n" + note
	} else if x.writes && (a.Role == "integrator" || a.Role == "fixer") {
		note, e := x.candidateSummary(ctx, dir)
		if e != nil {
			return session{}, e
		}
		prompt += note
	}
	patchReply := mayEdit && !x.canWrite
	if o.ReadOnly {
		prompt += "\nThe caller selected read-only work. Return the requested analysis or answer without changing files."
	}
	if patchReply {
		prompt += "\nReturn only a unified diff suitable for git apply. Use /dev/null for new files. Return NO_CHANGE if no edit is needed."
	}
	s, out, started, err := x.callModel(ctx, a, dir, prompt, mayEdit, patchReply)
	defer func() { result.Started = started() }()
	if err != nil {
		return session{}, err
	}
	if packetResearch {
		if err := x.readResearchReply(a, &s); err != nil {
			return session{}, err
		}
	}
	if err := x.interpretReply(a, &s, children); err != nil {
		return session{}, err
	}
	if mayEdit {
		if err := x.collectPatch(ctx, &s, dir, patchReply, patchReplyBytes(out.String())); err != nil {
			return session{}, err
		}
	}
	return s, nil
}

// assignmentPrompt is the model's instruction: the plan's prompt plus what this
// role needs to know about its scope, children, evidence and findings.
func (x *execution) assignmentPrompt(a core.Assignment, owned, lastFinding, evidence string, children []string, packetResearch bool) string {
	p := x.plan
	prompt := core.AssignmentPrompt(p, a, children)
	if evidence != "" {
		prompt += "\nIndependent check runner at this revision:\n" + evidence
	}
	if owned != "" {
		prompt += "\nYour owned scope: " + owned
	}
	if len(children) > 0 {
		prompt += "\nReturn only JSON with an assignments object. Map each of these IDs to one distinct behavior, owned files or interface, and check. Do not launch workers. IDs: " + strings.Join(children, ", ")
		if p.Workflow == "research" {
			prompt += "\nAssign distinct research questions or independent cross-checks. Quote the relevant project constraints in each assignment and identify evidence that would answer it."
		}
	}
	if packetResearch {
		prompt += x.researchInstruction(a)
	}
	if a.Role == "reviewer" {
		prompt += "\nReturn only JSON with a findings array of short strings. Return an empty array if clear."
	}
	if lastFinding != "" && (a.Phase == "fix" || (a.Phase == "re-review" && x.repairs[reviewSource(a)])) {
		prompt += "\nFinding to verify or repair: " + lastFinding
	}
	return prompt
}

// candidateSummary tells an integrator or fixer what the candidate changed.
func (x *execution) candidateSummary(ctx context.Context, dir string) (string, error) {
	base := x.cp.Base
	h, err := revision(ctx, dir)
	if err != nil {
		return "", err
	}
	changes, err := git(ctx, dir, nil, "diff", "--no-ext-diff", "--no-textconv", "--stat", "--patch", base, h, "--")
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("\nBase %s. Candidate %s.\n%s", base, h, reviewDiff(changes)), nil
}

// interpretReply decodes the structured parts of a reply: the scopes an owner
// hands to its children and a reviewer's findings.
func (x *execution) interpretReply(a core.Assignment, s *session, children []string) error {
	if len(children) > 0 {
		var answer struct{ Assignments map[string]string }
		if err := decode(s.Reply, &answer); err != nil {
			return err
		}
		for _, id := range children {
			if strings.TrimSpace(answer.Assignments[id]) == "" {
				return fmt.Errorf("%s omitted scope for %s", a.ID, id)
			}
		}
		s.Assignments = answer.Assignments
	}
	if a.Role == "reviewer" {
		finding, err := reviewFindings(a.ID, s.Reply)
		if err != nil {
			return err
		}
		s.Finding = finding
	}
	return nil
}

// collectPatch applies a diff reply, if the host could only reply with one,
// and records what the worker changed.
func (x *execution) collectPatch(ctx context.Context, s *session, dir string, patchReply bool, reply []byte) error {
	if err := scrubRepositoryConfig(ctx, dir); err != nil {
		return err
	}
	if err := checkSubmoduleEdits(ctx, dir); err != nil {
		return err
	}
	if patchReply && s.Reply != "NO_CHANGE" {
		if _, err := git(ctx, dir, reply, "apply", "--index", "--whitespace=nowarn", "-"); err != nil {
			return err
		}
	}
	h, err := revision(ctx, x.work)
	if err != nil {
		return err
	}
	s.Patch, err = stagePatch(ctx, dir, h)
	if err != nil {
		return err
	}
	return checkSubmodulePins(ctx, x.work, dir)
}
func reviewFindings(id, reply string) (string, error) {
	var answer struct{ Findings *[]string }
	if err := decode(reply, &answer); err != nil || answer.Findings == nil {
		return "", fmt.Errorf("%s returned no valid findings array", id)
	}
	for _, finding := range *answer.Findings {
		if strings.TrimSpace(finding) == "" {
			return "", fmt.Errorf("%s returned a blank or null finding", id)
		}
	}
	return strings.Join(*answer.Findings, "\n"), nil
}

func reviewDiff(data []byte) string {
	const budget = 24 << 10
	if len(data) <= budget {
		return string(data)
	}
	return string(data[:budget]) + "\nDiff exceeds the inline budget. Inspect the remaining files in the candidate before issuing a verdict."
}
func totals(sessions map[string]session) (calls, input, output *int) {
	n := 0
	var c, i, o int
	ck, ik, ok := true, true, true
	for _, s := range sessions {
		if s.Skipped {
			continue
		}
		n++
		u := s.Usage
		if u.ModelCalls == nil {
			ck = false
		} else {
			c += *u.ModelCalls
		}
		if u.InputTokens == nil {
			ik = false
		} else {
			i += *u.InputTokens
		}
		if u.OutputTokens == nil {
			ok = false
		} else {
			o += *u.OutputTokens
		}
	}
	if n > 0 {
		if ck {
			calls = &c
		}
		if ik {
			input = &i
		}
		if ok {
			output = &o
		}
	}
	return
}

type replyBuffer struct {
	data     bytes.Buffer
	exceeded bool
}

func (b *replyBuffer) Write(p []byte) (int, error) {
	if b.data.Len()+len(p) > 2<<20 {
		b.exceeded = true
		return 0, errors.New("reply exceeds 2 MiB")
	}
	return b.data.Write(p)
}

func (b *replyBuffer) String() string { return b.data.String() }

func unfence(s string) string {
	if strings.HasPrefix(s, "```") {
		if _, rest, ok := strings.Cut(s, "\n"); ok {
			return strings.TrimSuffix(strings.TrimSpace(rest), "```")
		}
	}
	return s
}
func decode(s string, dst any) error {
	if err := json.Unmarshal([]byte(unfence(s)), dst); err != nil {
		return fmt.Errorf("invalid structured handoff: %w", err)
	}
	return nil
}

// Remove an optional Markdown fence without trimming any line of the diff.
func patchReplyBytes(raw string) []byte {
	start := strings.TrimLeft(raw, " \t\r\n")
	if strings.HasPrefix(start, "```") {
		_, body, ok := strings.Cut(start, "\n")
		end := strings.TrimRight(body, " \t\r\n")
		if ok && strings.HasSuffix(end, "```") {
			body = body[:len(end)-3]
			if i := strings.LastIndexByte(body, '\n'); i >= 0 && strings.TrimSpace(body[i+1:]) == "" {
				raw = body[:i+1]
			}
		}
	}
	if !strings.HasSuffix(raw, "\n") {
		raw += "\n"
	}
	return []byte(raw)
}

// callModel sends the prompt to the host and returns the session built from
// the reply, the raw reply and whether the host started work (reported even
// when the call fails, because it still cost a call).
func (x *execution) callModel(ctx context.Context, a core.Assignment, dir, prompt string, mayEdit, patchReply bool) (session, replyBuffer, func() bool, error) {
	req := host.Request{Host: x.opts.Host, Dir: filepath.Join(dir, x.cp.Subdir), Prompt: prompt, Model: a.Model.ID, Provider: a.Model.Route, Effort: a.Model.NativeEffort, ReadOnly: !mayEdit || patchReply}
	var usage host.Usage
	var begun bool
	req.OnStart = func() { begun = true }
	started := func() bool { return begun }
	req.OnUsage = func(u host.Usage) { usage = u }
	var out replyBuffer
	var log tailBuffer
	began := time.Now()
	err := x.call(ctx, req, &out, &log)
	begun = begun || err == nil
	if out.exceeded {
		return session{}, out, started, fmt.Errorf("%s reply exceeds 2 MiB", a.ID)
	}
	if err != nil {
		return session{}, out, started, fmt.Errorf("%s: %w %s", a.ID, err, strings.TrimSpace(string(log.data)))
	}
	return session{ID: a.ID, Reply: strings.TrimSpace(out.String()), Usage: usage, Elapsed: time.Since(began)}, out, started, nil
}
