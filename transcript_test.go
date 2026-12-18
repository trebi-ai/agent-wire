package agentwire

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const (
	trTestCodexMainID = "01a12345-6789-7abc-8def-0123456789ab"
	trTestCodexSubID  = "01a12345-6789-7abc-8def-0123456789ac"
	trTestOldID       = "01a12345-6789-7abc-8def-0123456789ad"
	trTestOMPMainID   = "01a23456-789a-7bcd-8ef0-123456789abc"
	trTestOMPSubID    = "01a23456-789a-7bcd-8ef0-123456789abd"
)

func trTestPath(parts ...string) string {
	return filepath.Join(append([]string{"testdata"}, parts...)...)
}

func trTestCopy(t *testing.T, src, dst string) string {
	t.Helper()
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return dst
}

func trTestRead(t *testing.T, tr Transcript, o TranscriptOptions) TranscriptRead {
	t.Helper()
	r, err := ReadTranscript(context.Background(), tr, TranscriptCursor{}, o)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func trTestAt(t *testing.T, name string) time.Time {
	t.Helper()
	v := parseTranscriptTime(name)
	if v.IsZero() {
		t.Fatalf("bad time %q", name)
	}
	return v
}

func TestFindTranscriptCodex(t *testing.T) {
	home := t.TempDir()
	ms, ok := codexUUIDv7Millis(trTestCodexMainID)
	if !ok {
		t.Fatal("fixture id is not UUIDv7")
	}
	day := time.UnixMilli(ms).In(time.Local)
	dayDir := filepath.Join(day.Format("2006"), day.Format("01"), day.Format("02"))
	name := "rollout-2026-12-17T10-00-00-" + trTestCodexMainID + ".jsonl"
	trTestCopy(t, trTestPath("codex", "rollout-0.177.4", "main.jsonl"),
		filepath.Join(home, "sessions", dayDir, name))
	got, err := FindTranscript(Codex, home, trTestCodexMainID)
	if err != nil || got.ID != trTestCodexMainID || got.Path != filepath.Join(home, "sessions", dayDir, name) {
		t.Fatalf("%+v %v", got, err)
	}

	// The day before is also checked.
	prev := day.AddDate(0, 0, -1)
	home2 := t.TempDir()
	p2 := trTestCopy(t, trTestPath("codex", "rollout-0.177.4", "main.jsonl"),
		filepath.Join(home2, "sessions", prev.Format("2006"), prev.Format("01"), prev.Format("02"), name))
	got, err = FindTranscript(Codex, home2, trTestCodexMainID)
	if err != nil || got.Path != p2 {
		t.Fatalf("day before: %+v %v", got, err)
	}

	// Archived sessions are found too.
	home3 := t.TempDir()
	p3 := trTestCopy(t, trTestPath("codex", "rollout-0.177.4", "main.jsonl"),
		filepath.Join(home3, "archived_sessions", name))
	got, err = FindTranscript(Codex, home3, trTestCodexMainID)
	if err != nil || got.Path != p3 {
		t.Fatalf("archived: %+v %v", got, err)
	}

	if _, err := FindTranscript(Codex, home, "01a12345-6789-7abc-8def-000000000000"); !errors.Is(err, ErrNoTranscript) {
		t.Fatalf("unknown id: %v", err)
	}
	for _, bad := range []string{"a*b", "a/b"} {
		if _, err := FindTranscript(Codex, home, bad); !errors.Is(err, ErrNoTranscript) {
			t.Fatalf("bad id %q: %v", bad, err)
		}
	}
}

func TestFindTranscriptOMP(t *testing.T) {
	home := t.TempDir()
	mainPath := trTestCopy(t, trTestPath("omp", "session-v3-19.7.1", "main.jsonl"),
		filepath.Join(home, "sessions", "proj", "2026-12-17T10-00-00-000Z_"+trTestOMPMainID+".jsonl"))
	got, err := FindTranscript(OMP, home, trTestOMPMainID)
	if err != nil || got.ID != trTestOMPMainID || got.Path != mainPath {
		t.Fatalf("%+v %v", got, err)
	}
	subPath := trTestCopy(t, trTestPath("omp", "session-v3-19.7.1", "main", "Scout.jsonl"),
		filepath.Join(home, "sessions", "proj", "2026-12-17T10-00-00-000Z_"+trTestOMPMainID, "Scout.jsonl"))
	got, err = FindTranscript(OMP, home, trTestOMPSubID)
	if err != nil || got.ID != trTestOMPSubID || got.Path != subPath || got.Parent != trTestOMPMainID {
		t.Fatalf("sub: %+v %v", got, err)
	}
	if _, err := FindTranscript(OMP, home, "01a23456-789a-7bcd-8ef0-000000000000"); !errors.Is(err, ErrNoTranscript) {
		t.Fatalf("unknown id: %v", err)
	}
}

func TestTranscriptAt(t *testing.T) {
	codexPath := trTestCopy(t, trTestPath("codex", "rollout-0.177.4", "main.jsonl"),
		filepath.Join(t.TempDir(), "rollout-2026-12-17T10-00-00-"+trTestCodexMainID+".jsonl"))
	got, err := TranscriptAt(Codex, codexPath)
	if err != nil || got.ID != trTestCodexMainID || got.Harness != Codex {
		t.Fatalf("%+v %v", got, err)
	}
	ompMain := trTestCopy(t, trTestPath("omp", "session-v3-19.7.1", "main.jsonl"),
		filepath.Join(t.TempDir(), "2026-12-17T10-00-00-000Z_"+trTestOMPMainID+".jsonl"))
	got, err = TranscriptAt(OMP, ompMain)
	if err != nil || got.ID != trTestOMPMainID || got.Parent != "" {
		t.Fatalf("%+v %v", got, err)
	}
	subDir := filepath.Join(t.TempDir(), "2026-12-17T10-00-00-000Z_"+trTestOMPMainID)
	ompSub := trTestCopy(t, trTestPath("omp", "session-v3-19.7.1", "main", "Scout.jsonl"),
		filepath.Join(subDir, "Scout.jsonl"))
	got, err = TranscriptAt(OMP, ompSub)
	if err != nil || got.Parent != trTestOMPMainID || got.ID != "" {
		t.Fatalf("sub: %+v %v", got, err)
	}
	if _, err := TranscriptAt(Codex, filepath.Join(t.TempDir(), "nope.jsonl")); !errors.Is(err, ErrNoTranscript) {
		t.Fatalf("missing: %v", err)
	}
}

func TestListTranscriptsSince(t *testing.T) {
	old := time.Date(2026, 12, 16, 0, 0, 0, 0, time.UTC)
	recent := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	since := time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC)

	home := t.TempDir()
	c1 := trTestCopy(t, trTestPath("codex", "rollout-0.177.4", "main.jsonl"),
		filepath.Join(home, "sessions", "2026", "12", "17", "rollout-2026-12-17T10-00-00-"+trTestCodexMainID+".jsonl"))
	c2 := trTestCopy(t, trTestPath("codex", "rollout-0.177.4", "sub.jsonl"),
		filepath.Join(home, "sessions", "2026", "12", "16", "rollout-2026-12-16T10-00-00-"+trTestCodexSubID+".jsonl"))
	os.Chtimes(c1, recent, recent)
	os.Chtimes(c2, old, old)
	got, err := ListTranscripts(Codex, home, since)
	if err != nil || len(got) != 1 || got[0].Path != c1 || got[0].ID != trTestCodexMainID {
		t.Fatalf("%+v %v", got, err)
	}

	ompHome := t.TempDir()
	mainPath := trTestCopy(t, trTestPath("omp", "session-v3-19.7.1", "main.jsonl"),
		filepath.Join(ompHome, "sessions", "proj", "2026-12-17T10-00-00-000Z_"+trTestOMPMainID+".jsonl"))
	subPath := trTestCopy(t, trTestPath("omp", "session-v3-19.7.1", "main", "Scout.jsonl"),
		filepath.Join(ompHome, "sessions", "proj", "2026-12-17T10-00-00-000Z_"+trTestOMPMainID, "Scout.jsonl"))
	os.Chtimes(mainPath, recent, recent)
	os.Chtimes(subPath, old, old)
	got, err = ListTranscripts(OMP, ompHome, since)
	if err != nil || len(got) != 1 || got[0].Path != mainPath || got[0].ID != trTestOMPMainID {
		t.Fatalf("omp: %+v %v", got, err)
	}
	if got, err := ListTranscripts(Codex, filepath.Join(t.TempDir(), "missing"), since); err != nil || len(got) != 0 {
		t.Fatalf("missing codex home: %+v %v", got, err)
	}
	if got, err := ListTranscripts(OMP, filepath.Join(t.TempDir(), "missing"), since); err != nil || len(got) != 0 {
		t.Fatalf("missing omp home: %+v %v", got, err)
	}
}

func TestReadTranscriptUnsupported(t *testing.T) {
	if _, err := FindTranscript(Pi, t.TempDir(), "x"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("find pi: %v", err)
	}
	if _, err := ReadTranscript(context.Background(), Transcript{Harness: Pi, Path: "x"}, TranscriptCursor{}, TranscriptOptions{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("read pi: %v", err)
	}
	if _, err := ListTranscripts(Pi, t.TempDir(), time.Time{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("list pi: %v", err)
	}
	if _, err := TranscriptAt(Pi, "x"); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("at pi: %v", err)
	}
}

func trTestFixtures() []struct {
	name string
	h    Harness
	path string
} {
	return []struct {
		name string
		h    Harness
		path string
	}{
		{"codex main", Codex, trTestPath("codex", "rollout-0.177.4", "main.jsonl")},
		{"codex old", Codex, trTestPath("codex", "rollout-0.151.0", "old.jsonl")},
		{"codex sub", Codex, trTestPath("codex", "rollout-0.177.4", "sub.jsonl")},
		{"omp main", OMP, trTestPath("omp", "session-v3-19.7.1", "main.jsonl")},
		{"omp sub", OMP, trTestPath("omp", "session-v3-19.7.1", "main", "Scout.jsonl")},
		{"claude main", Claude, trTestPath("claude", "transcript-2.1.346", "main.jsonl")},
		{"claude model tool", Claude, trTestPath("claude", "transcript-2.1.346", "model_tool.jsonl")},
		{"claude parallel", Claude, trTestPath("claude", "transcript-2.1.346", "parallel.jsonl")},
		{"claude refused", Claude, trTestPath("claude", "transcript-2.1.346", "refused.jsonl")},
		{"claude background", Claude, trTestPath("claude", "transcript-2.1.346", "background.jsonl")},
		{"claude background agent", Claude, trTestPath("claude", "transcript-2.1.346", "background_agent.jsonl")},
	}
}

func TestReadTranscriptResume(t *testing.T) {
	for _, fx := range trTestFixtures() {
		t.Run(fx.name, func(t *testing.T) {
			data, err := os.ReadFile(fx.path)
			if err != nil {
				t.Fatal(err)
			}
			tr := Transcript{Harness: fx.h, Path: fx.path}
			whole := trTestRead(t, tr, TranscriptOptions{Final: true, Text: true})
			if len(whole.Events) == 0 {
				t.Fatal("no events")
			}
			// Split at each line boundary.
			for i := range data {
				if data[i] != '\n' {
					continue
				}
				cut := i + 1
				tmp := filepath.Join(t.TempDir(), "session.jsonl")
				if err := os.WriteFile(tmp, data[:cut], 0o644); err != nil {
					t.Fatal(err)
				}
				tr2 := Transcript{Harness: fx.h, Path: tmp}
				first, err := ReadTranscript(context.Background(), tr2, TranscriptCursor{}, TranscriptOptions{Text: true})
				if err != nil {
					t.Fatalf("first at %d: %v", cut, err)
				}
				if err := os.WriteFile(tmp, data, 0o644); err != nil {
					t.Fatal(err)
				}
				second, err := ReadTranscript(context.Background(), tr2, first.Cursor, TranscriptOptions{Final: true, Text: true})
				if err != nil {
					t.Fatalf("second at %d: %v", cut, err)
				}
				evs := append(append([]TranscriptEvent{}, first.Events...), second.Events...)
				if !reflect.DeepEqual(evs, whole.Events) {
					t.Fatalf("cut %d: %d + %d events differ from %d\nfirst+second: %+v\nwhole: %+v",
						cut, len(first.Events), len(second.Events), len(whole.Events), evs, whole.Events)
				}
			}
		})
	}
}

func TestReadTranscriptLastLineNoNewline(t *testing.T) {
	for _, name := range []string{"omp main", "codex old"} {
		t.Run(name, func(t *testing.T) {
			var h Harness
			src := trTestPath("omp", "session-v3-19.7.1", "main.jsonl")
			if name == "codex old" {
				h, src = Codex, trTestPath("codex", "rollout-0.151.0", "old.jsonl")
			} else {
				h = OMP
			}
			data, err := os.ReadFile(src)
			if err != nil {
				t.Fatal(err)
			}
			trimmed := bytes.TrimSuffix(data, []byte("\n"))
			tmp := filepath.Join(t.TempDir(), "session.jsonl")
			if err := os.WriteFile(tmp, trimmed, 0o644); err != nil {
				t.Fatal(err)
			}
			tr := Transcript{Harness: h, Path: tmp}
			held := trTestRead(t, tr, TranscriptOptions{Text: true})
			if err := os.WriteFile(tmp, data, 0o644); err != nil {
				t.Fatal(err)
			}
			final, err := ReadTranscript(context.Background(), tr, held.Cursor, TranscriptOptions{Final: true, Text: true})
			if err != nil {
				t.Fatal(err)
			}
			if len(final.Events) == 0 {
				t.Fatal("the last line gave no events with Final")
			}
			whole := trTestRead(t, tr, TranscriptOptions{Final: true, Text: true})
			evs := append(append([]TranscriptEvent{}, held.Events...), final.Events...)
			if !reflect.DeepEqual(evs, whole.Events) {
				t.Fatalf("events differ: %+v vs %+v", evs, whole.Events)
			}
		})
	}
}

func TestReadTranscriptTitleRewrite(t *testing.T) {
	data, err := os.ReadFile(trTestPath("omp", "session-v3-19.7.1", "main.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	nl := bytes.IndexByte(data, '\n')
	if nl < 0 {
		t.Fatal("no title line")
	}
	tmp := filepath.Join(t.TempDir(), "session.jsonl")
	if err := os.WriteFile(tmp, data[:nl+1], 0o644); err != nil {
		t.Fatal(err)
	}
	tr := Transcript{Harness: OMP, Path: tmp}
	first := trTestRead(t, tr, TranscriptOptions{})
	if len(first.Events) != 0 {
		t.Fatalf("a title line gave events: %+v", first.Events)
	}
	rewritten := bytes.Replace(data, []byte(`"title":"<text>"`), []byte(`"title":"<TEXT>"`), 1)
	if len(rewritten) != len(data) {
		t.Fatal("the rewrite changed the length")
	}
	if err := os.WriteFile(tmp, rewritten, 0o644); err != nil {
		t.Fatal(err)
	}
	second, err := ReadTranscript(context.Background(), tr, first.Cursor, TranscriptOptions{})
	if err != nil {
		t.Fatal(err)
	}
	whole := trTestRead(t, Transcript{Harness: OMP, Path: trTestPath("omp", "session-v3-19.7.1", "main.jsonl")}, TranscriptOptions{})
	if !reflect.DeepEqual(second.Events, whole.Events) || !reflect.DeepEqual(second.Info, whole.Info) {
		t.Fatalf("rewrite changed the read: %+v %+v", second.Info, second.Events)
	}
}

func TestReadTranscriptResetCursor(t *testing.T) {
	fx := Transcript{Harness: OMP, Path: trTestPath("omp", "session-v3-19.7.1", "main.jsonl")}
	first := trTestRead(t, fx, TranscriptOptions{Final: true, Text: true})
	fi, err := os.Stat(fx.Path)
	if err != nil {
		t.Fatal(err)
	}
	bad := first.Cursor
	bad.Offset = fi.Size() + 100
	got, err := ReadTranscript(context.Background(), fx, bad, TranscriptOptions{Final: true, Text: true})
	if err != nil || !got.Reset || !reflect.DeepEqual(got.Events, first.Events) {
		t.Fatalf("offset past end: reset=%v err=%v", got.Reset, err)
	}
	bad = first.Cursor
	bad.State = json.RawMessage(`{"v":999}`)
	got, err = ReadTranscript(context.Background(), fx, bad, TranscriptOptions{Final: true, Text: true})
	if err != nil || !got.Reset || !reflect.DeepEqual(got.Events, first.Events) {
		t.Fatalf("unknown state: reset=%v err=%v", got.Reset, err)
	}
	bad = first.Cursor
	bad.State = nil
	got, err = ReadTranscript(context.Background(), fx, bad, TranscriptOptions{Final: true, Text: true})
	if err != nil || !got.Reset || !reflect.DeepEqual(got.Events, first.Events) {
		t.Fatalf("missing state: reset=%v err=%v", got.Reset, err)
	}
}

func TestReadTranscriptNoText(t *testing.T) {
	for _, fx := range []Transcript{
		{Harness: Codex, Path: trTestPath("codex", "rollout-0.177.4", "sub.jsonl")},
		{Harness: OMP, Path: trTestPath("omp", "session-v3-19.7.1", "main", "Scout.jsonl")},
	} {
		r := trTestRead(t, fx, TranscriptOptions{Final: true})
		for _, ev := range r.Events {
			if (ev.Type == EventUser || ev.Type == EventAssistant) && ev.Text != "" {
				t.Fatalf("%s: text without Text: %+v", fx.Harness, ev)
			}
		}
		if r.Info.Task == "" {
			t.Fatalf("%s: no task", fx.Harness)
		}
	}
}

func TestReadTranscriptContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := ReadTranscript(ctx, Transcript{Harness: Codex, Path: trTestPath("codex", "rollout-0.177.4", "main.jsonl")},
		TranscriptCursor{}, TranscriptOptions{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestReadTranscriptMissingFile(t *testing.T) {
	_, err := ReadTranscript(context.Background(), Transcript{Harness: Codex, Path: filepath.Join(t.TempDir(), "gone.jsonl")},
		TranscriptCursor{}, TranscriptOptions{})
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("err = %v", err)
	}
}

func TestTranscriptInfoJSON(t *testing.T) {
	info := TranscriptInfo{ID: "x", Parent: "p", Root: "p", Agent: "a", AgentType: "t", Task: strings.Repeat("x", 10),
		Cwd: "/c", Branch: "main", Model: "m", Version: "1", Started: trTestAt(t, "2026-12-17T10:00:00.000Z")}
	b, err := json.Marshal(info)
	if err != nil {
		t.Fatal(err)
	}
	var got TranscriptInfo
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, info) {
		t.Fatalf("round trip: %+v vs %+v", got, info)
	}
}

func TestReadTranscriptOnly(t *testing.T) {
	tr := Transcript{Harness: Claude, Path: tlTestPath("model_tool.jsonl")}
	full := trTestRead(t, tr, TranscriptOptions{Final: true})
	var want []TranscriptEvent
	for _, ev := range full.Events {
		if ev.Type == EventTool && ev.Tool != nil && ev.Tool.Kind == ToolExec {
			want = append(want, ev)
		}
	}
	only := trTestRead(t, tr, TranscriptOptions{Final: true, Only: []ToolKind{ToolExec}})
	if !reflect.DeepEqual(only.Events, want) {
		t.Fatalf("only = %+v, want %+v", only.Events, want)
	}
	for _, ev := range only.Events {
		if ev.Type != EventTool || ev.Tool == nil || ev.Tool.Kind != ToolExec {
			t.Fatalf("unexpected event: %+v", ev)
		}
	}
	if !reflect.DeepEqual(only.Info, full.Info) {
		t.Fatalf("info = %+v, want %+v", only.Info, full.Info)
	}
}
