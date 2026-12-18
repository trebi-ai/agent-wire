package agentwire

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type codexCall struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Namespace string    `json:"namespace,omitempty"`
	Arguments string    `json:"arguments,omitempty"`
	Command   string    `json:"command,omitempty"`
	Dir       string    `json:"dir,omitempty"`
	Start     time.Time `json:"start,omitzero"`
}

type codexState struct {
	V                     int                   `json:"v"`
	Info                  TranscriptInfo        `json:"info"`
	SawHeader             bool                  `json:"sawHeader,omitempty"`
	Turn                  int                   `json:"turn,omitempty"`
	OpenTurn              bool                  `json:"openTurn,omitempty"`
	TurnUsage             Usage                 `json:"turnUsage,omitempty"`
	LastInput             time.Time             `json:"lastInput,omitzero"`
	LastAt                time.Time             `json:"lastAt,omitzero"`
	OpenCalls             map[string]*codexCall `json:"openCalls,omitempty"`
	Collab                map[string][]string   `json:"collab,omitempty"`
	LastTotal             *Usage                `json:"lastTotal,omitempty"`
	UsageRecordAfterCount bool                  `json:"usageRecordAfterCount,omitempty"`
}

var codexRolloutName = regexp.MustCompile(`^rollout-.*-([0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12})\.jsonl$`)

func codexFileID(base string) string {
	m := codexRolloutName.FindStringSubmatch(base)
	if len(m) == 2 {
		return m[1]
	}
	return ""
}

func codexUUIDv7Millis(id string) (int64, bool) {
	if len(id) != 36 || id[8] != '-' || id[13] != '-' || id[18] != '-' || id[23] != '-' || id[14] != '7' {
		return 0, false
	}
	h := id[0:8] + id[9:13]
	n, err := strconv.ParseUint(h, 16, 64)
	if err != nil {
		return 0, false
	}
	return int64(n), true
}

func findCodex(home, id string) (Transcript, error) {
	var paths []string
	if ms, ok := codexUUIDv7Millis(id); ok {
		day := time.UnixMilli(ms).In(time.Local)
		for _, d := range []time.Time{day, day.AddDate(0, 0, -1), day.AddDate(0, 0, 1)} {
			dir := filepath.Join(home, "sessions", d.Format("2006"), d.Format("01"), d.Format("02"))
			m, _ := filepath.Glob(filepath.Join(dir, "rollout-*-"+id+".jsonl"))
			paths = append(paths, m...)
		}
	}
	if len(paths) == 0 {
		m, _ := filepath.Glob(filepath.Join(home, "sessions", "*", "*", "*", "rollout-*-"+id+".jsonl"))
		paths = append(paths, m...)
	}
	if len(paths) == 0 {
		m, _ := filepath.Glob(filepath.Join(home, "archived_sessions", "rollout-*-"+id+".jsonl"))
		paths = append(paths, m...)
	}
	sort.Strings(paths)
	for _, p := range paths {
		fi, err := os.Stat(p)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return Transcript{}, err
		}
		return Transcript{Harness: Codex, ID: id, Path: p, Size: fi.Size(), ModTime: fi.ModTime()}, nil
	}
	return Transcript{}, ErrNoTranscript
}

func listCodex(home string, since time.Time) ([]Transcript, error) {
	var out []Transcript
	walk := func(root string) error {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					return nil
				}
				return err
			}
			if d.IsDir() {
				return nil
			}
			id := codexFileID(d.Name())
			if id == "" {
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				if errors.Is(err, os.ErrNotExist) {
					return nil
				}
				return err
			}
			if fi.ModTime().Before(since) {
				return nil
			}
			out = append(out, Transcript{Harness: Codex, ID: id, Path: path, Size: fi.Size(), ModTime: fi.ModTime()})
			return nil
		})
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if err := walk(filepath.Join(home, "sessions")); err != nil {
		return nil, err
	}
	if err := walk(filepath.Join(home, "archived_sessions")); err != nil {
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func readCodex(ctx context.Context, t Transcript, cur TranscriptCursor, o TranscriptOptions) (TranscriptRead, error) {
	f, err := os.Open(t.Path)
	if err != nil {
		return TranscriptRead{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return TranscriptRead{}, err
	}
	st := codexState{V: transcriptStateVersion}
	valid := true
	if len(cur.State) > 0 {
		if err := json.Unmarshal(cur.State, &st); err != nil || st.V != transcriptStateVersion {
			valid = false
		}
	} else if cur.Offset > 0 {
		valid = false
	}
	reset, offset := transcriptStateReset(cur, fi.Size(), func() bool { return valid })
	if reset {
		st = codexState{V: transcriptStateVersion}
	} else if offset == 0 {
		st = codexState{V: transcriptStateVersion}
	}
	if st.OpenCalls == nil {
		st.OpenCalls = map[string]*codexCall{}
	}
	if st.Collab == nil {
		st.Collab = map[string][]string{}
	}
	read := TranscriptRead{Reset: reset, Events: []TranscriptEvent{}}
	events := &read.Events
	newOffset, err := readTranscriptLines(ctx, f, offset, o.Final, func(pos int64, line []byte) error {
		var m map[string]any
		if json.Unmarshal(line, &m) != nil || m == nil {
			return nil
		}
		typ := str(m["type"])
		if !st.SawHeader {
			if typ != "session_meta" {
				return transcriptHeaderError("first line is not a session record")
			}
		}
		lineAt := parseTranscriptTime(str(m["timestamp"]))
		if lineAt.IsZero() {
			lineAt = st.LastAt
		}
		if !lineAt.IsZero() {
			st.LastAt = lineAt
		}
		payload, _ := m["payload"].(map[string]any)
		if payload == nil {
			payload = map[string]any{}
		}
		evID := codexLineID(m, pos)
		switch typ {
		case "session_meta":
			codexSessionMeta(&st, payload, lineAt, evID, events)
		case "turn_context":
			if cwd := str(payload["cwd"]); cwd != "" {
				st.Info.Cwd = cwd
			}
			if model := str(payload["model"]); model != "" {
				st.Info.Model = model
			}
		case "token_usage_record":
			codexUsageRecord(&st, payload, lineAt, evID, events)
		case "event_msg":
			if err := codexEventMsg(&st, payload, lineAt, evID, o, events); err != nil {
				return err
			}
		case "response_item":
			codexResponseItem(&st, payload, lineAt, evID, events)
		}
		return nil
	})
	if err != nil {
		return read, err
	}
	if o.Final {
		codexCloseOpen(&st, events)
	}
	read.Info = st.Info
	read.Cursor = TranscriptCursor{Offset: newOffset, State: marshalTranscriptState(st)}
	return read, nil
}

func codexLineID(m map[string]any, pos int64) string {
	if _, ok := m["ordinal"]; ok {
		return fmt.Sprintf("o%d", int64(num(m["ordinal"])))
	}
	return fmt.Sprintf("b%d", pos)
}

func codexSessionMeta(st *codexState, p map[string]any, at time.Time, evID string, events *[]TranscriptEvent) {
	st.SawHeader = true
	info := &st.Info
	info.ID = firstNonEmpty(str(p["id"]), str(p["session_id"]))
	info.Cwd = str(p["cwd"])
	info.Version = str(p["cli_version"])
	if origin := str(p["originator"]); origin != "" {
		info.Origin = origin
	}
	if t := parseTranscriptTime(str(p["timestamp"])); !t.IsZero() {
		info.Started = t
	} else if !at.IsZero() {
		info.Started = at
	}
	if git, _ := p["git"].(map[string]any); git != nil {
		info.Branch = str(git["branch"])
	}
	parent := str(p["parent_thread_id"])
	agent := str(p["agent_nickname"])
	role := str(p["agent_role"])
	depth := 0
	if src, _ := p["source"].(map[string]any); src != nil {
		if sub, _ := src["subagent"].(map[string]any); sub != nil {
			if ts, _ := sub["thread_spawn"].(map[string]any); ts != nil {
				parent = firstNonEmpty(parent, str(ts["parent_thread_id"]))
				agent = firstNonEmpty(agent, str(ts["agent_nickname"]))
				role = firstNonEmpty(role, str(ts["agent_role"]))
				depth = int(num(ts["depth"]))
			}
		}
	}
	info.Parent = parent
	if parent != "" {
		info.Agent = agent
		info.AgentType = role
		if depth == 1 {
			info.Root = parent
		} else {
			info.Root = ""
		}
	}
	id := info.ID
	if id == "" {
		id = evID
	}
	*events = append(*events, TranscriptEvent{
		Event: Event{Type: EventInit, At: at, SessionID: info.ID},
		ID:    id,
	})
}

func codexUsageRecord(st *codexState, p map[string]any, at time.Time, evID string, events *[]TranscriptEvent) {
	u := Usage{}
	if m, _ := p["usage"].(map[string]any); m != nil {
		if b := codexBreakdown(m); b != nil {
			u = *b
		}
	}
	u.Model = firstNonEmpty(str(p["model"]), st.Info.Model)
	u.MessageID = str(p["response_id"])
	if u.MessageID == "" {
		u.MessageID = fmt.Sprintf("%s:%s", st.Info.ID, evID)
	}
	ev := TranscriptEvent{
		Event: Event{Type: EventUsage, At: at, Turn: st.Turn, Usage: &u},
		ID:    u.MessageID,
		Start: st.LastInput,
	}
	*events = append(*events, ev)
	if st.OpenTurn {
		addTranscriptUsage(&st.TurnUsage, u)
	}
	st.UsageRecordAfterCount = true
}

func codexEventMsg(st *codexState, p map[string]any, at time.Time, evID string, o TranscriptOptions, events *[]TranscriptEvent) error {
	switch str(p["type"]) {
	case "task_started":
		if st.OpenTurn {
			res := &Result{Subtype: "interrupted", Usage: st.TurnUsage}
			*events = append(*events, TranscriptEvent{
				Event: Event{Type: EventResult, At: at, Turn: st.Turn, Result: res},
				ID:    evID,
			})
			st.OpenTurn = false
			st.TurnUsage = Usage{}
		}
		st.Turn++
		st.OpenTurn = true
		st.TurnUsage = Usage{}
		st.LastInput = at
	case "task_complete":
		res := &Result{Subtype: "success", Usage: st.TurnUsage}
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventResult, At: at, Turn: st.Turn, Result: res},
			ID:    evID,
		})
		st.OpenTurn = false
		st.TurnUsage = Usage{}
	case "token_count":
		codexTokenCount(st, p, at, evID, events)
	case "item_completed":
		codexItemCompleted(st, p, at, evID, o, events)
	case "user_message":
		text := firstNonEmpty(str(p["message"]), str(p["text"]), flattenTranscriptText(p["content"]))
		if st.Info.Parent != "" && st.Info.Task == "" && text != "" {
			st.Info.Task = clipRunes(text, 200)
		}
		evText := ""
		if o.Text {
			evText = text
		}
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventUser, At: at, Turn: st.Turn, Text: evText},
			ID:    evID,
		})
		st.LastInput = at
	case "agent_message":
		text := firstNonEmpty(str(p["message"]), str(p["text"]), flattenTranscriptText(p["content"]))
		evText := ""
		if o.Text {
			evText = text
		}
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventAssistant, At: at, Turn: st.Turn, Text: evText},
			ID:    evID,
		})
	}
	return nil
}

func codexTokenCount(st *codexState, p map[string]any, at time.Time, evID string, events *[]TranscriptEvent) {
	var total Usage
	if info, _ := p["info"].(map[string]any); info != nil {
		if m, _ := info["total_token_usage"].(map[string]any); m != nil {
			if b := codexBreakdown(m); b != nil {
				total = *b
			}
		}
	}
	if !st.UsageRecordAfterCount {
		var base Usage
		if st.LastTotal != nil {
			base = *st.LastTotal
		}
		delta := codexUsageSub(total, base)
		if transcriptUsageNonZero(delta) {
			delta.Model = st.Info.Model
			delta.MessageID = fmt.Sprintf("%s:%s", st.Info.ID, evID)
			ev := TranscriptEvent{
				Event: Event{Type: EventUsage, At: at, Turn: st.Turn, Usage: &delta},
				ID:    delta.MessageID,
				Start: st.LastInput,
			}
			*events = append(*events, ev)
			if st.OpenTurn {
				addTranscriptUsage(&st.TurnUsage, delta)
			}
		}
	}
	st.UsageRecordAfterCount = false
	tcopy := total
	st.LastTotal = &tcopy
}

func codexItemCompleted(st *codexState, p map[string]any, at time.Time, evID string, o TranscriptOptions, events *[]TranscriptEvent) {
	item, _ := p["item"].(map[string]any)
	if item == nil {
		return
	}
	typ := str(item["type"])
	id := str(item["id"])
	itemStart := transcriptTimeMS(p["started_at_ms"])
	itemEnd := transcriptTimeMS(p["completed_at_ms"])
	itemAt := at
	if !itemEnd.IsZero() {
		itemAt = itemEnd
	}
	switch typ {
	case "UserMessage":
		text := itemTranscriptText(item)
		if st.Info.Parent != "" && st.Info.Task == "" && text != "" {
			st.Info.Task = clipRunes(text, 200)
		}
		evText := ""
		if o.Text {
			evText = text
		}
		eventID := id
		if eventID == "" {
			eventID = evID
		}
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventUser, At: itemAt, Turn: st.Turn, Text: evText},
			ID:    eventID,
		})
		if !itemAt.IsZero() {
			st.LastInput = itemAt
		}
	case "AgentMessage":
		text := itemTranscriptText(item)
		evText := ""
		if o.Text {
			evText = text
		}
		eventID := id
		if eventID == "" {
			eventID = evID
		}
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventAssistant, At: itemAt, Turn: st.Turn, Text: evText},
			ID:    eventID,
		})
	case "CommandExecution":
		call := st.OpenCalls[id]
		delete(st.OpenCalls, id)
		start := firstTime(itemStart, callStart(call))
		if start.IsZero() {
			start = firstTime(callStart(call), itemStart)
		}
		exit := codexExitCode(item["exit_code"])
		status := "completed"
		if (exit != nil && *exit != 0) || str(item["status"]) == "failed" {
			status = "failed"
		}
		toolID := firstNonEmpty(id, callID(call), evID)
		cmd := codexCommandInput(item["command"])
		if cmd == "" {
			cmd = callCommand(call)
		}
		dir := firstNonEmpty(str(item["workdir"]), callDir(call), st.Info.Cwd)
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventTool, At: itemAt, Turn: st.Turn, Tool: &ToolEvent{
				ID: toolID, Name: "command", Kind: ToolExec, Input: codexCommandInput(item["command"]),
				Status: status, ExitCode: exit,
			}},
			ID:      toolID,
			Start:   start,
			Command: cmd,
			Dir:     dir,
		})
	case "McpToolCall":
		call := st.OpenCalls[id]
		delete(st.OpenCalls, id)
		start := firstTime(itemStart, callStart(call))
		status := "completed"
		if str(item["status"]) == "failed" {
			status = "failed"
		}
		toolID := firstNonEmpty(id, callID(call), evID)
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventTool, At: itemAt, Turn: st.Turn, Tool: &ToolEvent{
				ID: toolID, Name: "mcp:" + str(item["tool"]), Kind: ToolMCP, Server: str(item["server"]),
				Input: jsonText(item["arguments"]), Status: status,
			}},
			ID:    toolID,
			Start: start,
		})
	case "FileChange":
		call := st.OpenCalls[id]
		delete(st.OpenCalls, id)
		start := firstTime(itemStart, callStart(call))
		status := "completed"
		if str(item["status"]) == "failed" {
			status = "failed"
		}
		toolID := firstNonEmpty(id, callID(call), evID)
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventTool, At: itemAt, Turn: st.Turn, Tool: &ToolEvent{
				ID: toolID, Name: "fileChange", Kind: ToolEdit, Paths: codexFilePaths(item), Status: status,
			}},
			ID:    toolID,
			Start: start,
		})
	case "WebSearch":
		toolID := firstNonEmpty(id, evID)
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventTool, At: itemAt, Turn: st.Turn, Tool: &ToolEvent{
				ID: toolID, Name: "web_search", Kind: ToolSearch, Status: "completed",
			}},
			ID:    toolID,
			Start: itemStart,
		})
	case "CollabAgentToolCall":
		var subs []string
		if list, _ := item["receiver_thread_ids"].([]any); list != nil {
			for _, v := range list {
				if s := str(v); s != "" {
					subs = append(subs, s)
				}
			}
		}
		if id != "" && len(subs) > 0 {
			st.Collab[id] = subs
		}
	}
}

func codexResponseItem(st *codexState, p map[string]any, at time.Time, evID string, events *[]TranscriptEvent) {
	switch str(p["type"]) {
	case "function_call":
		callID := str(p["call_id"])
		if callID == "" {
			callID = evID
		}
		if st.OpenCalls == nil {
			st.OpenCalls = map[string]*codexCall{}
		}
		arguments := jsonText(p["arguments"])
		args := codexArgumentsMap(arguments)
		cmd := codexCommandFromArgs(args)
		dir := firstNonEmpty(str(args["workdir"]), st.Info.Cwd)
		st.OpenCalls[callID] = &codexCall{
			ID: callID, Name: str(p["name"]), Namespace: str(p["namespace"]),
			Arguments: arguments, Command: cmd, Dir: dir, Start: at,
		}
	case "function_call_output":
		st.LastInput = at
		callID := str(p["call_id"])
		call := st.OpenCalls[callID]
		if call == nil {
			return
		}
		delete(st.OpenCalls, callID)
		name, kind, input, server, sub, subs := codexCallTool(call, st.Collab)
		delete(st.Collab, callID)
		toolID := firstNonEmpty(callID, call.ID, evID)
		cmd, dir := "", ""
		if kind == ToolExec {
			cmd, dir = call.Command, call.Dir
		}
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventTool, At: at, Turn: st.Turn, Tool: &ToolEvent{
				ID: toolID, Name: name, Kind: kind, Input: input, Server: server, Status: "completed",
			}},
			ID:          toolID,
			Start:       call.Start,
			SubAgent:    sub,
			SubSessions: subs,
			Command:     cmd,
			Dir:         dir,
		})
	}
}

func codexCallTool(call *codexCall, collab map[string][]string) (name string, kind ToolKind, input, server string, sub bool, subs []string) {
	if call == nil {
		return "", ToolOther, "", "", false, nil
	}
	base := call.Name
	full := base
	if call.Namespace != "" && !strings.HasPrefix(call.Namespace, "mcp__") {
		full = call.Namespace + "__" + base
	}
	switch {
	case base == "exec_command":
		name, kind = "command", ToolExec
		if m := codexArgumentsMap(call.Arguments); m != nil {
			input = str(m["cmd"])
		}
		if input == "" {
			input = call.Arguments
		}
		return name, kind, input, "", false, nil
	case strings.HasPrefix(call.Namespace, "mcp__"):
		name = "mcp:" + base
		server = strings.TrimPrefix(call.Namespace, "mcp__")
		return name, ToolMCP, call.Arguments, server, false, nil
	}
	name = full
	input = call.Arguments
	switch {
	case base == "write_stdin":
		kind = ToolExec
	case base == "view_image":
		kind = ToolRead
	case base == "spawn_agent" || base == "wait_agent" ||
		full == "multi_agent_v1__spawn_agent" || full == "multi_agent_v1__wait_agent":
		sub = true
		subs = collab[call.ID]
		kind = ClassifyTool(full)
	default:
		kind = ClassifyTool(full)
	}
	if kind == ToolExec && call.Command == "" {
		call.Command = codexCommandFromArgs(codexArgumentsMap(call.Arguments))
	}
	return name, kind, input, server, sub, subs
}

func codexCommandFromArgs(args map[string]any) string {
	if args == nil {
		return ""
	}
	if v, ok := args["cmd"]; ok {
		return codexCommandInput(v)
	}
	if v, ok := args["command"]; ok {
		return codexCommandInput(v)
	}
	return ""
}

func callCommand(c *codexCall) string {
	if c == nil {
		return ""
	}
	return c.Command
}

func callDir(c *codexCall) string {
	if c == nil {
		return ""
	}
	return c.Dir
}

func codexArgumentsMap(s string) map[string]any {
	if s == "" {
		return nil
	}
	var m map[string]any
	if json.Unmarshal([]byte(s), &m) != nil {
		return nil
	}
	return m
}

func codexCommandInput(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		parts := make([]string, 0, len(t))
		for _, x := range t {
			if s, ok := x.(string); ok {
				parts = append(parts, s)
			}
		}
		if len(parts) == 3 && (parts[1] == "-c" || parts[1] == "-lc") {
			return parts[2]
		}
		return strings.Join(parts, " ")
	}
	return ""
}

func codexFilePaths(item map[string]any) []string {
	switch c := item["changes"].(type) {
	case map[string]any:
		out := make([]string, 0, len(c))
		for k := range c {
			out = append(out, k)
		}
		sort.Strings(out)
		return out
	case []any:
		out := make([]string, 0, len(c))
		for _, e := range c {
			switch v := e.(type) {
			case string:
				if v != "" {
					out = append(out, v)
				}
			case map[string]any:
				if p := firstNonEmpty(str(v["path"]), str(v["file"])); p != "" {
					out = append(out, p)
				}
			}
		}
		return out
	}
	return nil
}

func codexCloseOpen(st *codexState, events *[]TranscriptEvent) {
	ids := make([]string, 0, len(st.OpenCalls))
	for id := range st.OpenCalls {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, b := st.OpenCalls[ids[i]], st.OpenCalls[ids[j]]
		if a.Start.Equal(b.Start) {
			return ids[i] < ids[j]
		}
		return a.Start.Before(b.Start)
	})
	for _, id := range ids {
		call := st.OpenCalls[id]
		name, kind, input, server, sub, subs := codexCallTool(call, st.Collab)
		at := st.LastAt
		if at.IsZero() {
			at = call.Start
		}
		cmd, dir := "", ""
		if kind == ToolExec {
			cmd, dir = call.Command, call.Dir
		}
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventTool, At: at, Turn: st.Turn, Tool: &ToolEvent{
				ID: id, Name: name, Kind: kind, Input: input, Server: server, Status: "cancelled",
			}},
			ID:          id,
			Start:       call.Start,
			SubAgent:    sub,
			SubSessions: subs,
			Command:     cmd,
			Dir:         dir,
		})
	}
	st.OpenCalls = map[string]*codexCall{}
	st.Collab = map[string][]string{}
	if st.OpenTurn {
		res := &Result{Subtype: "interrupted", Usage: st.TurnUsage}
		at := st.LastAt
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventResult, At: at, Turn: st.Turn, Result: res},
			ID:    fmt.Sprintf("%s:o%d", st.Info.ID, st.Turn),
		})
		st.OpenTurn = false
		st.TurnUsage = Usage{}
	}
}

func callStart(c *codexCall) time.Time {
	if c == nil {
		return time.Time{}
	}
	return c.Start
}

func callID(c *codexCall) string {
	if c == nil {
		return ""
	}
	return c.ID
}

func firstTime(a, b time.Time) time.Time {
	if !a.IsZero() {
		return a
	}
	return b
}
