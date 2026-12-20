// Package sessionuse folds the tool events of one agent session into the
// skills, MCP servers and commands that it used.
//
// A Fold takes the events of a live session with Add, or the events of a
// stored session with AddTranscript. Report gives what the session used. The
// fold reads no file and no env var: the caller gives the folders and the
// names that the session can use.
package sessionuse

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/trebi-ai/agent-wire"
	"github.com/trebi-ai/agent-wire/shellcmd"
)

// Match tells how the fold found an entry of a Report.
type Match string

const (
	// MatchExact marks a skill tool call or an MCP tool call.
	MatchExact Match = "exact"
	// MatchFound marks a SKILL.md read or a command name in shell text.
	MatchFound Match = "found"
)

// The statuses that the fold reads on a tool call.
const (
	statusStarted   = "started"
	statusFailed    = "failed"
	statusCancelled = "cancelled"
)

// The file of a skill, and the name of the folder that holds skills.
const (
	skillFile    = "SKILL.md"
	skillsFolder = "skills"
)

// Options configures a Fold. The empty value works.
type Options struct {
	// UserHome expands a leading "~", "$HOME" and "${HOME}" and resolves
	// the user and config skill folders.
	UserHome string
	// Getenv gives the env overrides of agentwire.UserConfigDir. Nil reads
	// no env.
	Getenv func(string) string
	// Dir is the session work folder: the default Dir of a command and the
	// base of a relative path.
	Dir string
	// SkillFolders are more folders that hold <name>/SKILL.md.
	SkillFolders []string
	// Skills are the skills given to the session. A read of <Skill.Dir>/SKILL.md
	// gives Skill.Name, or the base name of Dir when Name is empty.
	Skills []agentwire.Skill
	// MCPServers are server names to split a tool name that the driver did
	// not split.
	MCPServers []string
}

// Fold collects the tool calls of one session. It is not safe for concurrent
// use.
type Fold struct {
	opts    Options
	folders map[string]bool   // the known skill folders, clean
	skills  map[string]string // the skill folder of each Options.Skills item, by clean path
	calls   []*call           // the calls, in the order of their first event
	byID    map[string]*call
	open    *call // the last call with no ID, while its status is started
}

// NewFold gives a Fold with the options o. It resolves the known skill
// folders: for each harness, each folder of agentwire.SkillFolders below the
// config folder, the user home or the session folder; then the folders of
// Options.SkillFolders. A folder that needs an empty UserHome or Dir stays
// out.
func NewFold(o Options) *Fold {
	f := &Fold{
		opts:    o,
		folders: map[string]bool{},
		skills:  map[string]string{},
		byID:    map[string]*call{},
	}
	for _, h := range agentwire.Harnesses() {
		for _, sf := range agentwire.SkillFolders(h) {
			switch {
			case sf.Home != "":
				// Below an empty user home, the config folder is relative.
				if base := agentwire.UserConfigDir(h, o.UserHome, o.Getenv); filepath.IsAbs(base) {
					f.folders[filepath.Join(base, sf.Home)] = true
				}
			case sf.User != "":
				if o.UserHome != "" {
					f.folders[filepath.Join(o.UserHome, sf.User)] = true
				}
			case sf.Project != "":
				if o.Dir != "" {
					f.folders[filepath.Join(o.Dir, sf.Project)] = true
				}
			}
		}
	}
	for _, dir := range o.SkillFolders {
		if dir != "" {
			f.folders[filepath.Clean(dir)] = true
		}
	}
	for _, s := range o.Skills {
		if s.Dir == "" {
			continue
		}
		dir := filepath.Clean(f.expand(s.Dir))
		if _, ok := f.skills[dir]; !ok {
			f.skills[dir] = cmp.Or(s.Name, filepath.Base(dir))
		}
	}
	return f
}

// Add adds one event of a live session. It takes an EventTool event with a
// Tool and ignores each other event. Events with the same Tool.ID make one
// call: each fact keeps its first non-empty value, Status keeps the last
// value, and the time is the first non-zero At. An event with no ID opens one
// call when its Status is started. Each other event with no ID joins the open
// call, or is ignored when no call is open.
func (f *Fold) Add(e agentwire.Event) {
	if e.Type != agentwire.EventTool || e.Tool == nil {
		return
	}
	t := *e.Tool
	switch {
	case t.ID != "":
		if c := f.byID[t.ID]; c != nil {
			c.merge(&t, e.At)
			return
		}
	case t.Status != statusStarted:
		// An event with no ID joins the open call. With no open call, it is ignored.
		if f.open != nil {
			f.open.merge(&t, e.At)
			f.open = nil
		}
		return
	}
	c := &call{id: t.ID, tool: t, at: e.At}
	f.calls = append(f.calls, c)
	if t.ID != "" {
		f.byID[t.ID] = c
	} else {
		f.open = c
	}
}

// AddTranscript adds one event of a stored session. It does what Add does,
// with Start as the time when Start is not zero, and with ID as the call key
// when Tool.ID is empty. An event with Refused stays out.
func (f *Fold) AddTranscript(e agentwire.TranscriptEvent) {
	if e.Refused {
		return
	}
	if !e.Start.IsZero() {
		e.At = e.Start
	}
	if e.Tool != nil && e.Tool.ID == "" && e.ID != "" {
		t := *e.Tool
		t.ID = e.ID
		e.Tool = &t
	}
	f.Add(e.Event)
}

// Report gives the skills, the MCP servers and the commands that the calls
// used. Each list is in the order of the first time, then the name. ToolIDs
// lists each tool call ID one time, in order. Report reads the calls and
// changes nothing: it can run more than one time, and later Add calls change
// the next report.
//
// A skill tool call adds a call to its skill, except when the last Status is
// failed or cancelled. A read of a SKILL.md adds a read: File gives the path
// of a ToolRead call, and each word of Command that ends in /SKILL.md gives
// the path of a ToolExec call. The path counts below a known skill folder,
// below a folder of Options.SkillFolders, below a folder with the base name
// skills, or in the Dir of an item of Options.Skills. A skill with a tool
// call and a read is exact.
//
// An MCP call adds a call to its server and to its tool. Each call counts,
// also a failed one.
//
// A ToolExec call adds one use for each command that shellcmd finds in
// Command, below Tool.Dir, else below Options.Dir.
func (f *Fold) Report() Report {
	b := &tally{}
	for _, c := range f.calls {
		t := &c.tool
		if t.Skill != "" && t.Status != statusFailed && t.Status != statusCancelled {
			s := b.skill(t.Skill, c)
			s.Calls++
			s.Match = MatchExact
		}
		switch t.Kind {
		case agentwire.ToolRead:
			if name, dir, ok := f.skillRead(t.File, cmp.Or(t.Dir, f.opts.Dir)); ok {
				b.addRead(name, dir, c)
			}
		case agentwire.ToolExec:
			f.addExec(t, c, b)
		}
		if server, tool, ok := f.mcp(t); ok {
			b.addMCP(server, tool, c)
		}
	}
	b.sort()
	return b.report
}

// mcp gives the MCP server and the tool of a call. ok is false when the call
// is not an MCP call. A server with no tool takes the tool from the name
// without the "mcp:" prefix.
func (f *Fold) mcp(t *agentwire.ToolEvent) (server, tool string, ok bool) {
	if t.Server == "" {
		return agentwire.SplitMCPTool(t.Name, f.opts.MCPServers)
	}
	return t.Server, cmp.Or(t.ServerTool, strings.TrimPrefix(t.Name, "mcp:")), true
}

// skillRead tells whether path names the SKILL.md of a skill that the session
// can use. dir is the work folder of a relative path. It gives the name and
// the folder of the skill.
func (f *Fold) skillRead(path, dir string) (name, folder string, ok bool) {
	if path == "" || filepath.Base(path) != skillFile {
		return "", "", false
	}
	folder = filepath.Dir(f.path(path, dir))
	if name, ok = f.skills[folder]; ok {
		return name, folder, true
	}
	holder := filepath.Dir(folder)
	if !f.folders[holder] && filepath.Base(holder) != skillsFolder {
		return "", "", false
	}
	return filepath.Base(folder), folder, true
}

// addExec adds the SKILL.md reads and the command uses of a shell call.
func (f *Fold) addExec(t *agentwire.ToolEvent, c *call, b *tally) {
	dir := cmp.Or(t.Dir, f.opts.Dir)
	var read []string // the skill folders that this call read already
	for _, w := range strings.Fields(t.Command) {
		p, ok := readPath(w)
		if !ok {
			continue
		}
		name, folder, ok := f.skillRead(p, dir)
		if !ok || slices.Contains(read, folder) {
			continue
		}
		read = append(read, folder)
		b.addRead(name, folder, c)
	}
	for _, u := range shellcmd.Script(t.Command).Unwrap().Uses(dir) {
		b.addUse(u, c)
	}
}

// path expands the user home in path and makes it absolute below dir.
func (f *Fold) path(path, dir string) string {
	path = f.expand(path)
	if dir != "" && !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	return filepath.Clean(path)
}

// expand puts Options.UserHome in place of a leading "~", "$HOME" or
// "${HOME}". A path can use the separator of the OS.
func (f *Fold) expand(path string) string {
	for _, home := range []string{"~", "$HOME", "${HOME}"} {
		for _, sep := range []string{"/", string(filepath.Separator)} {
			if rest, ok := strings.CutPrefix(path, home+sep); ok {
				return filepath.Join(f.opts.UserHome, rest)
			}
		}
	}
	return path
}

// readPath gives the path in one word of a shell text. ok is true when the
// word names a SKILL.md below a folder. It removes quotes, a trailing colon
// and a trailing semicolon.
func readPath(word string) (string, bool) {
	p := strings.Trim(word, "\"'`")
	p = strings.TrimRight(p, ":;")
	withSlash := "/" + skillFile
	withSep := string(filepath.Separator) + skillFile
	switch {
	case p == withSlash, p == withSep:
		// The root folder holds no skill.
		return "", false
	case strings.HasSuffix(p, withSlash), strings.HasSuffix(p, withSep):
		return p, true
	}
	return "", false
}

// call is one tool call: the events that share an ID, merged.
type call struct {
	id   string
	at   time.Time
	tool agentwire.ToolEvent
}

// merge folds a later event of the call into it.
func (c *call) merge(t *agentwire.ToolEvent, at time.Time) {
	c.at = firstTime(c.at, at)
	x := &c.tool
	x.Name = cmp.Or(x.Name, t.Name)
	x.Kind = cmp.Or(x.Kind, t.Kind)
	x.Server = cmp.Or(x.Server, t.Server)
	x.ServerTool = cmp.Or(x.ServerTool, t.ServerTool)
	x.Command = cmp.Or(x.Command, t.Command)
	x.Dir = cmp.Or(x.Dir, t.Dir)
	x.Skill = cmp.Or(x.Skill, t.Skill)
	x.File = cmp.Or(x.File, t.File)
	x.Status = t.Status
}

// Report is what one session used. Each list is in the order of the first
// time, then the name.
type Report struct {
	Skills   []Skill   `json:"skills,omitempty"`
	Servers  []Server  `json:"servers,omitempty"`
	Commands []Command `json:"commands,omitempty"`
}

// Skill is one skill that the session used.
type Skill struct {
	Name string `json:"name"`
	// Dir is the skill folder, when a read found it.
	Dir string `json:"dir,omitempty"`
	// Calls counts the skill tool calls.
	Calls int `json:"calls"`
	// Reads counts the SKILL.md reads.
	Reads int       `json:"reads"`
	Match Match     `json:"match"`
	First time.Time `json:"first,omitzero"`
	// ToolIDs lists the IDs of the tool calls, each one time, in order.
	ToolIDs []string `json:"tool_ids,omitempty"`
}

// Server is one MCP server that the session used.
type Server struct {
	Name string `json:"name"`
	// Calls counts the calls of each tool of the server.
	Calls   int          `json:"calls"`
	Tools   []ServerTool `json:"tools,omitempty"`
	Match   Match        `json:"match"`
	First   time.Time    `json:"first,omitzero"`
	ToolIDs []string     `json:"tool_ids,omitempty"`
}

// ServerTool is one tool of an MCP server that the session used.
type ServerTool struct {
	Name  string    `json:"name"`
	Calls int       `json:"calls"`
	First time.Time `json:"first,omitzero"`
}

// Command is one command that the session used. An entry is one Name and
// Path pair.
type Command struct {
	Name string `json:"name"`
	// Path is the word as typed, when it has a slash.
	Path string `json:"path,omitempty"`
	// Calls counts the uses. One script can hold two.
	Calls   int       `json:"calls"`
	Subs    []Sub     `json:"subs,omitempty"`
	Match   Match     `json:"match"`
	First   time.Time `json:"first,omitzero"`
	ToolIDs []string  `json:"tool_ids,omitempty"`
}

// Sub is one word after a command, for example "status" in "git status".
type Sub struct {
	Name  string `json:"name"`
	Calls int    `json:"calls"`
}

// tally builds a Report from the calls.
type tally struct {
	report Report
	subAt  map[subKey]time.Time // the first use of each sub of a command
}

// subKey names one sub of one command entry.
type subKey struct{ command, path, sub string }

// skill gives the entry of a skill and adds it at its first use.
func (b *tally) skill(name string, c *call) *Skill {
	i := slices.IndexFunc(b.report.Skills, func(s Skill) bool { return s.Name == name })
	if i < 0 {
		b.report.Skills = append(b.report.Skills, Skill{Name: name, Match: MatchFound})
		i = len(b.report.Skills) - 1
	}
	s := &b.report.Skills[i]
	s.First, s.ToolIDs = firstTime(s.First, c.at), addID(s.ToolIDs, c.id)
	return s
}

// server gives the entry of an MCP server and adds it at its first use.
func (b *tally) server(name string, c *call) *Server {
	i := slices.IndexFunc(b.report.Servers, func(s Server) bool { return s.Name == name })
	if i < 0 {
		b.report.Servers = append(b.report.Servers, Server{Name: name, Match: MatchExact})
		i = len(b.report.Servers) - 1
	}
	s := &b.report.Servers[i]
	s.First, s.ToolIDs = firstTime(s.First, c.at), addID(s.ToolIDs, c.id)
	return s
}

// command gives the entry of a command use and adds it at its first use.
func (b *tally) command(u shellcmd.Use, c *call) *Command {
	i := slices.IndexFunc(b.report.Commands, func(m Command) bool { return m.Name == u.Name && m.Path == u.Path })
	if i < 0 {
		b.report.Commands = append(b.report.Commands, Command{Name: u.Name, Path: u.Path, Match: MatchFound})
		i = len(b.report.Commands) - 1
	}
	m := &b.report.Commands[i]
	m.First, m.ToolIDs = firstTime(m.First, c.at), addID(m.ToolIDs, c.id)
	return m
}

// addRead counts one SKILL.md read of a skill. The entry keeps the first
// folder that a read found.
func (b *tally) addRead(name, dir string, c *call) {
	s := b.skill(name, c)
	s.Reads++
	s.Dir = cmp.Or(s.Dir, dir)
}

// addMCP counts one call of tool on server. A server with no tool name
// counts the call only.
func (b *tally) addMCP(server, tool string, c *call) {
	s := b.server(server, c)
	s.Calls++
	if tool == "" {
		return
	}
	i := slices.IndexFunc(s.Tools, func(x ServerTool) bool { return x.Name == tool })
	if i < 0 {
		s.Tools = append(s.Tools, ServerTool{Name: tool})
		i = len(s.Tools) - 1
	}
	x := &s.Tools[i]
	x.Calls++
	x.First = firstTime(x.First, c.at)
}

// addUse counts one command use, and its sub.
func (b *tally) addUse(u shellcmd.Use, c *call) {
	m := b.command(u, c)
	m.Calls++
	if u.Sub == "" {
		return
	}
	key := subKey{u.Name, u.Path, u.Sub}
	if b.subAt == nil {
		b.subAt = map[subKey]time.Time{}
	}
	b.subAt[key] = firstTime(b.subAt[key], c.at)
	i := slices.IndexFunc(m.Subs, func(x Sub) bool { return x.Name == u.Sub })
	if i < 0 {
		m.Subs = append(m.Subs, Sub{Name: u.Sub})
		i = len(m.Subs) - 1
	}
	m.Subs[i].Calls++
}

// sort puts each list in the order of the first time, then the name.
func (b *tally) sort() {
	slices.SortFunc(b.report.Skills, func(a, x Skill) int {
		return cmp.Or(a.First.Compare(x.First), strings.Compare(a.Name, x.Name))
	})
	slices.SortFunc(b.report.Servers, func(a, x Server) int {
		return cmp.Or(a.First.Compare(x.First), strings.Compare(a.Name, x.Name))
	})
	for _, s := range b.report.Servers {
		slices.SortFunc(s.Tools, func(a, x ServerTool) int {
			return cmp.Or(a.First.Compare(x.First), strings.Compare(a.Name, x.Name))
		})
	}
	slices.SortFunc(b.report.Commands, func(a, x Command) int {
		return cmp.Or(a.First.Compare(x.First), strings.Compare(a.Name, x.Name), strings.Compare(a.Path, x.Path))
	})
	for _, m := range b.report.Commands {
		at := func(name string) time.Time { return b.subAt[subKey{m.Name, m.Path, name}] }
		slices.SortFunc(m.Subs, func(a, x Sub) int {
			return cmp.Or(at(a.Name).Compare(at(x.Name)), strings.Compare(a.Name, x.Name))
		})
	}
}

// firstTime gives a when a is not zero, else b.
func firstTime(a, b time.Time) time.Time {
	if a.IsZero() {
		return b
	}
	return a
}

// addID adds id to ids when id is not empty and not there.
func addID(ids []string, id string) []string {
	if id == "" || slices.Contains(ids, id) {
		return ids
	}
	return append(ids, id)
}
