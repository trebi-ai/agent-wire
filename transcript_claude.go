package agentwire

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type claudeCall struct {
	ID       string    `json:"id"`
	Name     string    `json:"name,omitempty"`
	Kind     ToolKind  `json:"kind,omitempty"`
	Input    string    `json:"input,omitempty"`
	Server   string    `json:"server,omitempty"`
	Command  string    `json:"command,omitempty"`
	Dir      string    `json:"dir,omitempty"`
	Start    time.Time `json:"start,omitzero"`
	Turn     int       `json:"turn,omitempty"`
	SubAgent bool      `json:"subAgent,omitempty"`
}

type claudeBackground struct {
	Name     string    `json:"name"`
	Kind     ToolKind  `json:"kind"`
	Input    string    `json:"input,omitempty"`
	Server   string    `json:"server,omitempty"`
	Command  string    `json:"command,omitempty"`
	Dir      string    `json:"dir,omitempty"`
	SubAgent bool      `json:"subAgent,omitempty"`
	At       time.Time `json:"at,omitzero"`
}

type claudeMessage struct {
	ID       string    `json:"id"`
	Model    string    `json:"model,omitempty"`
	Start    time.Time `json:"start,omitzero"`
	Last     time.Time `json:"last,omitzero"`
	Turn     int       `json:"turn,omitempty"`
	Cwd      string    `json:"cwd,omitempty"`
	Branch   string    `json:"branch,omitempty"`
	Usage    *Usage    `json:"usage,omitempty"`
	HasUsage bool      `json:"hasUsage,omitempty"`
}

type claudeState struct {
	V           int                         `json:"v"`
	Info        TranscriptInfo              `json:"info"`
	SessionSeen bool                        `json:"sessionSeen,omitempty"`
	Turn        int                         `json:"turn,omitempty"`
	Boundary    time.Time                   `json:"boundary,omitzero"`
	TurnEnd     time.Time                   `json:"turnEnd,omitzero"`
	LastAt      time.Time                   `json:"lastAt,omitzero"`
	OpenMsg     *claudeMessage              `json:"openMsg,omitempty"`
	Held        []claudeMessage             `json:"held,omitempty"`
	LastMsg     string                      `json:"lastMsg,omitempty"`
	Tools       map[string]*claudeCall      `json:"tools,omitempty"`
	Background  map[string]claudeBackground `json:"background,omitempty"`
}

type claudeMeta struct {
	AgentType   string `json:"agentType"`
	Description string `json:"description"`
	ToolUseID   string `json:"toolUseId"`
	Model       string `json:"model"`
	SpawnDepth  int    `json:"spawnDepth"`
}

type claudeToolResult struct {
	ID      string
	IsError bool
}

var (
	claudeNotPrompt       = []string{"<task-notification>", "[Request interrupted by user", "<command-name>", "<local-command-stdout>", "<bash-input>", "<bash-stdout>"}
	claudeNotifyToolUse   = regexp.MustCompile(`<tool-use-id>\s*([^<\s]+)\s*</tool-use-id>`)
	claudeBackgroundLimit = 256
)

func claudePathInfo(path string) (subagent bool, agent, parent string) {
	base := filepath.Base(path)
	if filepath.Base(filepath.Dir(path)) != "subagents" || !strings.HasPrefix(base, "agent-") || !strings.HasSuffix(base, ".jsonl") {
		return false, "", ""
	}
	agent = strings.TrimSuffix(strings.TrimPrefix(base, "agent-"), ".jsonl")
	parent = filepath.Base(filepath.Dir(filepath.Dir(path)))
	if agent == "" || parent == "" || parent == "." || parent == string(filepath.Separator) {
		return false, "", ""
	}
	return true, agent, parent
}

func claudeFileStem(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func claudePathID(path string) (string, string) {
	if sub, agent, parent := claudePathInfo(path); sub {
		return agent, parent
	}
	return claudeFileStem(path), ""
}

func claudeReadMeta(path string) (claudeMeta, bool) {
	var m claudeMeta
	if !strings.HasSuffix(path, ".jsonl") {
		return m, false
	}
	b, err := os.ReadFile(strings.TrimSuffix(path, ".jsonl") + ".meta.json")
	if err != nil {
		return m, false
	}
	if json.Unmarshal(b, &m) != nil {
		return m, false
	}
	return m, true
}

func findClaude(home, id string) (Transcript, error) {
	globs := []string{
		filepath.Join(home, "projects", "*", id+".jsonl"),
		filepath.Join(home, "projects", "*", "*", "subagents", "agent-"+id+".jsonl"),
	}
	for _, pattern := range globs {
		hits, _ := filepath.Glob(pattern)
		sort.Strings(hits)
		var best Transcript
		var bestMod time.Time
		for _, path := range hits {
			fi, err := os.Stat(path)
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					continue
				}
				return Transcript{}, err
			}
			if !fi.Mode().IsRegular() {
				continue
			}
			if best.Path == "" || fi.ModTime().After(bestMod) {
				best = Transcript{Harness: Claude, ID: id, Path: path, Size: fi.Size(), ModTime: fi.ModTime()}
				bestMod = fi.ModTime()
			}
		}
		if best.Path != "" {
			if _, _, parent := claudePathInfo(best.Path); parent != "" {
				best.Parent = parent
			}
			return best, nil
		}
	}
	return Transcript{}, ErrNoTranscript
}

func listClaude(home string, since time.Time) ([]Transcript, error) {
	var out []Transcript
	add := func(path string, t Transcript) error {
		fi, err := os.Stat(path)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if !fi.Mode().IsRegular() || fi.ModTime().Before(since) {
			return nil
		}
		t.Path, t.Size, t.ModTime = path, fi.Size(), fi.ModTime()
		out = append(out, t)
		return nil
	}
	mains, err := filepath.Glob(filepath.Join(home, "projects", "*", "*.jsonl"))
	if err != nil {
		return nil, err
	}
	for _, path := range mains {
		if err := add(path, Transcript{Harness: Claude, ID: claudeFileStem(path)}); err != nil {
			return nil, err
		}
	}
	subs, err := filepath.Glob(filepath.Join(home, "projects", "*", "*", "subagents", "agent-*.jsonl"))
	if err != nil {
		return nil, err
	}
	for _, path := range subs {
		sub, agent, parent := claudePathInfo(path)
		if !sub {
			continue
		}
		if err := add(path, Transcript{Harness: Claude, ID: agent, Parent: parent}); err != nil {
			return nil, err
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func claudeApplyMeta(st *claudeState, path string, subagent bool, agent, parent string) {
	if !subagent {
		return
	}
	st.Info.ID = agent
	st.Info.Agent = agent
	st.Info.Parent = parent
	st.Info.Root = parent
	if meta, ok := claudeReadMeta(path); ok {
		if meta.AgentType != "" {
			st.Info.AgentType = meta.AgentType
		}
		if meta.Description != "" {
			st.Info.Task = clipRunes(meta.Description, 200)
		}
		if meta.Model != "" && st.Info.Model == "" {
			st.Info.Model = meta.Model
		}
	}
}

func readClaude(ctx context.Context, t Transcript, cur TranscriptCursor, o TranscriptOptions) (TranscriptRead, error) {
	f, err := os.Open(t.Path)
	if err != nil {
		return TranscriptRead{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return TranscriptRead{}, err
	}
	st := claudeState{V: transcriptStateVersion}
	valid := true
	if len(cur.State) > 0 {
		if err := json.Unmarshal(cur.State, &st); err != nil || st.V != transcriptStateVersion {
			valid = false
		}
	} else if cur.Offset > 0 {
		valid = false
	}
	reset, offset := transcriptStateReset(cur, fi.Size(), func() bool { return valid })
	if reset || offset == 0 {
		st = claudeState{V: transcriptStateVersion}
	}
	if st.Tools == nil {
		st.Tools = map[string]*claudeCall{}
	}
	if st.Background == nil {
		st.Background = map[string]claudeBackground{}
	}
	subagent, agent, parent := claudePathInfo(t.Path)
	if !subagent && t.Parent != "" && t.ID != "" {
		subagent, agent, parent = true, t.ID, t.Parent
	}
	claudeApplyMeta(&st, t.Path, subagent, agent, parent)
	read := TranscriptRead{Reset: reset, Events: []TranscriptEvent{}}
	events := &read.Events
	newOffset, err := readTranscriptLines(ctx, f, offset, o.Final, func(pos int64, line []byte) error {
		var m map[string]any
		if json.Unmarshal(line, &m) != nil || m == nil {
			return nil
		}
		claudeLine(&st, m, pos, o, events, subagent)
		return nil
	})
	if err != nil {
		return read, err
	}
	if o.Final {
		claudeCloseOpenTools(&st, events)
		claudeCloseMsg(&st)
		claudeEmitHeld(&st, events)
	}
	if !subagent && !st.SessionSeen && st.Info.ID == "" {
		st.Info.ID = firstNonEmpty(t.ID, claudeFileStem(t.Path))
	}
	read.Info = st.Info
	read.Cursor = TranscriptCursor{Offset: newOffset, State: marshalTranscriptState(st)}
	return read, nil
}

func claudeLine(st *claudeState, m map[string]any, pos int64, o TranscriptOptions, events *[]TranscriptEvent, subagent bool) {
	if !subagent && !st.SessionSeen {
		if sid := str(m["sessionId"]); sid != "" {
			st.Info.ID = sid
			st.SessionSeen = true
		}
	}
	if v := str(m["version"]); v != "" && st.Info.Version == "" {
		st.Info.Version = v
	}
	if v := str(m["entrypoint"]); v != "" && st.Info.Origin == "" {
		st.Info.Origin = v
	}
	lineAt := parseTranscriptTime(str(m["timestamp"]))
	if !lineAt.IsZero() {
		st.LastAt = lineAt
		if st.Info.Started.IsZero() {
			st.Info.Started = lineAt
		}
	}
	typ := str(m["type"])
	if typ != "assistant" && typ != "user" {
		return
	}
	if claudeTruthy(m["isSidechain"]) && !subagent {
		return
	}
	at := lineAt
	if at.IsZero() {
		at = st.LastAt
	}
	if cwd := str(m["cwd"]); cwd != "" {
		st.Info.Cwd = cwd
		st.Info.Branch = str(m["gitBranch"])
	}
	msg, _ := m["message"].(map[string]any)
	if msg == nil {
		return
	}
	if typ == "assistant" {
		claudeAssistant(st, m, msg, at, pos, o, events)
		return
	}
	claudeUser(st, m, msg, at, pos, o, events)
}

func claudeAssistant(st *claudeState, m map[string]any, msg map[string]any, at time.Time, pos int64, o TranscriptOptions, events *[]TranscriptEvent) {
	id := str(msg["id"])
	if id == "" {
		id = str(m["requestId"])
	}
	model := str(msg["model"])
	if id == "" || model == "<synthetic>" {
		return
	}
	if st.OpenMsg != nil && st.OpenMsg.ID != id {
		claudeCloseMsg(st)
	}
	if st.OpenMsg == nil {
		if st.LastMsg == id && len(st.Held) > 0 && st.Held[len(st.Held)-1].ID == id {
			// A late entry of a closed message updates it but does not open a new model span.
			m := &st.Held[len(st.Held)-1]
			m.Last = at
			if model != "" {
				m.Model = model
				if u, ok := claudeUsageFromMessage(msg, id, model); ok {
					m.Usage = &u
					m.HasUsage = true
				}
			}
		} else {
			claudeEmitHeld(st, events)
			start := st.Boundary
			if start.IsZero() || start.After(at) {
				start = at
			}
			st.OpenMsg = &claudeMessage{
				ID: id, Model: model, Start: start, Last: at, Turn: st.Turn,
				Cwd: st.Info.Cwd, Branch: st.Info.Branch,
			}
		}
	}
	if st.OpenMsg != nil && st.OpenMsg.ID == id {
		st.OpenMsg.Last = at
		if model != "" {
			st.OpenMsg.Model = model
		}
		if model != "" {
			if u, ok := claudeUsageFromMessage(msg, id, model); ok {
				st.OpenMsg.Usage = &u
				st.OpenMsg.HasUsage = true
			}
		}
	}
	if model != "" && st.Info.Model == "" {
		st.Info.Model = model
	}
	var tools bool
	blocks := claudeBlocks(msg["content"])
	for i, b := range blocks {
		switch str(b["type"]) {
		case "text":
			text := str(b["text"])
			if text == "" {
				continue
			}
			evText := ""
			if o.Text {
				evText = text
			}
			*events = append(*events, TranscriptEvent{
				Event: Event{Type: EventAssistant, At: at, Turn: st.Turn, Text: evText},
				ID:    fmt.Sprintf("b%d:%d", pos, i),
			})
		case "tool_use":
			callID := str(b["id"])
			if callID == "" {
				continue
			}
			tools = true
			name := str(b["name"])
			input := claudeToolInput(b["input"])
			kind := classifyToolName(name)
			sub := claudeIsSubagentTool(name)
			cmd := ""
			dir := ""
			if kind == ToolExec {
				cmd = claudeExecCommand(b["input"])
				dir = firstNonEmpty(str(m["cwd"]), st.Info.Cwd)
			}
			st.Tools[callID] = &claudeCall{
				ID: callID, Name: name, Kind: kind, Input: input, Server: claudeMCPServer(name),
				Command: cmd, Dir: dir, Start: at, Turn: st.Turn, SubAgent: sub,
			}
			if sub || (name == "Bash" && claudeRunInBackground(input)) {
				claudeAddBackground(st, callID, claudeBackground{
					Name: name, Kind: kind, Input: input, Server: claudeMCPServer(name),
					Command: cmd, Dir: dir, SubAgent: sub, At: at,
				})
			}
		}
	}
	switch {
	case tools:
		st.TurnEnd = time.Time{}
	case len(st.Tools) == 0:
		st.TurnEnd = at
	}
}

func claudeUsageFromMessage(msg map[string]any, id, model string) (Usage, bool) {
	um, _ := msg["usage"].(map[string]any)
	if um == nil {
		return Usage{}, false
	}
	u := Usage{
		Input:         int64(num(um["input_tokens"])),
		Output:        int64(num(um["output_tokens"])),
		CacheRead:     int64(num(um["cache_read_input_tokens"])),
		CacheCreation: int64(num(um["cache_creation_input_tokens"])),
	}
	if cc, _ := um["cache_creation"].(map[string]any); cc != nil {
		claudeSetSplit(&u, int64(num(cc["ephemeral_5m_input_tokens"])), int64(num(cc["ephemeral_1h_input_tokens"])))
	}
	if details, _ := um["output_tokens_details"].(map[string]any); details != nil {
		u.Reasoning = int64(num(details["thinking_tokens"]))
	}
	u.Model = model
	u.MessageID = id
	return u, true
}

func claudeUser(st *claudeState, m map[string]any, msg map[string]any, at time.Time, pos int64, o TranscriptOptions, events *[]TranscriptEvent) {
	text, hasContent, results := claudeUserContent(msg["content"])
	refused := claudeRefused(m)
	if len(results) > 0 {
		for _, result := range results {
			claudeResult(st, result, at, refused, events)
		}
		claudeCloseMsg(st)
		st.Boundary = at
		st.TurnEnd = time.Time{}
		return
	}
	isMeta := claudeTruthy(m["isMeta"])
	isCompact := claudeTruthy(m["isCompactSummary"])
	isTranscript := claudeTruthy(m["isVisibleInTranscriptOnly"])
	turnOrigin := str(m["turnOrigin"])
	head := strings.TrimSpace(text)
	notification := (turnOrigin == "task_notification" && !isCompact && !isTranscript) ||
		(turnOrigin == "" && strings.HasPrefix(head, "<task-notification>"))
	if notification {
		if !st.TurnEnd.IsZero() && at.After(st.TurnEnd) {
			if match := claudeNotifyToolUse.FindStringSubmatch(text); match != nil {
				if bg, ok := st.Background[match[1]]; ok {
					waitID := str(m["uuid"])
					if waitID == "" {
						waitID = fmt.Sprintf("%s.%d", match[1], at.UnixMilli())
					}
					*events = append(*events, TranscriptEvent{
						Event: Event{Type: EventTool, At: at, Turn: st.Turn, Tool: toolFacts(&ToolEvent{
							ID: match[1], Name: bg.Name, Kind: bg.Kind, Input: bg.Input, Server: bg.Server, Status: "completed",
							Command: bg.Command, Dir: bg.Dir,
						}, nil)},
						ID:       "wait:" + waitID,
						Start:    st.TurnEnd,
						SubAgent: bg.SubAgent,
					})
				}
			}
		}
		claudeCloseMsg(st)
		st.Boundary = at
		st.TurnEnd = time.Time{}
		if text != "" {
			claudeEmitUser(st, m, at, pos, text, o, events)
		}
		return
	}
	prompt := claudeIsPrompt(turnOrigin, head, hasContent, isMeta, isCompact, isTranscript)
	if prompt {
		claudeCloseMsg(st)
		st.Turn++
		st.Boundary = at
		st.TurnEnd = time.Time{}
		claudeEmitUser(st, m, at, pos, text, o, events)
		return
	}
	if at.After(st.Boundary) {
		st.Boundary = at
	}
	if !isMeta && !isCompact && !isTranscript && (text != "" || hasContent) {
		claudeEmitUser(st, m, at, pos, text, o, events)
	}
}

func claudeIsPrompt(turnOrigin, head string, content, isMeta, isCompact, isTranscript bool) bool {
	if isMeta || isCompact || isTranscript {
		return false
	}
	if turnOrigin != "" {
		return true
	}
	if !content {
		return false
	}
	for _, prefix := range claudeNotPrompt {
		if strings.HasPrefix(head, prefix) {
			return false
		}
	}
	return true
}

func claudeEmitUser(st *claudeState, m map[string]any, at time.Time, pos int64, text string, o TranscriptOptions, events *[]TranscriptEvent) {
	evText := ""
	if o.Text {
		evText = text
	}
	id := str(m["uuid"])
	if id == "" {
		id = fmt.Sprintf("b%d", pos)
	}
	*events = append(*events, TranscriptEvent{
		Event: Event{Type: EventUser, At: at, Turn: st.Turn, Text: evText},
		ID:    id,
	})
}

func claudeUserContent(content any) (string, bool, []claudeToolResult) {
	var parts []string
	var results []claudeToolResult
	present := false
	if s, ok := content.(string); ok {
		if s != "" {
			present = true
		}
		return s, present, nil
	}
	for _, b := range claudeBlocks(content) {
		switch str(b["type"]) {
		case "tool_result":
			results = append(results, claudeToolResult{ID: str(b["tool_use_id"]), IsError: claudeTruthy(b["is_error"])})
		case "text":
			parts = append(parts, str(b["text"]))
			present = true
		case "image", "document":
			present = true
		}
	}
	text := strings.Join(parts, "\n")
	return text, present || text != "", results
}

func claudeBlocks(v any) []map[string]any {
	list, _ := v.([]any)
	if len(list) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(list))
	for _, item := range list {
		if b, _ := item.(map[string]any); b != nil {
			out = append(out, b)
		}
	}
	return out
}

func claudeResult(st *claudeState, result claudeToolResult, at time.Time, refused bool, events *[]TranscriptEvent) {
	call, ok := st.Tools[result.ID]
	if !ok {
		return
	}
	delete(st.Tools, call.ID)
	status := "completed"
	if result.IsError || refused {
		status = "failed"
	}
	end := at
	if end.Before(call.Start) {
		end = call.Start
	}
	*events = append(*events, TranscriptEvent{
		Event: Event{Type: EventTool, At: end, Turn: call.Turn, Tool: toolFacts(&ToolEvent{
			ID: call.ID, Name: call.Name, Kind: call.Kind, Input: call.Input, Server: call.Server,
			Status: status, Paths: toolPaths(call.Kind, call.Input),
			Command: call.Command, Dir: call.Dir,
		}, nil)},
		ID:       call.ID,
		Start:    call.Start,
		SubAgent: call.SubAgent,
		Refused:  refused,
	})
}

func claudeAddBackground(st *claudeState, id string, bg claudeBackground) {
	if len(st.Background) >= claudeBackgroundLimit {
		var oldest string
		var oldestAt time.Time
		for k := range st.Background {
			at := st.Background[k].At
			if oldest == "" || at.Before(oldestAt) {
				oldest, oldestAt = k, at
			}
		}
		if oldest != "" {
			delete(st.Background, oldest)
		}
	}
	st.Background[id] = bg
}

func claudeCloseMsg(st *claudeState) {
	if st.OpenMsg == nil {
		return
	}
	m := *st.OpenMsg
	st.OpenMsg = nil
	st.LastMsg = m.ID
	if m.Last.After(st.Boundary) {
		st.Boundary = m.Last
	}
	st.Held = append(st.Held, m)
}

func claudeEmitHeld(st *claudeState, events *[]TranscriptEvent) {
	for _, m := range st.Held {
		if !m.HasUsage || m.Usage == nil || m.Model == "" {
			continue
		}
		end := m.Last
		if end.Before(m.Start) {
			end = m.Start
		}
		u := *m.Usage
		u.Model = m.Model
		u.MessageID = m.ID
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventUsage, At: end, Turn: m.Turn, Usage: &u},
			ID:    m.ID,
			Start: m.Start,
		})
	}
	st.Held = nil
}

func claudeCloseOpenTools(st *claudeState, events *[]TranscriptEvent) {
	ids := make([]string, 0, len(st.Tools))
	for id := range st.Tools {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := st.Tools[ids[i]], st.Tools[ids[j]]
		if a.Start.Equal(b.Start) {
			return ids[i] < ids[j]
		}
		return a.Start.Before(b.Start)
	})
	for _, id := range ids {
		call := st.Tools[id]
		at := st.LastAt
		if at.IsZero() {
			at = call.Start
		}
		if at.Before(call.Start) {
			at = call.Start
		}
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventTool, At: at, Turn: call.Turn, Tool: toolFacts(&ToolEvent{
				ID: call.ID, Name: call.Name, Kind: call.Kind, Input: call.Input, Server: call.Server,
				Status: "cancelled", Paths: toolPaths(call.Kind, call.Input),
				Command: call.Command, Dir: call.Dir,
			}, nil)},
			ID:       call.ID,
			Start:    call.Start,
			SubAgent: call.SubAgent,
		})
	}
	st.Tools = map[string]*claudeCall{}
}

func claudeToolInput(v any) string {
	if v == nil {
		return "{}"
	}
	b, err := json.Marshal(v)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func claudeExecCommand(v any) string {
	switch t := v.(type) {
	case map[string]any:
		return str(t["command"])
	case string:
		return t
	}
	return ""
}

func claudeRunInBackground(input string) bool {
	var in struct {
		RunInBackground bool `json:"run_in_background"`
	}
	if json.Unmarshal([]byte(input), &in) != nil {
		return false
	}
	return in.RunInBackground
}

func claudeIsSubagentTool(name string) bool {
	return name == "Agent" || name == "Task"
}

func claudeMCPServer(name string) string {
	rest, ok := strings.CutPrefix(name, "mcp__")
	if !ok {
		return ""
	}
	server, _, _ := strings.Cut(rest, "__")
	return server
}

func claudeRefused(m map[string]any) bool {
	s, _ := m["toolUseResult"].(string)
	return s == "User rejected tool use"
}

func claudeTruthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case float64:
		return t != 0
	case string:
		return t != ""
	case []any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	}
	return true
}
