package agentwire

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// ErrNoTranscript reports that a vendor session has no stored transcript.
var ErrNoTranscript = errors.New("agentwire: no transcript for the session")

// ErrTranscriptFormat reports that a stored transcript has a format the library does not know.
var ErrTranscriptFormat = errors.New("agentwire: transcript format not known")

// Transcript names one stored vendor session file.
type Transcript struct {
	Harness Harness
	ID      string
	Path    string
	// Parent is the vendor id of the parent session when the path tells it.
	Parent  string
	Size    int64
	ModTime time.Time
}

// TranscriptCursor is the caller's place in a transcript. Store it as JSON and give it back unchanged.
type TranscriptCursor struct {
	Offset int64           `json:"offset,omitempty"`
	Row    int64           `json:"row,omitempty"`
	State  json.RawMessage `json:"state,omitempty"`
}

// TranscriptOptions controls a read.
type TranscriptOptions struct {
	// Final marks that the session is over or quiet: an open tool call or turn ends at the last record,
	// and a last line with no newline is used.
	Final bool
	// Text makes EventUser and EventAssistant carry their text.
	Text bool
	// Only keeps EventTool events of these kinds and leaves out all other
	// events except Info. A cursor of a read with Only is valid only for a
	// read with the same Only values.
	Only []ToolKind
}

// TranscriptInfo describes the stored session. A caller can store it as JSON.
type TranscriptInfo struct {
	ID        string    `json:"id"`
	Parent    string    `json:"parent,omitempty"`
	Root      string    `json:"root,omitempty"`
	Agent     string    `json:"agent,omitempty"`
	AgentType string    `json:"agentType,omitempty"`
	Task      string    `json:"task,omitempty"`
	Cwd       string    `json:"cwd,omitempty"`
	Branch    string    `json:"branch,omitempty"`
	Model     string    `json:"model,omitempty"`
	Version   string    `json:"version,omitempty"`
	Origin    string    `json:"origin,omitempty"`
	Started   time.Time `json:"started,omitzero"`
}

// TranscriptEvent is one normalized event from a stored transcript.
type TranscriptEvent struct {
	Event
	// ID is stable in the session: the vendor call id, response id or message id, else o<ordinal> or b<byte offset>.
	ID string
	// Start is the start of a tool call or a model call (zero when not known); Event.At is the end.
	Start time.Time
	// SubAgent marks a tool call that starts or waits on a sub-agent.
	SubAgent bool
	// SubSessions are the vendor session ids of those sub-agents, when the vendor tells them.
	SubSessions []string
	// Aside marks a model call outside the turns (title, prediction, recap): it has tokens and no agent time.
	Aside bool
	// Refused marks a tool call that the user refused.
	Refused bool
	// Command is the shell text of a ToolExec call.
	//
	// Deprecated: it is a copy of Tool.Command. A later release removes it.
	Command string
	// Dir is the work folder of a shell call, when the vendor records one.
	//
	// Deprecated: it is a copy of Tool.Dir. A later release removes it.
	Dir string
}

// TranscriptRead is the result of a transcript read.
type TranscriptRead struct {
	Info   TranscriptInfo
	Events []TranscriptEvent
	Cursor TranscriptCursor
	// Reset is true when the reader could not use the cursor and read from the start.
	Reset bool
}

const transcriptStateVersion = 1

// FindTranscript finds the stored session file of vendor session id.
func FindTranscript(h Harness, home, id string) (Transcript, error) {
	home = transcriptHome(h, home)
	switch h {
	case Codex:
		if !plainTranscriptID(id) {
			return Transcript{}, ErrNoTranscript
		}
		return findCodex(home, id)
	case OMP:
		if !plainTranscriptID(id) {
			return Transcript{}, ErrNoTranscript
		}
		return findOMP(home, id)
	case Claude:
		if !plainTranscriptID(id) {
			return Transcript{}, ErrNoTranscript
		}
		return findClaude(home, id)
	case OpenCode, OpenCode2:
		if !plainTranscriptID(id) {
			return Transcript{}, ErrNoTranscript
		}
		return findOpenCode(h, home, id)
	}
	return Transcript{}, ErrUnsupported
}

// TranscriptAt gives the Transcript of a known file path.
func TranscriptAt(h Harness, path string) (Transcript, error) {
	switch h {
	case Codex, OMP, Claude:
	case OpenCode, OpenCode2:
		return Transcript{}, ErrUnsupported
	default:
		return Transcript{}, ErrUnsupported
	}
	fi, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Transcript{}, ErrNoTranscript
		}
		return Transcript{}, err
	}
	t := Transcript{Harness: h, Path: path, Size: fi.Size(), ModTime: fi.ModTime()}
	switch h {
	case Codex:
		t.ID = codexFileID(filepath.Base(path))
	case OMP:
		info := ompPathInfo(path)
		t.ID, t.Parent = info.id, info.parent
	case Claude:
		t.ID, t.Parent = claudePathID(path)
	}
	return t, nil
}

// ListTranscripts lists the session files with a modification time at or after since, sorted by path.
func ListTranscripts(h Harness, home string, since time.Time) ([]Transcript, error) {
	home = transcriptHome(h, home)
	switch h {
	case Codex:
		return listCodex(home, since)
	case OMP:
		return listOMP(home, since)
	case Claude:
		return listClaude(home, since)
	case OpenCode, OpenCode2:
		return listOpenCode(h, home, since)
	}
	return nil, ErrUnsupported
}

// ReadTranscript reads a stored transcript from cur and gives the events in file order.
func ReadTranscript(ctx context.Context, t Transcript, cur TranscriptCursor, o TranscriptOptions) (TranscriptRead, error) {
	if err := ctx.Err(); err != nil {
		return TranscriptRead{}, err
	}
	var (
		read TranscriptRead
		err  error
	)
	switch t.Harness {
	case Codex:
		read, err = readCodex(ctx, t, cur, o)
	case OMP:
		read, err = readOMP(ctx, t, cur, o)
	case Claude:
		read, err = readClaude(ctx, t, cur, o)
	case OpenCode, OpenCode2:
		read, err = readOpenCode(ctx, t, cur, o)
	default:
		return TranscriptRead{}, ErrUnsupported
	}
	for i := range read.Events {
		if t := read.Events[i].Tool; t != nil {
			read.Events[i].Command, read.Events[i].Dir = t.Command, t.Dir
		}
	}
	if err != nil || len(o.Only) == 0 {
		return read, err
	}
	kept := make([]TranscriptEvent, 0, len(read.Events))
	for _, ev := range read.Events {
		if ev.Type == EventTool && ev.Tool != nil && slices.Contains(o.Only, ev.Tool.Kind) {
			kept = append(kept, ev)
		}
	}
	read.Events = kept
	return read, nil
}

func transcriptHome(h Harness, home string) string {
	if home != "" {
		return home
	}
	return DefaultHome(h)
}

// plainTranscriptID applies the same plain-name rule as SessionFiles.
func plainTranscriptID(id string) bool {
	return id != "" && id == filepath.Base(id) && !strings.ContainsAny(id, `*?[]\.`)
}

func parseTranscriptTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}
	}
	return t
}

func transcriptTimeMS(v any) time.Time {
	ms := int64(num(v))
	if ms <= 0 {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

func jsonText(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

func flattenTranscriptText(v any) string {
	switch t := v.(type) {
	case string:
		return t
	case []any:
		var parts []string
		for _, item := range t {
			switch b := item.(type) {
			case string:
				if b != "" {
					parts = append(parts, b)
				}
			case map[string]any:
				typ := strings.ToLower(str(b["type"]))
				if typ != "" && typ != "text" && typ != "input_text" && typ != "output_text" {
					continue
				}
				if s := str(b["text"]); s != "" {
					parts = append(parts, s)
				}
			}
		}
		return strings.Join(parts, "\n")
	case map[string]any:
		if s := str(t["text"]); s != "" {
			return s
		}
	}
	return ""
}

func itemTranscriptText(item map[string]any) string {
	if s := str(item["text"]); s != "" {
		return s
	}
	if s := flattenTranscriptText(item["content"]); s != "" {
		return s
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func clipRunes(s string, n int) string {
	if n <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func addTranscriptUsage(dst *Usage, src Usage) {
	dst.Input += src.Input
	dst.Output += src.Output
	dst.CacheRead += src.CacheRead
	dst.CacheCreation += src.CacheCreation
	dst.CacheCreation5m += src.CacheCreation5m
	dst.CacheCreation1h += src.CacheCreation1h
	dst.Reasoning += src.Reasoning
	dst.CostUSD += src.CostUSD
}

func transcriptUsageNonZero(u Usage) bool {
	return u.Input != 0 || u.Output != 0 || u.CacheRead != 0 || u.CacheCreation != 0 ||
		u.CacheCreation5m != 0 || u.CacheCreation1h != 0 || u.Reasoning != 0 || u.CostUSD != 0
}

// readTranscriptLines reads complete lines from f starting at offset. A last line with no newline is
// held unless final is true. Lines are passed without the newline. pos is the line start offset.
func readTranscriptLines(ctx context.Context, f *os.File, offset int64, final bool,
	fn func(pos int64, line []byte) error) (int64, error) {
	if _, err := f.Seek(offset, io.SeekStart); err != nil {
		return offset, err
	}
	r := bufio.NewReaderSize(f, 64<<10)
	pos := offset
	for {
		if err := ctx.Err(); err != nil {
			return pos, err
		}
		b, err := r.ReadBytes('\n')
		if len(b) > 0 {
			complete := b[len(b)-1] == '\n'
			if !complete && !final {
				break
			}
			line := b
			if complete {
				line = line[:len(line)-1]
				if len(line) > 0 && line[len(line)-1] == '\r' {
					line = line[:len(line)-1]
				}
			}
			if fnErr := fn(pos, line); fnErr != nil {
				return pos, fnErr
			}
			pos += int64(len(b))
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return pos, err
		}
	}
	return pos, nil
}

func transcriptStateReset(cur TranscriptCursor, size int64, validate func() bool) (bool, int64) {
	if cur.Offset < 0 || size < cur.Offset {
		return true, 0
	}
	if len(cur.State) == 0 {
		if cur.Offset == 0 {
			return false, 0
		}
		return true, 0
	}
	if !validate() {
		return true, 0
	}
	return false, cur.Offset
}

func marshalTranscriptState(st any) json.RawMessage {
	b, _ := json.Marshal(st)
	return b
}

func transcriptHeaderError(reason string) error {
	return fmt.Errorf("%w: %s", ErrTranscriptFormat, reason)
}
