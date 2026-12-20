package sessionuse

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/trebi-ai/agent-wire"
)

// at gives a test time: 2026-12-20 10:00 UTC plus sec seconds.
func at(sec int) time.Time {
	return time.Date(2026, 12, 20, 10, 0, sec, 0, time.UTC)
}

// path joins the parts of a test path.
func path(parts ...string) string {
	return filepath.Join(parts...)
}

// callEvent gives an EventTool event of the call id at sec seconds. status
// and id replace the values of the tool.
func callEvent(id string, sec int, status string, t agentwire.ToolEvent) agentwire.Event {
	t.ID, t.Status = id, status
	return agentwire.Event{Type: agentwire.EventTool, At: at(sec), Tool: &t}
}

// addCall adds one call that starts at sec and ends one second later with
// the status end.
func addCall(f *Fold, id string, sec int, end string, t agentwire.ToolEvent) {
	f.Add(callEvent(id, sec, "started", t))
	f.Add(callEvent(id, sec+1, end, t))
}

// exec is a shell tool call.
func exec(command string) agentwire.ToolEvent {
	return agentwire.ToolEvent{Name: "bash", Kind: agentwire.ToolExec, Command: command}
}

// read is a file read tool call.
func read(file string) agentwire.ToolEvent {
	return agentwire.ToolEvent{Name: "Read", Kind: agentwire.ToolRead, File: file}
}

func TestFoldSkillToolCall(t *testing.T) {
	t.Parallel()
	f := NewFold(Options{})
	addCall(f, "toolu_1", 0, "completed", agentwire.ToolEvent{Name: "Skill", Kind: agentwire.ToolOther, Skill: "acme"})

	want := Report{Skills: []Skill{{
		Name: "acme", Calls: 1, Match: MatchExact, First: at(0), ToolIDs: []string{"toolu_1"},
	}}}
	if got := f.Report(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Report() = %+v, want %+v", got, want)
	}
}

func TestFoldSkillFailed(t *testing.T) {
	t.Parallel()
	tests := []struct {
		end   string
		found bool
	}{
		{"failed", false},
		{"cancelled", false},
		{"completed", true},
	}
	for _, tt := range tests {
		t.Run(tt.end, func(t *testing.T) {
			t.Parallel()
			f := NewFold(Options{})
			addCall(f, "call_1", 0, tt.end, agentwire.ToolEvent{Name: "skill", Kind: agentwire.ToolOther, Skill: "acme"})
			if got := len(f.Report().Skills); (got == 1) != tt.found {
				t.Fatalf("Report() has %d skills, want found %v", got, tt.found)
			}
		})
	}
}

func TestFoldSkillRead(t *testing.T) {
	t.Parallel()
	f := NewFold(Options{UserHome: "/h"})
	f.Add(callEvent("toolu_1", 0, "completed", read("~/.claude/skills/acme/SKILL.md")))

	want := Report{Skills: []Skill{{
		Name: "acme", Dir: path("/h", ".claude", "skills", "acme"), Reads: 1, Match: MatchFound,
		First: at(0), ToolIDs: []string{"toolu_1"},
	}}}
	if got := f.Report(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Report() = %+v, want %+v", got, want)
	}
}

func TestFoldSkillReadInCommand(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		command string
		dir     string // the Dir of the call
		skill   string // the skill name; "" when the command reads no skill
		folder  string
	}{
		{"skills folder name", "cat ~/.acme/skills/acme/SKILL.md | head", "", "acme", path("/h", ".acme", "skills", "acme")},
		{"home variable", `sed -n 1,80p "$HOME/x/skills/acme/SKILL.md"`, "", "acme", path("/h", "x", "skills", "acme")},
		{"braced home variable", `head ${HOME}/y/skills/acme/SKILL.md`, "", "acme", path("/h", "y", "skills", "acme")},
		{"sed address colon", "sed -n 1,80p skills/acme/SKILL.md:", "", "acme", path("/w", "skills", "acme")},
		{"call dir", "head skills/acme/SKILL.md", "/w/call", "acme", path("/w", "call", "skills", "acme")},
		{"two words, one skill", "cat skills/acme/SKILL.md && grep -n x skills/acme/SKILL.md", "", "acme", path("/w", "skills", "acme")},
		{"outside", "cat ~/x/notes/acme/SKILL.md", "", "", ""},
		{"no folder", "cat SKILL.md", "", "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := NewFold(Options{UserHome: "/h", Dir: "/w"})
			ev := exec(tt.command)
			ev.Dir = tt.dir
			f.Add(callEvent("call_1", 0, "completed", ev))

			var want []Skill
			if tt.skill != "" {
				want = []Skill{{
					Name: tt.skill, Dir: tt.folder, Reads: 1, Match: MatchFound,
					First: at(0), ToolIDs: []string{"call_1"},
				}}
			}
			if got := f.Report().Skills; !reflect.DeepEqual(got, want) {
				t.Fatalf("Skills = %+v, want %+v", got, want)
			}
		})
	}
}

func TestFoldSkillReadGivenSkill(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		skill agentwire.Skill
		file  string
		want  string // the skill name; "" when the read counts for no skill
	}{
		{"name given", agentwire.Skill{Name: "mail", Dir: "/s/acme-skill"}, "/s/acme-skill/SKILL.md", "mail"},
		{"base name of the folder", agentwire.Skill{Dir: "/s/acme-other"}, "/s/acme-other/SKILL.md", "acme-other"},
		{"another folder", agentwire.Skill{Name: "mail", Dir: "/s/acme-skill"}, "/s/acme-miss/SKILL.md", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := NewFold(Options{Skills: []agentwire.Skill{tt.skill}})
			f.Add(callEvent("call_1", 0, "completed", read(tt.file)))
			got := f.Report().Skills
			if tt.want == "" {
				if len(got) != 0 {
					t.Fatalf("Skills = %+v, want none", got)
				}
				return
			}
			want := []Skill{{
				Name: tt.want, Dir: tt.skill.Dir, Reads: 1, Match: MatchFound,
				First: at(0), ToolIDs: []string{"call_1"},
			}}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("Skills = %+v, want %+v", got, want)
			}
		})
	}
}

func TestFoldSkillReadOutside(t *testing.T) {
	t.Parallel()
	f := NewFold(Options{UserHome: "/h", Dir: "/w"})

	f.Add(callEvent("call_1", 0, "completed", read("/repo/docs/notes/SKILL.md")))
	if got := f.Report().Skills; len(got) != 0 {
		t.Fatalf("a read outside each skill folder gives %+v, want none", got)
	}

	f.Add(callEvent("call_2", 1, "completed", read("skills/x/SKILL.md")))
	want := []Skill{{
		Name: "x", Dir: path("/w", "skills", "x"), Reads: 1, Match: MatchFound,
		First: at(1), ToolIDs: []string{"call_2"},
	}}
	if got := f.Report().Skills; !reflect.DeepEqual(got, want) {
		t.Fatalf("Skills = %+v, want %+v", got, want)
	}
}

// TestFoldSkillReadKnownFolder covers the known folder rule with the one
// harness folder whose base name is not "skills".
func TestFoldSkillReadKnownFolder(t *testing.T) {
	t.Parallel()
	override := func(key string) string {
		if key == "CURSOR_CONFIG_DIR" {
			return "/c"
		}
		return ""
	}
	tests := []struct {
		name   string
		home   string
		getenv func(string) string
		extra  []string // Options.SkillFolders
		file   string
		want   string // the skill name; "" when the read counts for no skill
		dir    string
	}{
		{"config folder", "/h", nil, nil, "/h/.cursor/skills-cursor/acme/SKILL.md", "acme", path("/h", ".cursor", "skills-cursor", "acme")},
		{"env override", "", override, nil, "/c/skills-cursor/acme/SKILL.md", "acme", path("/c", "skills-cursor", "acme")},
		{"override replaces the default", "/h", override, nil, "/h/.cursor/skills-cursor/acme/SKILL.md", "", ""},
		{"no home and no override", "", nil, nil, "/h/.cursor/skills-cursor/acme/SKILL.md", "", ""},
		{"folder of the caller", "", nil, []string{"/x/any"}, "/x/any/acme/SKILL.md", "acme", path("/x", "any", "acme")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := NewFold(Options{UserHome: tt.home, Getenv: tt.getenv, SkillFolders: tt.extra})
			f.Add(callEvent("call_1", 0, "completed", read(tt.file)))
			got := f.Report().Skills
			if tt.want == "" {
				if len(got) != 0 {
					t.Fatalf("Skills = %+v, want none", got)
				}
				return
			}
			want := []Skill{{
				Name: tt.want, Dir: tt.dir, Reads: 1, Match: MatchFound,
				First: at(0), ToolIDs: []string{"call_1"},
			}}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("Skills = %+v, want %+v", got, want)
			}
		})
	}
}

func TestFoldSkillExactWins(t *testing.T) {
	t.Parallel()
	f := NewFold(Options{UserHome: "/h"})
	addCall(f, "call_1", 0, "completed", agentwire.ToolEvent{Name: "Skill", Kind: agentwire.ToolOther, Skill: "acme"})
	f.Add(callEvent("call_2", 2, "completed", read("~/.claude/skills/acme/SKILL.md")))

	want := Report{Skills: []Skill{{
		Name: "acme", Dir: path("/h", ".claude", "skills", "acme"), Calls: 1, Reads: 1, Match: MatchExact,
		First: at(0), ToolIDs: []string{"call_1", "call_2"},
	}}}
	if got := f.Report(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Report() = %+v, want %+v", got, want)
	}
}

func TestFoldServers(t *testing.T) {
	t.Parallel()
	f := NewFold(Options{})
	addCall(f, "call_1", 0, "completed", agentwire.ToolEvent{Name: "mcp__a__x", Kind: agentwire.ToolMCP})
	addCall(f, "call_2", 2, "failed", agentwire.ToolEvent{Name: "mcp__a__x", Kind: agentwire.ToolMCP})
	addCall(f, "call_3", 4, "completed", agentwire.ToolEvent{Name: "mcp__a__y", Kind: agentwire.ToolMCP})
	addCall(f, "call_4", 6, "completed", agentwire.ToolEvent{Name: "mcp:z", Kind: agentwire.ToolMCP, Server: "b", ServerTool: "z"})

	want := Report{Servers: []Server{
		{
			Name: "a", Calls: 3, Tools: []ServerTool{{Name: "x", Calls: 2, First: at(0)}, {Name: "y", Calls: 1, First: at(4)}},
			Match: MatchExact, First: at(0), ToolIDs: []string{"call_1", "call_2", "call_3"},
		},
		{
			Name: "b", Calls: 1, Tools: []ServerTool{{Name: "z", Calls: 1, First: at(6)}},
			Match: MatchExact, First: at(6), ToolIDs: []string{"call_4"},
		},
	}}
	if got := f.Report(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Report() = %+v, want %+v", got, want)
	}
}

func TestFoldServersFromOptions(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		servers []string
		found   bool
	}{
		{"known server", []string{"acme"}, true},
		{"no known server", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			// The driver did not split the name and left the kind as other.
			f := NewFold(Options{MCPServers: tt.servers})
			addCall(f, "call_1", 0, "completed", agentwire.ToolEvent{Name: "acme_job", Kind: agentwire.ToolOther})
			got := f.Report().Servers
			if !tt.found {
				if len(got) != 0 {
					t.Fatalf("Servers = %+v, want none", got)
				}
				return
			}
			want := []Server{{
				Name: "acme", Calls: 1, Tools: []ServerTool{{Name: "job", Calls: 1, First: at(0)}},
				Match: MatchExact, First: at(0), ToolIDs: []string{"call_1"},
			}}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("Servers = %+v, want %+v", got, want)
			}
		})
	}
}

func TestFoldServerToolFromName(t *testing.T) {
	t.Parallel()
	f := NewFold(Options{})
	addCall(f, "call_1", 0, "completed", agentwire.ToolEvent{Name: "mcp:z", Kind: agentwire.ToolMCP, Server: "b"})

	want := []Server{{
		Name: "b", Calls: 1, Tools: []ServerTool{{Name: "z", Calls: 1, First: at(0)}},
		Match: MatchExact, First: at(0), ToolIDs: []string{"call_1"},
	}}
	if got := f.Report().Servers; !reflect.DeepEqual(got, want) {
		t.Fatalf("Servers = %+v, want %+v", got, want)
	}
}

func TestFoldCommands(t *testing.T) {
	t.Parallel()
	f := NewFold(Options{})
	f.Add(callEvent("call_1", 0, "completed", exec("jq . a | jq .b && git status")))
	f.Add(callEvent("call_2", 1, "completed", exec(`/bin/zsh -lc "acme query apl x"`)))
	f.Add(callEvent("call_3", 2, "completed", exec("/usr/local/bin/acme intake ls")))

	want := []Command{
		{Name: "git", Calls: 1, Subs: []Sub{{Name: "status", Calls: 1}}, Match: MatchFound, First: at(0), ToolIDs: []string{"call_1"}},
		{Name: "jq", Calls: 2, Match: MatchFound, First: at(0), ToolIDs: []string{"call_1"}},
		{Name: "acme", Calls: 1, Subs: []Sub{{Name: "query", Calls: 1}}, Match: MatchFound, First: at(1), ToolIDs: []string{"call_2"}},
		{Name: "acme", Path: "/usr/local/bin/acme", Calls: 1, Subs: []Sub{{Name: "intake", Calls: 1}}, Match: MatchFound, First: at(2), ToolIDs: []string{"call_3"}},
	}
	if got := f.Report().Commands; !reflect.DeepEqual(got, want) {
		t.Fatalf("Commands = %+v, want %+v", got, want)
	}
}

func TestFoldCommandSubs(t *testing.T) {
	t.Parallel()
	f := NewFold(Options{})
	f.Add(callEvent("call_1", 0, "completed", exec("acme query x && acme query y && acme apl z")))

	want := []Command{{
		Name: "acme", Calls: 3, Subs: []Sub{{Name: "apl", Calls: 1}, {Name: "query", Calls: 2}},
		Match: MatchFound, First: at(0), ToolIDs: []string{"call_1"},
	}}
	if got := f.Report().Commands; !reflect.DeepEqual(got, want) {
		t.Fatalf("Commands = %+v, want %+v", got, want)
	}

	// A later call adds a sub. The subs stay in the order of the first time, then the name.
	f.Add(callEvent("call_2", 5, "completed", exec("acme build")))
	want = []Command{{
		Name: "acme", Calls: 4, Subs: []Sub{{Name: "apl", Calls: 1}, {Name: "query", Calls: 2}, {Name: "build", Calls: 1}},
		Match: MatchFound, First: at(0), ToolIDs: []string{"call_1", "call_2"},
	}}
	if got := f.Report().Commands; !reflect.DeepEqual(got, want) {
		t.Fatalf("Commands = %+v, want %+v", got, want)
	}
}

func TestFoldMergeByID(t *testing.T) {
	t.Parallel()
	t.Run("one call", func(t *testing.T) {
		t.Parallel()
		f := NewFold(Options{})
		addCall(f, "call_1", 0, "completed", exec("acme query x && git status"))

		want := []Command{
			{Name: "acme", Calls: 1, Subs: []Sub{{Name: "query", Calls: 1}}, Match: MatchFound, First: at(0), ToolIDs: []string{"call_1"}},
			{Name: "git", Calls: 1, Subs: []Sub{{Name: "status", Calls: 1}}, Match: MatchFound, First: at(0), ToolIDs: []string{"call_1"}},
		}
		if got := f.Report().Commands; !reflect.DeepEqual(got, want) {
			t.Fatalf("Commands = %+v, want %+v", got, want)
		}
	})

	t.Run("facts of the later event", func(t *testing.T) {
		t.Parallel()
		// A driver can send the command with the end of the call only.
		f := NewFold(Options{})
		f.Add(callEvent("call_1", 0, "started", agentwire.ToolEvent{Name: "command", Kind: agentwire.ToolExec}))
		f.Add(callEvent("call_1", 5, "completed", agentwire.ToolEvent{Name: "command", Kind: agentwire.ToolExec, Command: "git status"}))

		want := []Command{{
			Name: "git", Calls: 1, Subs: []Sub{{Name: "status", Calls: 1}},
			Match: MatchFound, First: at(0), ToolIDs: []string{"call_1"},
		}}
		if got := f.Report().Commands; !reflect.DeepEqual(got, want) {
			t.Fatalf("Commands = %+v, want %+v", got, want)
		}
	})
}

func TestFoldEmptyID(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name     string
		statuses []string // the statuses of the events, in order
		tool     agentwire.ToolEvent
		want     []Command
		wantSkls []Skill
	}{
		{
			name:     "started and completed",
			statuses: []string{"started", "completed"},
			tool:     exec("git status"),
			want:     []Command{{Name: "git", Calls: 1, Subs: []Sub{{Name: "status", Calls: 1}}, Match: MatchFound, First: at(0)}},
		},
		{
			name:     "two started events",
			statuses: []string{"started", "started"},
			tool:     exec("git status"),
			want:     []Command{{Name: "git", Calls: 2, Subs: []Sub{{Name: "status", Calls: 2}}, Match: MatchFound, First: at(0)}},
		},
		{
			name:     "completed with no open call",
			statuses: []string{"completed"},
			tool:     exec("git status"),
		},
		{
			name:     "the end of the call counts",
			statuses: []string{"started", "failed"},
			tool:     agentwire.ToolEvent{Name: "skill", Kind: agentwire.ToolOther, Skill: "acme"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := NewFold(Options{})
			for i, status := range tt.statuses {
				f.Add(callEvent("", i, status, tt.tool))
			}
			got := f.Report()
			if !reflect.DeepEqual(got.Commands, tt.want) || !reflect.DeepEqual(got.Skills, tt.wantSkls) {
				t.Fatalf("Report() = %+v, want commands %+v and skills %+v", got, tt.want, tt.wantSkls)
			}
		})
	}
}

func TestFoldTranscript(t *testing.T) {
	t.Parallel()
	t.Run("start is the time", func(t *testing.T) {
		t.Parallel()
		f := NewFold(Options{})
		f.AddTranscript(agentwire.TranscriptEvent{
			Event: agentwire.Event{Type: agentwire.EventTool, At: at(9), Tool: &agentwire.ToolEvent{ID: "call_1", Name: "Bash", Kind: agentwire.ToolExec, Command: "git status", Status: "completed"}},
			ID:    "call_1",
			Start: at(2),
		})
		want := []Command{{
			Name: "git", Calls: 1, Subs: []Sub{{Name: "status", Calls: 1}},
			Match: MatchFound, First: at(2), ToolIDs: []string{"call_1"},
		}}
		if got := f.Report().Commands; !reflect.DeepEqual(got, want) {
			t.Fatalf("Commands = %+v, want %+v", got, want)
		}
	})

	t.Run("ID is the call key", func(t *testing.T) {
		t.Parallel()
		// The event of the caller does not change.
		tool := &agentwire.ToolEvent{Name: "bash", Kind: agentwire.ToolExec, Command: "acme query x", Status: "completed"}
		f := NewFold(Options{})
		f.AddTranscript(agentwire.TranscriptEvent{
			Event: agentwire.Event{Type: agentwire.EventTool, Tool: tool},
			ID:    "o12",
			Start: at(3),
		})
		f.AddTranscript(agentwire.TranscriptEvent{
			Event: agentwire.Event{Type: agentwire.EventTool, At: at(8), Tool: &agentwire.ToolEvent{Name: "bash", Kind: agentwire.ToolExec, Command: "go test", Status: "completed"}},
			ID:    "o13",
		})
		if tool.ID != "" {
			t.Fatalf("AddTranscript set Tool.ID of the caller to %q", tool.ID)
		}
		want := []Command{
			{Name: "acme", Calls: 1, Subs: []Sub{{Name: "query", Calls: 1}}, Match: MatchFound, First: at(3), ToolIDs: []string{"o12"}},
			{Name: "go", Calls: 1, Subs: []Sub{{Name: "test", Calls: 1}}, Match: MatchFound, First: at(8), ToolIDs: []string{"o13"}},
		}
		if got := f.Report().Commands; !reflect.DeepEqual(got, want) {
			t.Fatalf("Commands = %+v, want %+v", got, want)
		}
	})

	t.Run("refused", func(t *testing.T) {
		t.Parallel()
		f := NewFold(Options{UserHome: "/h"})
		f.AddTranscript(agentwire.TranscriptEvent{
			Event:   agentwire.Event{Type: agentwire.EventTool, At: at(4), Tool: &agentwire.ToolEvent{Name: "Bash", Kind: agentwire.ToolExec, Command: "cat ~/.claude/skills/acme/SKILL.md", Status: "failed"}},
			ID:      "call_1",
			Start:   at(3),
			Refused: true,
		})
		if got := f.Report(); !reflect.DeepEqual(got, Report{}) {
			t.Fatalf("Report() = %+v, want an empty report", got)
		}
	})
}

func TestFoldOrder(t *testing.T) {
	t.Parallel()
	f := NewFold(Options{})
	f.Add(callEvent("call_1", 5, "completed", exec("jq .")))
	f.Add(callEvent("call_2", 1, "completed", exec("acme query x")))
	f.Add(callEvent("call_3", 1, "completed", exec("acme apl y")))
	f.Add(callEvent("call_4", 2, "completed", agentwire.ToolEvent{Name: "mcp__b__y", Kind: agentwire.ToolMCP}))
	f.Add(callEvent("call_5", 0, "completed", agentwire.ToolEvent{Name: "mcp__a__y", Kind: agentwire.ToolMCP}))
	f.Add(callEvent("call_6", 4, "completed", agentwire.ToolEvent{Name: "mcp__a__x", Kind: agentwire.ToolMCP}))
	f.Add(callEvent("call_7", 3, "completed", agentwire.ToolEvent{Name: "Skill", Kind: agentwire.ToolOther, Skill: "acme-skill"}))
	f.Add(callEvent("call_8", 2, "completed", agentwire.ToolEvent{Name: "Skill", Kind: agentwire.ToolOther, Skill: "acme-a"}))

	want := Report{
		Skills: []Skill{
			{Name: "acme-a", Calls: 1, Match: MatchExact, First: at(2), ToolIDs: []string{"call_8"}},
			{Name: "acme-skill", Calls: 1, Match: MatchExact, First: at(3), ToolIDs: []string{"call_7"}},
		},
		Servers: []Server{
			{
				Name: "a", Calls: 2, Tools: []ServerTool{{Name: "y", Calls: 1, First: at(0)}, {Name: "x", Calls: 1, First: at(4)}},
				Match: MatchExact, First: at(0), ToolIDs: []string{"call_5", "call_6"},
			},
			{
				Name: "b", Calls: 1, Tools: []ServerTool{{Name: "y", Calls: 1, First: at(2)}},
				Match: MatchExact, First: at(2), ToolIDs: []string{"call_4"},
			},
		},
		Commands: []Command{
			{Name: "acme", Calls: 2, Subs: []Sub{{Name: "apl", Calls: 1}, {Name: "query", Calls: 1}}, Match: MatchFound, First: at(1), ToolIDs: []string{"call_2", "call_3"}},
			{Name: "jq", Calls: 1, Match: MatchFound, First: at(5), ToolIDs: []string{"call_1"}},
		},
	}
	got := f.Report()
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("Report() = %+v, want %+v", got, want)
	}
	if again := f.Report(); !reflect.DeepEqual(again, want) {
		t.Fatalf("the second Report() = %+v, want %+v", again, want)
	}
}

func TestFoldIgnoresOtherEvents(t *testing.T) {
	t.Parallel()
	f := NewFold(Options{})
	f.Add(agentwire.Event{Type: agentwire.EventAssistant, At: at(0), Text: "done"})
	f.Add(agentwire.Event{Type: agentwire.EventUsage, At: at(1), Usage: &agentwire.Usage{Input: 10}})
	f.Add(agentwire.Event{Type: agentwire.EventTool, At: at(2)})
	f.Add(agentwire.Event{Type: agentwire.EventTool, At: at(2), Status: agentwire.StatusIdle})

	if got := f.Report(); !reflect.DeepEqual(got, Report{}) {
		t.Fatalf("Report() = %+v, want an empty report", got)
	}
}

func TestFoldReportJSON(t *testing.T) {
	t.Parallel()
	f := NewFold(Options{})
	f.Add(callEvent("call_1", 0, "completed", exec("git status")))
	// A call with no time and no ID sorts first. Its zero time and its empty IDs are left out.
	f.Add(agentwire.Event{Type: agentwire.EventTool, Tool: &agentwire.ToolEvent{Name: "Bash", Kind: agentwire.ToolExec, Command: "jq .", Status: "started"}})

	want := `{"commands":[{"name":"jq","calls":1,"match":"found"},{"name":"git","calls":1,"subs":[{"name":"status","calls":1}],"match":"found","first":"2026-12-20T10:00:00Z","tool_ids":["call_1"]}]}`
	got, err := json.Marshal(f.Report())
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}
	if string(got) != want {
		t.Fatalf("JSON = %s, want %s", got, want)
	}
}
