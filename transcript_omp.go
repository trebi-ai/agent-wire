package agentwire

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

type ompCall struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Arguments string    `json:"arguments,omitempty"`
	Start     time.Time `json:"start,omitzero"`
}

type ompState struct {
	V         int                  `json:"v"`
	Info      TranscriptInfo       `json:"info"`
	SawHeader bool                 `json:"sawHeader,omitempty"`
	Turn      int                  `json:"turn,omitempty"`
	OpenTurn  bool                 `json:"openTurn,omitempty"`
	TurnUsage Usage                `json:"turnUsage,omitempty"`
	OpenCalls map[string]*ompCall  `json:"openCalls,omitempty"`
	Starts    map[string]time.Time `json:"starts,omitempty"`
	LastAt    time.Time            `json:"lastAt,omitzero"`
}

type ompPath struct {
	id, parent, agent string
}

func ompStemID(stem string) (string, bool) {
	if len(stem) < 3 || stem[0] < '0' || stem[0] > '9' {
		return "", false
	}
	i := strings.LastIndexByte(stem, '_')
	if i <= 0 || i == len(stem)-1 {
		return "", false
	}
	return stem[i+1:], true
}

func ompPathInfo(path string) ompPath {
	base := filepath.Base(path)
	stem := strings.TrimSuffix(base, filepath.Ext(base))
	if id, ok := ompStemID(stem); ok {
		return ompPath{id: id}
	}
	dirStem := filepath.Base(filepath.Dir(path))
	if parent, ok := ompStemID(dirStem); ok {
		return ompPath{parent: parent, agent: stem}
	}
	return ompPath{}
}

func ompParentIDFromPath(path string) string {
	if path == "" {
		return ""
	}
	stem := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))
	if id, ok := ompStemID(stem); ok {
		return id
	}
	return ""
}

func ompFileStem(path string) string {
	base := filepath.Base(path)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func findOMP(home, id string) (Transcript, error) {
	var paths []string
	if m, _ := filepath.Glob(filepath.Join(home, "sessions", "*", "*_"+id+".jsonl")); len(m) > 0 {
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
		info := ompPathInfo(p)
		return Transcript{Harness: OMP, ID: id, Path: p, Parent: info.parent, Size: fi.Size(), ModTime: fi.ModTime()}, nil
	}
	subs, _ := filepath.Glob(filepath.Join(home, "sessions", "*", "*", "*.jsonl"))
	sort.Strings(subs)
	for _, p := range subs {
		if filepath.Base(p) == "changes.jsonl" {
			continue
		}
		sid, ok, err := ompSessionRecordID(p)
		if err != nil {
			return Transcript{}, err
		}
		if !ok || sid != id {
			continue
		}
		fi, err := os.Stat(p)
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return Transcript{}, err
		}
		info := ompPathInfo(p)
		return Transcript{Harness: OMP, ID: id, Path: p, Parent: info.parent, Size: fi.Size(), ModTime: fi.ModTime()}, nil
	}
	return Transcript{}, ErrNoTranscript
}

func ompSessionRecordID(path string) (string, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, err
	}
	defer f.Close()
	r := bufio.NewReaderSize(f, 64<<10)
	for range 2 {
		b, err := r.ReadBytes('\n')
		if len(b) > 0 {
			var m map[string]any
			if json.Unmarshal(bytes.TrimRight(b, "\r\n"), &m) == nil && m != nil && str(m["type"]) == "session" {
				return str(m["id"]), true, nil
			}
		}
		if err != nil {
			break
		}
	}
	return "", false, nil
}

func listOMP(home string, since time.Time) ([]Transcript, error) {
	root := filepath.Join(home, "sessions")
	var out []Transcript
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		parts := strings.Split(rel, string(filepath.Separator))
		var t Transcript
		switch len(parts) {
		case 2:
			stem := strings.TrimSuffix(d.Name(), ".jsonl")
			id, ok := ompStemID(stem)
			if !ok {
				return nil
			}
			t = Transcript{Harness: OMP, ID: id, Path: path}
		case 3:
			if d.Name() == "changes.jsonl" {
				return nil
			}
			parent, ok := ompStemID(parts[1])
			if !ok {
				return nil
			}
			t = Transcript{Harness: OMP, Path: path, Parent: parent}
		default:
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
		t.Size, t.ModTime = fi.Size(), fi.ModTime()
		out = append(out, t)
		return nil
	})
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return out, nil
		}
		return nil, err
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, nil
}

func readOMP(ctx context.Context, t Transcript, cur TranscriptCursor, o TranscriptOptions) (TranscriptRead, error) {
	f, err := os.Open(t.Path)
	if err != nil {
		return TranscriptRead{}, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return TranscriptRead{}, err
	}
	st := ompState{V: transcriptStateVersion}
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
		st = ompState{V: transcriptStateVersion}
	} else if offset == 0 {
		st = ompState{V: transcriptStateVersion}
	}
	if st.OpenCalls == nil {
		st.OpenCalls = map[string]*ompCall{}
	}
	if st.Starts == nil {
		st.Starts = map[string]time.Time{}
	}
	read := TranscriptRead{Reset: reset, Events: []TranscriptEvent{}}
	events := &read.Events
	newOffset, err := readTranscriptLines(ctx, f, offset, o.Final, func(pos int64, line []byte) error {
		var m map[string]any
		if json.Unmarshal(line, &m) != nil || m == nil {
			return nil
		}
		typ := str(m["type"])
		if typ == "title" {
			return nil
		}
		if !st.SawHeader && typ != "session" {
			return transcriptHeaderError("first line is not a session record")
		}
		lineAt := parseTranscriptTime(str(m["timestamp"]))
		if lineAt.IsZero() {
			lineAt = st.LastAt
		}
		if !lineAt.IsZero() {
			st.LastAt = lineAt
		}
		if rt, _ := m["runtime"].(map[string]any); rt != nil {
			if v := str(rt["version"]); v != "" {
				st.Info.Version = v
			}
		}
		evID := fmt.Sprintf("b%d", pos)
		if id := str(m["id"]); id != "" {
			evID = id
		}
		switch typ {
		case "session":
			if st.SawHeader {
				return nil
			}
			st.SawHeader = true
			info := &st.Info
			info.ID = str(m["id"])
			info.Cwd = str(m["cwd"])
			if started := parseTranscriptTime(str(m["timestamp"])); !started.IsZero() {
				info.Started = started
			} else if !lineAt.IsZero() {
				info.Started = lineAt
			}
			if info.Version == "" {
				info.Version = str(m["version"])
			}
			parent := ompParentIDFromPath(str(m["parentSession"]))
			if parent == "" {
				parent = t.Parent
			}
			info.Parent = parent
			if parent != "" {
				info.Root = parent
			}
			if pathInfo := ompPathInfo(t.Path); pathInfo.agent != "" && info.Agent == "" {
				info.Agent = pathInfo.agent
			}
			id := info.ID
			if id == "" {
				id = evID
			}
			*events = append(*events, TranscriptEvent{
				Event: Event{Type: EventInit, At: lineAt, SessionID: info.ID},
				ID:    id,
			})
		case "session_init":
			if v := str(m["agent"]); v != "" {
				st.Info.AgentType = v
			}
			if task := str(m["task"]); task != "" {
				st.Info.Task = clipRunes(task, 200)
			}
			if model := str(m["resolvedModel"]); model != "" {
				st.Info.Model = model
			}
			if st.Info.Agent == "" {
				st.Info.Agent = ompFileStem(t.Path)
			}
		case "model_change":
			if model := str(m["model"]); model != "" && st.Info.Model == "" {
				st.Info.Model = model
			}
		case "message":
			ompMessage(&st, m, lineAt, evID, o, events)
		case "model_usage":
			ompModelUsage(&st, m, lineAt, evID, events)
		case "custom":
			if str(m["customType"]) == "tool_execution_start" {
				if data, _ := m["data"].(map[string]any); data != nil {
					callID := str(data["toolCallId"])
					if started := parseTranscriptTime(str(data["startedAt"])); !started.IsZero() {
						if call := st.OpenCalls[callID]; call != nil {
							call.Start = started
						} else {
							st.Starts[callID] = started
						}
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return read, err
	}
	if o.Final {
		ompCloseOpen(&st, events)
	}
	read.Info = st.Info
	read.Cursor = TranscriptCursor{Offset: newOffset, State: marshalTranscriptState(st)}
	return read, nil
}

func ompUsageFromMap(um map[string]any) Usage {
	var u Usage
	if um == nil {
		return u
	}
	u.Input = int64(num(um["input"]))
	u.Output = int64(num(um["output"]))
	u.CacheRead = int64(num(um["cacheRead"]))
	u.CacheCreation = int64(num(um["cacheWrite"]))
	u.Reasoning = int64(num(um["reasoningTokens"]))
	if cost, _ := um["cost"].(map[string]any); cost != nil {
		u.CostUSD = num(cost["total"])
	} else {
		u.CostUSD = num(um["cost"])
	}
	return u
}

func ompMessage(st *ompState, m map[string]any, lineAt time.Time, evID string, o TranscriptOptions, events *[]TranscriptEvent) {
	msg, _ := m["message"].(map[string]any)
	if msg == nil {
		return
	}
	entryID := str(m["id"])
	if entryID == "" {
		entryID = evID
	}
	switch str(msg["role"]) {
	case "user":
		text := firstNonEmpty(str(msg["text"]), flattenTranscriptText(msg["content"]))
		if st.Info.Parent != "" && st.Info.Task == "" && text != "" {
			st.Info.Task = clipRunes(text, 200)
		}
		if st.OpenTurn {
			res := &Result{Subtype: "interrupted", Usage: st.TurnUsage}
			*events = append(*events, TranscriptEvent{
				Event: Event{Type: EventResult, At: lineAt, Turn: st.Turn, Result: res},
				ID:    fmt.Sprintf("%s:interrupted:%d", st.Info.ID, st.Turn),
			})
			st.TurnUsage = Usage{}
		}
		st.Turn++
		st.OpenTurn = true
		evText := ""
		if o.Text {
			evText = text
		}
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventUser, At: lineAt, Turn: st.Turn, Text: evText},
			ID:    entryID,
		})
	case "assistant":
		msgModel := str(msg["model"])
		if msgModel != "" && st.Info.Model == "" {
			st.Info.Model = msgModel
		}
		start := transcriptTimeMS(msg["timestamp"])
		at := transcriptTimeMS(msg["completedAt"])
		if at.IsZero() {
			at = lineAt
		}
		messageID := str(msg["responseId"])
		if messageID == "" {
			messageID = st.Info.ID + ":" + entryID
		}
		um, _ := msg["usage"].(map[string]any)
		u := ompUsageFromMap(um)
		u.Model = msgModel
		u.MessageID = messageID
		if st.OpenTurn {
			addTranscriptUsage(&st.TurnUsage, u)
		}
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventUsage, At: at, Turn: st.Turn, Usage: &u},
			ID:    messageID,
			Start: start,
		})
		textIndex := 0
		if blocks, _ := msg["content"].([]any); blocks != nil {
			for _, raw := range blocks {
				b, _ := raw.(map[string]any)
				if b == nil {
					continue
				}
				switch str(b["type"]) {
				case "text":
					text := str(b["text"])
					evText := ""
					if o.Text {
						evText = text
					}
					id := entryID
					if textIndex > 0 {
						id = fmt.Sprintf("%s:%d", entryID, textIndex)
					}
					textIndex++
					*events = append(*events, TranscriptEvent{
						Event: Event{Type: EventAssistant, At: at, Turn: st.Turn, Text: evText},
						ID:    id,
					})
				case "toolCall":
					callID := str(b["id"])
					if callID == "" {
						callID = fmt.Sprintf("%s:%d", entryID, len(st.OpenCalls))
					}
					name := str(b["name"])
					args := jsonText(b["arguments"])
					callStart := at
					if callStart.IsZero() {
						callStart = lineAt
					}
					if pending, ok := st.Starts[callID]; ok {
						callStart = pending
						delete(st.Starts, callID)
					}
					if st.OpenCalls == nil {
						st.OpenCalls = map[string]*ompCall{}
					}
					st.OpenCalls[callID] = &ompCall{ID: callID, Name: name, Arguments: args, Start: callStart}
				}
			}
		}
		if str(msg["stopReason"]) != "toolUse" {
			res := &Result{Subtype: "success", Usage: st.TurnUsage}
			*events = append(*events, TranscriptEvent{
				Event: Event{Type: EventResult, At: at, Turn: st.Turn, Result: res},
				ID:    entryID + ":result",
			})
			st.OpenTurn = false
			st.TurnUsage = Usage{}
		}
	case "toolResult":
		callID := str(msg["toolCallId"])
		call := st.OpenCalls[callID]
		if call == nil {
			return
		}
		delete(st.OpenCalls, callID)
		if started, ok := st.Starts[callID]; ok {
			call.Start = started
			delete(st.Starts, callID)
		}
		name := call.Name
		if name == "" {
			name = str(msg["toolName"])
		}
		status := "completed"
		if isErr, _ := msg["isError"].(bool); isErr {
			status = "failed"
		}
		kind := ClassifyTool(name)
		at := transcriptTimeMS(msg["timestamp"])
		if at.IsZero() {
			at = lineAt
		}
		cmd := ""
		if kind == ToolExec {
			cmd = ompExecCommand(call.Arguments)
		}
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventTool, At: at, Turn: st.Turn, Tool: toolFacts(&ToolEvent{
				ID: callID, Name: name, Kind: kind, Input: call.Arguments, Status: status,
				Paths: toolPaths(kind, call.Arguments), Command: cmd,
			}, nil)},
			ID:       callID,
			Start:    call.Start,
			SubAgent: name == "task",
		})
	}
}

func ompModelUsage(st *ompState, m map[string]any, lineAt time.Time, evID string, events *[]TranscriptEvent) {
	entryID := str(m["id"])
	if entryID == "" {
		entryID = evID
	}
	um, _ := m["usage"].(map[string]any)
	u := ompUsageFromMap(um)
	u.Model = str(m["model"])
	u.MessageID = st.Info.ID + ":" + entryID
	*events = append(*events, TranscriptEvent{
		Event: Event{Type: EventUsage, At: lineAt, Usage: &u},
		ID:    u.MessageID,
		Aside: true,
	})
}

func ompExecCommand(arguments string) string {
	var m map[string]any
	if json.Unmarshal([]byte(arguments), &m) != nil {
		return ""
	}
	if s := str(m["command"]); s != "" {
		return s
	}
	return str(m["cmd"])
}

func ompCloseOpen(st *ompState, events *[]TranscriptEvent) {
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
		at := st.LastAt
		if at.IsZero() {
			at = call.Start
		}
		kind := ClassifyTool(call.Name)
		cmd := ""
		if kind == ToolExec {
			cmd = ompExecCommand(call.Arguments)
		}
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventTool, At: at, Turn: st.Turn, Tool: toolFacts(&ToolEvent{
				ID: id, Name: call.Name, Kind: kind, Input: call.Arguments, Status: "cancelled",
				Paths: toolPaths(kind, call.Arguments), Command: cmd,
			}, nil)},
			ID:       id,
			Start:    call.Start,
			SubAgent: call.Name == "task",
		})
	}
	st.OpenCalls = map[string]*ompCall{}
	st.Starts = map[string]time.Time{}
	if st.OpenTurn {
		res := &Result{Subtype: "interrupted", Usage: st.TurnUsage}
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventResult, At: st.LastAt, Turn: st.Turn, Result: res},
			ID:    fmt.Sprintf("%s:interrupted:%d", st.Info.ID, st.Turn),
		})
		st.OpenTurn = false
		st.TurnUsage = Usage{}
	}
}
