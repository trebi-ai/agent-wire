package agentwire

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

type openCodeLayout int

const (
	layoutV2 openCodeLayout = iota + 1
	layoutV1
)

type openCodePending struct {
	MessageID string `json:"messageId,omitempty"`
	Ordinal   int64  `json:"ordinal,omitempty"`
	PartID    string `json:"partId,omitempty"`
	CallID    string `json:"callId,omitempty"`
	Turn      int    `json:"turn,omitempty"`
}

type openCodeState struct {
	V         int               `json:"v"`
	Info      TranscriptInfo    `json:"info"`
	Init      bool              `json:"init,omitempty"`
	Turn      int               `json:"turn,omitempty"`
	OpenTurn  bool              `json:"openTurn,omitempty"`
	TurnUsage Usage             `json:"turnUsage,omitempty"`
	MsgID     string            `json:"msgId,omitempty"`
	Pending   []openCodePending `json:"pending,omitempty"`
	LastAt    time.Time         `json:"lastAt,omitzero"`
}

type openCodeRequirement struct {
	table string
	cols  []string
}

var openCodeV2Requirements = []openCodeRequirement{
	{"session_v2", []string{"id", "parent_id", "directory", "title", "version", "agent", "model", "time_created", "time_updated"}},
	{"session_message", []string{"id", "session_id", "type", "seq", "time_created", "time_updated", "data"}},
	{"session_part", []string{"message_id", "session_id", "ordinal", "type", "call_id", "time_created", "time_updated", "data"}},
}

var openCodeV1Requirements = []openCodeRequirement{
	{"session", []string{"id", "parent_id", "directory", "title", "version", "agent", "model", "time_updated"}},
	{"message", []string{"id", "session_id", "time_created", "time_updated", "data"}},
	{"part", []string{"id", "message_id", "time_created", "time_updated", "data"}},
}

func openCodeDBPath(home string) string {
	return filepath.Join(home, "opencode", "opencode.db")
}

// openCodeSQLDriver is the database/sql driver name used to open the OpenCode
// database. Tests swap it for a logging wrapper around modernc.org/sqlite.
var openCodeSQLDriver = "sqlite"

func openOpenCodeDB(ctx context.Context, path string) (*sql.DB, error) {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNoTranscript
		}
		return nil, err
	}
	dsn := "file:" + path + "?mode=ro&_pragma=busy_timeout(5000)&_pragma=query_only(1)"
	db, err := sql.Open(openCodeSQLDriver, dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	if err := db.PingContext(ctx); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

func openCodeSchema(ctx context.Context, db *sql.DB) (openCodeLayout, error) {
	v2, v1, err := openCodeLayouts(ctx, db)
	if err != nil {
		return 0, err
	}
	if v2 {
		return layoutV2, nil
	}
	if v1 {
		return layoutV1, nil
	}
	return 0, fmt.Errorf("%w: opencode schema not known", ErrTranscriptFormat)
}

func openCodeLayouts(ctx context.Context, db *sql.DB) (v2, v1 bool, err error) {
	rows, err := db.QueryContext(ctx, `SELECT name FROM sqlite_master WHERE type = 'table'`)
	if err != nil {
		return false, false, err
	}
	tables := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			rows.Close()
			return false, false, err
		}
		tables[name] = true
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return false, false, err
	}
	rows.Close()

	columns := map[string]map[string]bool{}
	check := func(req []openCodeRequirement) (bool, error) {
		for _, r := range req {
			if !tables[r.table] {
				continue
			}
			if columns[r.table] == nil {
				cols, err := openCodeTableColumns(ctx, db, r.table)
				if err != nil {
					return false, err
				}
				columns[r.table] = cols
			}
		}
		last := ""
		lastDone := false
		for _, r := range req {
			if !tables[r.table] {
				return false, nil
			}
			for _, col := range r.cols {
				if columns[r.table][col] {
					continue
				}
				if !lastDone {
					last = openCodeLastMigration(ctx, db, tables)
					lastDone = true
				}
				return false, fmt.Errorf("%w: opencode table %s has no column %s (last migration %s)",
					ErrTranscriptFormat, r.table, col, last)
			}
		}
		return true, nil
	}

	v2, err = check(openCodeV2Requirements)
	if err != nil {
		return false, false, err
	}
	v1, err = check(openCodeV1Requirements)
	if err != nil {
		return false, false, err
	}
	if !v2 && !v1 {
		last := openCodeLastMigration(ctx, db, tables)
		return false, false, fmt.Errorf("%w: opencode schema not known (last migration %s)", ErrTranscriptFormat, last)
	}
	return v2, v1, nil
}

func openCodeTableColumns(ctx context.Context, db *sql.DB, table string) (map[string]bool, error) {
	rows, err := db.QueryContext(ctx, fmt.Sprintf(`PRAGMA table_info("%s")`, table))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			return nil, err
		}
		out[name] = true
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

func openCodeLastMigration(ctx context.Context, db *sql.DB, tables map[string]bool) string {
	if tables["migration"] {
		for _, q := range []string{
			`SELECT id FROM migration ORDER BY rowid DESC LIMIT 1`,
			`SELECT id FROM migration ORDER BY id DESC LIMIT 1`,
		} {
			var id string
			if err := db.QueryRowContext(ctx, q).Scan(&id); err == nil && id != "" {
				return id
			}
		}
	}
	if tables["__drizzle_migrations"] {
		for _, q := range []string{
			`SELECT name FROM __drizzle_migrations ORDER BY rowid DESC LIMIT 1`,
			`SELECT name FROM __drizzle_migrations ORDER BY id DESC LIMIT 1`,
		} {
			var name string
			if err := db.QueryRowContext(ctx, q).Scan(&name); err == nil && name != "" {
				return name
			}
		}
	}
	return "unknown"
}

func findOpenCode(h Harness, home, id string) (Transcript, error) {
	path := openCodeDBPath(home)
	ctx := context.Background()
	db, err := openOpenCodeDB(ctx, path)
	if err != nil {
		return Transcript{}, err
	}
	defer db.Close()
	v2, v1, err := openCodeLayouts(ctx, db)
	if err != nil {
		return Transcript{}, err
	}
	var parent string
	var updated int64
	if v2 {
		err := db.QueryRowContext(ctx, `SELECT COALESCE(parent_id, ''), time_updated FROM session_v2 WHERE id = ?`, id).
			Scan(&parent, &updated)
		if err == nil {
			return openCodeTranscript(OpenCode2, id, path, parent, updated), nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return Transcript{}, err
		}
	}
	if v1 {
		err := db.QueryRowContext(ctx, `SELECT COALESCE(parent_id, ''), time_updated FROM session WHERE id = ?`, id).
			Scan(&parent, &updated)
		if err == nil {
			return openCodeTranscript(OpenCode, id, path, parent, updated), nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return Transcript{}, err
		}
	}
	return Transcript{}, ErrNoTranscript
}

func openCodeTranscript(h Harness, id, path, parent string, updated int64) Transcript {
	return Transcript{
		Harness: h,
		ID:      id,
		Path:    path,
		Parent:  parent,
		Size:    0,
		ModTime: time.UnixMilli(updated).UTC(),
	}
}

func listOpenCode(h Harness, home string, since time.Time) ([]Transcript, error) {
	path := openCodeDBPath(home)
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	ctx := context.Background()
	db, err := openOpenCodeDB(ctx, path)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	v2, v1, err := openCodeLayouts(ctx, db)
	if err != nil {
		return nil, err
	}
	var out []Transcript
	collect := func(h Harness, table string) error {
		rows, err := db.QueryContext(ctx,
			`SELECT id, COALESCE(parent_id, ''), time_updated FROM `+table+` WHERE time_updated >= ?`, since.UnixMilli())
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id, parent string
			var updated int64
			if err := rows.Scan(&id, &parent, &updated); err != nil {
				return err
			}
			out = append(out, openCodeTranscript(h, id, path, parent, updated))
		}
		return rows.Err()
	}
	if v2 {
		if err := collect(OpenCode2, "session_v2"); err != nil {
			return nil, err
		}
	}
	if v1 {
		if err := collect(OpenCode, "session"); err != nil {
			return nil, err
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Path != out[j].Path {
			return out[i].Path < out[j].Path
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

func readOpenCode(ctx context.Context, t Transcript, cur TranscriptCursor, o TranscriptOptions) (TranscriptRead, error) {
	db, err := openOpenCodeDB(ctx, t.Path)
	if err != nil {
		return TranscriptRead{}, err
	}
	defer db.Close()
	hasV2, hasV1, err := openCodeLayouts(ctx, db)
	if err != nil {
		return TranscriptRead{}, err
	}
	layout := layoutV2
	if t.Harness == OpenCode {
		layout = layoutV1
	}
	if layout == layoutV2 && !hasV2 {
		layout = layoutV1
	} else if layout == layoutV1 && !hasV1 {
		layout = layoutV2
	}

	st := openCodeState{V: transcriptStateVersion}
	valid := true
	if len(cur.State) > 0 {
		if err := json.Unmarshal(cur.State, &st); err != nil || st.V != transcriptStateVersion {
			valid = false
		}
	} else if cur.Row > 0 || cur.Offset > 0 {
		valid = false
	}
	reset := cur.Row < 0 || cur.Offset != 0 || !valid
	if reset {
		st = openCodeState{V: transcriptStateVersion}
		cur.Row = 0
	}
	info, err := openCodeSessionInfo(ctx, db, layout, t, st.Info)
	if err != nil {
		return TranscriptRead{}, err
	}
	st.Info = info
	read := TranscriptRead{Reset: reset, Events: []TranscriptEvent{}}
	events := &read.Events
	if !st.Init {
		at := st.Info.Started
		if at.IsZero() {
			at = t.ModTime
		}
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventInit, At: at, SessionID: st.Info.ID},
			ID:    st.Info.ID,
		})
		st.Init = true
	}
	if len(st.Pending) > 0 {
		if err := openCodeResolvePending(ctx, db, layout, &st, o.Final, events); err != nil {
			return read, err
		}
	}
	var row int64
	if layout == layoutV2 {
		row, err = openCodeReadV2(ctx, db, &st, cur.Row, o, events)
	} else {
		row, err = openCodeReadV1(ctx, db, &st, cur.Row, o, events)
	}
	if err != nil {
		return read, err
	}
	if o.Final && st.OpenTurn {
		at := st.LastAt
		if at.IsZero() {
			at = t.ModTime
		}
		res := &Result{Subtype: "interrupted", Usage: st.TurnUsage}
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventResult, At: at, Turn: st.Turn, Result: res},
			ID:    fmt.Sprintf("%s:interrupted:%d", st.Info.ID, st.Turn),
		})
		st.OpenTurn = false
		st.TurnUsage = Usage{}
	}
	read.Info = st.Info
	read.Cursor = TranscriptCursor{Row: row, State: marshalTranscriptState(st)}
	return read, nil
}

func openCodeSessionInfo(ctx context.Context, db *sql.DB, layout openCodeLayout, t Transcript, prev TranscriptInfo) (TranscriptInfo, error) {
	info := TranscriptInfo{ID: t.ID}
	var parent, dir, title, version, agent, model string
	if layout == layoutV2 {
		var created, updated int64
		err := db.QueryRowContext(ctx, `SELECT COALESCE(parent_id, ''), COALESCE(directory, ''), COALESCE(title, ''),
			COALESCE(version, ''), COALESCE(agent, ''), COALESCE(model, ''), time_created, time_updated
			FROM session_v2 WHERE id = ?`, t.ID).
			Scan(&parent, &dir, &title, &version, &agent, &model, &created, &updated)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return TranscriptInfo{}, ErrNoTranscript
			}
			return TranscriptInfo{}, err
		}
		if created > 0 {
			info.Started = time.UnixMilli(created).UTC()
		}
		_ = updated
	} else {
		var updated int64
		err := db.QueryRowContext(ctx, `SELECT COALESCE(parent_id, ''), COALESCE(directory, ''), COALESCE(title, ''),
			COALESCE(version, ''), COALESCE(agent, ''), COALESCE(model, ''), time_updated
			FROM session WHERE id = ?`, t.ID).
			Scan(&parent, &dir, &title, &version, &agent, &model, &updated)
		if err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return TranscriptInfo{}, ErrNoTranscript
			}
			return TranscriptInfo{}, err
		}
	}
	info.Parent = parent
	info.Cwd = dir
	info.Version = version
	info.AgentType = agent
	info.Model = openCodeModelText(model)
	if prev.Model != "" {
		info.Model = prev.Model
	}
	if parent != "" {
		info.Root = openCodeRoot(ctx, db, layout, parent)
		info.Task = clipRunes(title, 200)
	}
	return info, nil
}

func openCodeModelText(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var s string
	if json.Unmarshal([]byte(raw), &s) == nil {
		return s
	}
	var m map[string]any
	if json.Unmarshal([]byte(raw), &m) == nil {
		return firstNonEmpty(str(m["id"]), str(m["modelID"]), str(m["model"]))
	}
	return raw
}

func openCodeRoot(ctx context.Context, db *sql.DB, layout openCodeLayout, parent string) string {
	table := "session"
	if layout == layoutV2 {
		table = "session_v2"
	}
	cur := parent
	seen := map[string]bool{}
	for cur != "" && !seen[cur] {
		seen[cur] = true
		var next string
		err := db.QueryRowContext(ctx, `SELECT COALESCE(parent_id, '') FROM `+table+` WHERE id = ?`, cur).Scan(&next)
		if err != nil {
			return cur
		}
		if next == "" {
			return cur
		}
		cur = next
	}
	return cur
}

type openCodeMessageRow struct {
	ID   string
	Type string
	Seq  int64
	At   int64
	Upd  int64
	Data string
}

func openCodeReadV2(ctx context.Context, db *sql.DB, st *openCodeState, curRow int64, o TranscriptOptions, events *[]TranscriptEvent) (int64, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, COALESCE(type, ''), seq, time_created, time_updated, COALESCE(data, '')
		FROM session_message WHERE session_id = ? AND seq > ? ORDER BY seq`, st.Info.ID, curRow)
	if err != nil {
		return curRow, err
	}
	var msgs []openCodeMessageRow
	for rows.Next() {
		var m openCodeMessageRow
		if err := rows.Scan(&m.ID, &m.Type, &m.Seq, &m.At, &m.Upd, &m.Data); err != nil {
			rows.Close()
			return curRow, err
		}
		msgs = append(msgs, m)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return curRow, err
	}
	rows.Close()

	lastRow := curRow
	for _, m := range msgs {
		var data map[string]any
		if json.Unmarshal([]byte(m.Data), &data) != nil || data == nil {
			data = map[string]any{}
		}
		if m.Type == "assistant" && !o.Final {
			if tm, _ := data["time"].(map[string]any); tm == nil || num(tm["completed"]) <= 0 {
				break
			}
		}
		if err := openCodeV2Message(ctx, db, st, m, data, o, events); err != nil {
			return lastRow, err
		}
		lastRow = m.Seq
	}
	return lastRow, nil
}

func openCodeV2Message(ctx context.Context, db *sql.DB, st *openCodeState, m openCodeMessageRow, data map[string]any, o TranscriptOptions, events *[]TranscriptEvent) error {
	created := time.Time{}
	completed := time.Time{}
	if tm, _ := data["time"].(map[string]any); tm != nil {
		created = transcriptTimeMS(tm["created"])
		completed = transcriptTimeMS(tm["completed"])
	}
	if created.IsZero() && m.At > 0 {
		created = time.UnixMilli(m.At).UTC()
	}
	at := completed
	if at.IsZero() {
		if m.Upd > 0 {
			at = time.UnixMilli(m.Upd).UTC()
		} else {
			at = created
		}
	}
	openCodeMarkAt(st, at)

	switch m.Type {
	case "user":
		text := firstNonEmpty(str(data["text"]), flattenTranscriptText(data["content"]))
		if st.OpenTurn {
			res := &Result{Subtype: "interrupted", Usage: st.TurnUsage}
			*events = append(*events, TranscriptEvent{
				Event: Event{Type: EventResult, At: at, Turn: st.Turn, Result: res},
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
			Event: Event{Type: EventUser, At: at, Turn: st.Turn, Text: evText},
			ID:    m.ID,
		})
	case "assistant":
		u := openCodeV2Usage(data)
		if u.Model == "" {
			u.Model = st.Info.Model
		}
		if u.Model != "" {
			st.Info.Model = u.Model
		}
		u.MessageID = m.ID
		usageAt := completed
		if usageAt.IsZero() {
			usageAt = at
		}
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventUsage, At: usageAt, Turn: st.Turn, Usage: &u},
			ID:    u.MessageID,
			Start: created,
		})
		if st.OpenTurn {
			addTranscriptUsage(&st.TurnUsage, u)
		}
		parts, err := openCodeV2Parts(ctx, db, st.Info.ID, m.ID)
		if err != nil {
			return err
		}
		for _, p := range parts {
			var pdata map[string]any
			if json.Unmarshal([]byte(p.Data), &pdata) != nil || pdata == nil {
				pdata = map[string]any{}
			}
			typ := firstNonEmpty(p.Type, str(pdata["type"]))
			switch typ {
			case "text":
				evText := ""
				if o.Text {
					evText = str(pdata["text"])
				}
				*events = append(*events, TranscriptEvent{
					Event: Event{Type: EventAssistant, At: usageAt, Turn: st.Turn, Text: evText},
					ID:    fmt.Sprintf("%s:%d", m.ID, p.Ordinal),
				})
			case "tool":
				ev, held, ok := openCodeV2ToolEvent(p, pdata, m, usageAt, st.Turn)
				if !ok {
					continue
				}
				if held && !o.Final {
					if !openCodeHasPending(st.Pending, openCodePending{MessageID: m.ID, Ordinal: p.Ordinal}) {
						st.Pending = append(st.Pending, openCodePending{
							MessageID: m.ID,
							Ordinal:   p.Ordinal,
							CallID:    p.CallID,
							Turn:      st.Turn,
						})
					}
					continue
				}
				if held && o.Final {
					ev.Tool.Status = "cancelled"
				}
				openCodeMarkAt(st, ev.At)
				*events = append(*events, ev)
			}
		}
		if finish := str(data["finish"]); finish != "tool-calls" {
			res := &Result{Subtype: "success", Usage: st.TurnUsage}
			*events = append(*events, TranscriptEvent{
				Event: Event{Type: EventResult, At: usageAt, Turn: st.Turn, Result: res},
				ID:    m.ID + ":result",
			})
			st.OpenTurn = false
			st.TurnUsage = Usage{}
		}
	}
	return nil
}

type openCodePartRow struct {
	MessageID string
	Ordinal   int64
	ID        string
	Type      string
	CallID    string
	At        int64
	Upd       int64
	Data      string
}

func openCodeV2Parts(ctx context.Context, db *sql.DB, sessionID, messageID string) ([]openCodePartRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT message_id, ordinal, type, COALESCE(call_id, ''), time_created, time_updated, COALESCE(data, '')
		FROM session_part WHERE session_id = ? AND message_id = ? ORDER BY ordinal`, sessionID, messageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []openCodePartRow
	for rows.Next() {
		var p openCodePartRow
		if err := rows.Scan(&p.MessageID, &p.Ordinal, &p.Type, &p.CallID, &p.At, &p.Upd, &p.Data); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func openCodeV2ToolEvent(p openCodePartRow, data map[string]any, m openCodeMessageRow, msgAt time.Time, turn int) (TranscriptEvent, bool, bool) {
	state, _ := data["state"].(map[string]any)
	if state == nil {
		state = map[string]any{}
	}
	statusRaw := str(state["status"])
	status := "completed"
	held := false
	switch statusRaw {
	case "completed":
		status = "completed"
	case "error":
		status = "failed"
	case "pending", "running", "":
		held = true
		status = "cancelled"
	default:
		status = "completed"
	}
	name := str(data["name"])
	input := jsonText(state["input"])
	kind := classifyToolName(name)
	id := firstNonEmpty(p.CallID, str(data["id"]), fmt.Sprintf("%s:%d", m.ID, p.Ordinal))
	var start, at time.Time
	if tm, _ := data["time"].(map[string]any); tm != nil {
		start = transcriptTimeMS(tm["created"])
		if start.IsZero() {
			start = transcriptTimeMS(tm["ran"])
		}
		at = transcriptTimeMS(tm["completed"])
	}
	if start.IsZero() && p.At > 0 {
		start = time.UnixMilli(p.At).UTC()
	}
	if at.IsZero() {
		if p.Upd > 0 {
			at = time.UnixMilli(p.Upd).UTC()
		} else if !msgAt.IsZero() {
			at = msgAt
		} else {
			at = start
		}
	}
	var exit *int
	if meta, _ := state["metadata"].(map[string]any); meta != nil {
		if v, ok := meta["exit"]; ok && v != nil {
			exit = codexExitCode(v)
		}
	}
	var subs []string
	if name == "subagent" {
		if meta, _ := state["metadata"].(map[string]any); meta != nil {
			if sid := str(meta["sessionID"]); sid != "" {
				subs = []string{sid}
			}
		}
	}
	cmd := ""
	if kind == ToolExec {
		if in, _ := state["input"].(map[string]any); in != nil {
			cmd = firstNonEmpty(str(in["command"]), str(in["cmd"]))
		}
	}
	ev := TranscriptEvent{
		Event: Event{Type: EventTool, At: at, Turn: turn, Tool: toolFacts(&ToolEvent{
			ID: id, Name: name, Kind: kind, Input: input, Status: status,
			Paths: toolPaths(kind, input), ExitCode: exit, Command: cmd,
		}, nil)},
		ID:          id,
		Start:       start,
		SubAgent:    name == "subagent",
		SubSessions: subs,
	}
	return ev, held, true
}

func openCodeV2Usage(data map[string]any) Usage {
	var u Usage
	tokens, _ := data["tokens"].(map[string]any)
	cache, _ := tokens["cache"].(map[string]any)
	u.Input = int64(num(tokens["input"]))
	u.Output = int64(num(tokens["output"]) + num(tokens["reasoning"]))
	u.CacheRead = int64(num(cache["read"]) + num(tokens["cache_read"]))
	u.CacheCreation = int64(num(cache["write"]))
	u.Reasoning = int64(num(tokens["reasoning"]))
	u.CostUSD = num(data["cost"])
	if model, _ := data["model"].(map[string]any); model != nil {
		u.Model = str(model["id"])
	}
	return u
}

func openCodeReadV1(ctx context.Context, db *sql.DB, st *openCodeState, curRow int64, o TranscriptOptions, events *[]TranscriptEvent) (int64, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, time_created, time_updated, COALESCE(data, '')
		FROM message WHERE session_id = ? AND (time_created > ? OR (time_created = ? AND id > ?))
		ORDER BY time_created, id`, st.Info.ID, curRow, curRow, st.MsgID)
	if err != nil {
		return curRow, err
	}
	var msgs []openCodeMessageRow
	for rows.Next() {
		var m openCodeMessageRow
		if err := rows.Scan(&m.ID, &m.At, &m.Upd, &m.Data); err != nil {
			rows.Close()
			return curRow, err
		}
		msgs = append(msgs, m)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return curRow, err
	}
	rows.Close()

	lastRow := curRow
	for _, m := range msgs {
		var data map[string]any
		if json.Unmarshal([]byte(m.Data), &data) != nil || data == nil {
			data = map[string]any{}
		}
		role := str(data["role"])
		if role == "assistant" && !o.Final {
			if tm, _ := data["time"].(map[string]any); tm == nil || num(tm["completed"]) <= 0 {
				break
			}
		}
		if err := openCodeV1Message(ctx, db, st, m, data, role, o, events); err != nil {
			return lastRow, err
		}
		lastRow = m.At
		st.MsgID = m.ID
	}
	return lastRow, nil
}

func openCodeV1Message(ctx context.Context, db *sql.DB, st *openCodeState, m openCodeMessageRow, data map[string]any, role string, o TranscriptOptions, events *[]TranscriptEvent) error {
	created := time.Time{}
	completed := time.Time{}
	if tm, _ := data["time"].(map[string]any); tm != nil {
		created = transcriptTimeMS(tm["created"])
		completed = transcriptTimeMS(tm["completed"])
	}
	if created.IsZero() && m.At > 0 {
		created = time.UnixMilli(m.At).UTC()
	}
	at := completed
	if at.IsZero() {
		if m.Upd > 0 {
			at = time.UnixMilli(m.Upd).UTC()
		} else {
			at = created
		}
	}
	openCodeMarkAt(st, at)

	parts, err := openCodeV1Parts(ctx, db, m.ID)
	if err != nil {
		return err
	}
	switch role {
	case "user":
		var texts []string
		for _, p := range parts {
			var pdata map[string]any
			if json.Unmarshal([]byte(p.Data), &pdata) != nil || pdata == nil {
				continue
			}
			if str(pdata["type"]) == "text" {
				if s := str(pdata["text"]); s != "" {
					texts = append(texts, s)
				}
			}
		}
		text := firstNonEmpty(strings.Join(texts, "\n"), str(data["text"]), flattenTranscriptText(data["content"]))
		if st.OpenTurn {
			res := &Result{Subtype: "interrupted", Usage: st.TurnUsage}
			*events = append(*events, TranscriptEvent{
				Event: Event{Type: EventResult, At: at, Turn: st.Turn, Result: res},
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
			Event: Event{Type: EventUser, At: at, Turn: st.Turn, Text: evText},
			ID:    m.ID,
		})
		return nil
	case "assistant":
		u := openCodeV1Usage(data)
		if model := str(data["modelID"]); model != "" {
			u.Model = model
		} else if model, _ := data["model"].(map[string]any); model != nil {
			u.Model = firstNonEmpty(str(model["modelID"]), str(model["id"]))
		}
		if u.Model == "" {
			u.Model = st.Info.Model
		}
		if u.Model != "" {
			st.Info.Model = u.Model
		}
		u.MessageID = m.ID
		usageAt := completed
		if usageAt.IsZero() {
			usageAt = at
		}
		*events = append(*events, TranscriptEvent{
			Event: Event{Type: EventUsage, At: usageAt, Turn: st.Turn, Usage: &u},
			ID:    u.MessageID,
			Start: created,
		})
		if st.OpenTurn {
			addTranscriptUsage(&st.TurnUsage, u)
		}
		for _, p := range parts {
			var pdata map[string]any
			if json.Unmarshal([]byte(p.Data), &pdata) != nil || pdata == nil {
				pdata = map[string]any{}
			}
			switch str(pdata["type"]) {
			case "text":
				evText := ""
				if o.Text {
					evText = str(pdata["text"])
				}
				*events = append(*events, TranscriptEvent{
					Event: Event{Type: EventAssistant, At: usageAt, Turn: st.Turn, Text: evText},
					ID:    p.ID,
				})
			case "tool":
				ev, held, ok := openCodeV1ToolEvent(p, pdata, at, st.Turn)
				if !ok {
					continue
				}
				if held && !o.Final {
					if !openCodeHasPending(st.Pending, openCodePending{MessageID: m.ID, PartID: p.ID}) {
						st.Pending = append(st.Pending, openCodePending{
							MessageID: m.ID,
							PartID:    p.ID,
							CallID:    p.CallID,
							Turn:      st.Turn,
						})
					}
					continue
				}
				if held && o.Final {
					ev.Tool.Status = "cancelled"
				}
				openCodeMarkAt(st, ev.At)
				*events = append(*events, ev)
			}
		}
		if finish := str(data["finish"]); finish != "tool-calls" {
			res := &Result{Subtype: "success", Usage: st.TurnUsage}
			*events = append(*events, TranscriptEvent{
				Event: Event{Type: EventResult, At: usageAt, Turn: st.Turn, Result: res},
				ID:    m.ID + ":result",
			})
			st.OpenTurn = false
			st.TurnUsage = Usage{}
		}
	}
	return nil
}

func openCodeV1Parts(ctx context.Context, db *sql.DB, messageID string) ([]openCodePartRow, error) {
	rows, err := db.QueryContext(ctx, `SELECT id, time_created, time_updated, COALESCE(data, '')
		FROM part WHERE message_id = ? ORDER BY id`, messageID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []openCodePartRow
	for rows.Next() {
		var p openCodePartRow
		if err := rows.Scan(&p.ID, &p.At, &p.Upd, &p.Data); err != nil {
			return nil, err
		}
		p.MessageID = messageID
		out = append(out, p)
	}
	return out, rows.Err()
}

func openCodeV1ToolEvent(p openCodePartRow, data map[string]any, msgAt time.Time, turn int) (TranscriptEvent, bool, bool) {
	state, _ := data["state"].(map[string]any)
	if state == nil {
		state = map[string]any{}
	}
	statusRaw := str(state["status"])
	status := "completed"
	held := false
	switch statusRaw {
	case "completed":
		status = "completed"
	case "error":
		status = "failed"
	case "pending", "running", "":
		held = true
		status = "cancelled"
	default:
		status = "completed"
	}
	name := str(data["tool"])
	input := jsonText(state["input"])
	kind := classifyToolName(name)
	id := firstNonEmpty(str(data["callID"]), p.ID)
	var start, at time.Time
	if tm, _ := state["time"].(map[string]any); tm != nil {
		start = transcriptTimeMS(tm["start"])
		at = transcriptTimeMS(tm["end"])
	}
	if start.IsZero() && p.At > 0 {
		start = time.UnixMilli(p.At).UTC()
	}
	if at.IsZero() {
		if p.Upd > 0 {
			at = time.UnixMilli(p.Upd).UTC()
		} else if !msgAt.IsZero() {
			at = msgAt
		} else {
			at = start
		}
	}
	cmd := ""
	if kind == ToolExec {
		if in, _ := state["input"].(map[string]any); in != nil {
			cmd = firstNonEmpty(str(in["command"]), str(in["cmd"]))
		}
	}
	ev := TranscriptEvent{
		Event: Event{Type: EventTool, At: at, Turn: turn, Tool: toolFacts(&ToolEvent{
			ID: id, Name: name, Kind: kind, Input: input, Status: status,
			Paths: toolPaths(kind, input), Command: cmd,
		}, nil)},
		ID:       id,
		Start:    start,
		SubAgent: name == "task",
	}
	return ev, held, true
}

func openCodeV1Usage(data map[string]any) Usage {
	var u Usage
	tokens, _ := data["tokens"].(map[string]any)
	cache, _ := tokens["cache"].(map[string]any)
	u.Input = int64(num(tokens["input"]))
	u.Output = int64(num(tokens["output"]) + num(tokens["reasoning"]))
	u.CacheRead = int64(num(cache["read"]) + num(tokens["cache"]) + num(tokens["cache_read"]))
	u.CacheCreation = int64(num(cache["write"]))
	u.Reasoning = int64(num(tokens["reasoning"]))
	u.CostUSD = num(data["cost"])
	u.Model = str(data["modelID"])
	return u
}

func openCodeHasPending(list []openCodePending, want openCodePending) bool {
	for _, p := range list {
		if want.PartID != "" && p.PartID == want.PartID && p.MessageID == want.MessageID {
			return true
		}
		if want.PartID == "" && p.MessageID == want.MessageID && p.Ordinal == want.Ordinal {
			return true
		}
	}
	return false
}

func openCodeResolvePending(ctx context.Context, db *sql.DB, layout openCodeLayout, st *openCodeState, final bool, events *[]TranscriptEvent) error {
	var kept []openCodePending
	for _, p := range st.Pending {
		ev, hasEvent, held, err := openCodePendingEvent(ctx, db, layout, st.Info.ID, p, final)
		if err != nil {
			return err
		}
		if hasEvent {
			openCodeMarkAt(st, ev.At)
			*events = append(*events, ev)
		}
		if held {
			kept = append(kept, p)
		}
	}
	st.Pending = kept
	if final && len(st.Pending) > 0 {
		st.Pending = nil
	}
	return nil
}

func openCodePendingEvent(ctx context.Context, db *sql.DB, layout openCodeLayout, sessionID string, p openCodePending, final bool) (TranscriptEvent, bool, bool, error) {
	if layout == layoutV2 {
		var part openCodePartRow
		err := db.QueryRowContext(ctx, `SELECT message_id, ordinal, COALESCE(call_id, ''), time_created, time_updated, COALESCE(data, '')
			FROM session_part WHERE session_id = ? AND message_id = ? AND ordinal = ?`,
			sessionID, p.MessageID, p.Ordinal).
			Scan(&part.MessageID, &part.Ordinal, &part.CallID, &part.At, &part.Upd, &part.Data)
		if errors.Is(err, sql.ErrNoRows) {
			return TranscriptEvent{}, false, false, nil
		}
		if err != nil {
			return TranscriptEvent{}, false, false, err
		}
		if part.CallID == "" {
			part.CallID = p.CallID
		}
		var data map[string]any
		if json.Unmarshal([]byte(part.Data), &data) != nil || data == nil {
			data = map[string]any{}
		}
		ev, held, ok := openCodeV2ToolEvent(part, data, openCodeMessageRow{ID: p.MessageID}, time.Time{}, p.Turn)
		if !ok {
			return TranscriptEvent{}, false, false, nil
		}
		if held {
			if !final {
				return TranscriptEvent{}, false, true, nil
			}
			ev.Tool.Status = "cancelled"
		}
		return ev, true, false, nil
	}
	var part openCodePartRow
	err := db.QueryRowContext(ctx, `SELECT id, time_created, time_updated, COALESCE(data, '')
		FROM part WHERE id = ? AND message_id = ?`, p.PartID, p.MessageID).
		Scan(&part.ID, &part.At, &part.Upd, &part.Data)
	if errors.Is(err, sql.ErrNoRows) {
		return TranscriptEvent{}, false, false, nil
	}
	if err != nil {
		return TranscriptEvent{}, false, false, err
	}
	part.MessageID = p.MessageID
	var data map[string]any
	if json.Unmarshal([]byte(part.Data), &data) != nil || data == nil {
		data = map[string]any{}
	}
	ev, held, ok := openCodeV1ToolEvent(part, data, time.Time{}, p.Turn)
	if !ok {
		return TranscriptEvent{}, false, false, nil
	}
	if held {
		if !final {
			return TranscriptEvent{}, false, true, nil
		}
		ev.Tool.Status = "cancelled"
	}
	return ev, true, false, nil
}

func openCodeMarkAt(st *openCodeState, at time.Time) {
	if at.IsZero() {
		return
	}
	if st.LastAt.IsZero() || at.After(st.LastAt) {
		st.LastAt = at
	}
}
