package agentwire

import (
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// OwnParts are the parts of the user's own setup that OwnSetup holds back.
type OwnParts struct {
	Skills       bool `json:"skills"`
	MCP          bool `json:"mcp"`
	Instructions bool `json:"instructions"`
}

// OwnSetupSupport tells which parts h holds back with OwnSetup. False means
// that the harness still loads the items of the user.
func OwnSetupSupport(h Harness) OwnParts {
	switch h {
	case Claude, Codex, OpenCode, OpenCode2, Pi, OMP, Native:
		return OwnParts{Skills: true, MCP: true, Instructions: true}
	case Grok:
		// No switch covers ~/.agents/skills.
		return OwnParts{MCP: true, Instructions: true}
	}
	return OwnParts{}
}

// applyOwnSetup holds back the skills, MCP servers and global instructions
// that the harness finds outside its home and the working directory.
func (rt *Runtime) applyOwnSetup(req *StartRequest, l *launch) error {
	if !req.OwnSetup {
		return nil
	}
	switch req.Harness {
	case Claude, Codex, OpenCode, OpenCode2, Pi, Grok:
		if err := requireHome(req.Harness, req, "OwnSetup"); err != nil {
			return err
		}
	}
	switch req.Harness {
	case Codex:
		l.codexSkillsOff(req)
	case OpenCode, OpenCode2:
		return l.openCodeOwnSetup(req)
	case Pi:
		l.args = append(l.args, "--no-skills")
		// pi loads the skills of a project only when it trusts the project.
		if hasFlag(l.args, "--approve") {
			l.addSkillFolders(projectSkillFolders(Pi, req.WorkingDir))
		}
	case OMP:
		return rt.ompOwnSetup(req, l)
	case Grok:
		// These also cover the .claude/rules, .cursor/rules and
		// .cursor/mcp.json files of the project.
		for _, key := range []string{"CLAUDE_MCPS", "CLAUDE_AGENTS", "CLAUDE_RULES", "CURSOR_MCPS", "CURSOR_AGENTS", "CURSOR_RULES"} {
			l.env["GROK_"+key+"_ENABLED"] = "false"
		}
	}
	return nil
}

// codexSkillsOff turns off the user skills that Codex reads outside its home.
// Codex matches a skill by its real path, so a skill of the request or of the
// project stays on when it is the same folder.
func (l *launch) codexSkillsOff(req *StartRequest) {
	keep := map[string]bool{}
	for _, s := range slices.Concat(findSkills(projectSkillFolders(Codex, req.WorkingDir)...), findSkills(l.skillRoot)) {
		keep[realPath(s.Dir)] = true
	}
	var off []string
	for _, s := range findSkills(l.userSkillFolders(Codex)...) {
		if !keep[realPath(s.Dir)] {
			off = append(off, "{path="+tomlString(filepath.Join(s.Dir, "SKILL.md"))+",enabled=false}")
		}
	}
	if len(off) > 0 {
		l.args = append(l.args, "-c", "skills.config=["+strings.Join(off, ",")+"]")
	}
}

// openCodeOwnSetup turns off the user skills and servers through the config
// content.
func (l *launch) openCodeOwnSetup(req *StartRequest) error {
	user := map[string]bool{}
	config := UserConfigDir(req.Harness, l.userHome(), l.getenv)
	for _, s := range findSkills(append(l.userSkillFolders(req.Harness), filepath.Join(config, "skills"), filepath.Join(config, "skill"))...) {
		// 2.x names a skill by its folder, 1.x by its frontmatter.
		user[s.Name], user[filepath.Base(s.Dir)] = true, true
	}
	for _, s := range findSkills(l.openCode.SkillPaths...) {
		delete(user, filepath.Base(s.Dir))
	}
	project := projectSkillFolders(req.Harness, req.WorkingDir)
	both := false
	for _, s := range findSkills(project...) {
		for _, name := range []string{s.Name, filepath.Base(s.Dir)} {
			both = both || user[name]
			delete(user, name)
		}
	}
	if both {
		// The last folder wins, so the project skill hides the user skill.
		l.openCode.SkillPaths = append(project, l.openCode.SkillPaths...)
	}
	l.openCode.OffSkills = slices.Sorted(maps.Keys(user))

	facts, _ := UserMCPFile(req.Harness)
	files := []string{l.getenv("OPENCODE_CONFIG")}
	for _, dir := range []string{config, req.Home} {
		files = append(files, filepath.Join(dir, facts.Home), filepath.Join(dir, facts.Home+"c"))
	}
	for _, path := range files {
		data, err := os.ReadFile(path)
		if err != nil {
			continue // no such file
		}
		servers, err := UserMCPServers(facts, plainJSON(data))
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		l.openCode.Off = append(l.openCode.Off, servers...)
	}

	// With no AGENTS.md in its home, OpenCode reads ~/.claude/CLAUDE.md.
	f, err := os.OpenFile(filepath.Join(req.Home, "AGENTS.md"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("agentwire: own setup: %w", err)
	}
	return f.Close()
}

// ompOwnSetup gives omp an overlay config that turns the user files off.
func (rt *Runtime) ompOwnSetup(req *StartRequest, l *launch) error {
	off := []string{"context-file:user:AGENTS.md", "context-file:user:CLAUDE.md", "rule:RULES"}
	rules, _ := filepath.Glob(filepath.Join(UserConfigDir(OMP, l.userHome(), l.getenv), "rules", "*.md"))
	for _, path := range rules {
		off = append(off, "rule:"+strings.TrimSuffix(filepath.Base(path), ".md"))
	}
	dir, err := rt.sessionDir(req, "setup")
	if err != nil {
		return err
	}
	l.tmp = append(l.tmp, dir)
	path := filepath.Join(dir, "config.yml") // JSON is YAML
	if err := writeJSONFile(path, map[string]any{
		"disabledExtensions": off,
		"mcp":                map[string]any{"acpServers": []string{}},
	}); err != nil {
		return err
	}
	l.args = append(l.args, "--config", path, "--no-skills")
	l.addSkillFolders(projectSkillFolders(OMP, req.WorkingDir))
	return nil
}

func (l *launch) addSkillFolders(dirs []string) {
	for _, dir := range dirs {
		l.args = append(l.args, "--skill", dir)
	}
}

// userSkillFolders lists the folders below the user home where h reads
// skills, next to its config folder.
func (l *launch) userSkillFolders(h Harness) []string {
	var out []string
	for _, f := range SkillFolders(h) {
		if f.User != "" {
			out = append(out, filepath.Join(l.userHome(), f.User))
		}
	}
	return out
}

// getenv reads the env of the child.
func (l *launch) getenv(key string) string {
	if v, ok := l.env[key]; ok {
		return v
	}
	return os.Getenv(key)
}

func (l *launch) userHome() string {
	if home := l.env["HOME"]; home != "" {
		return home
	}
	home, _ := os.UserHomeDir() // no home: the user paths do not exist
	return home
}

// projectSkillFolders lists the skill folders of the project, from
// workingDir up to the repository root. With no repository, it reads only
// workingDir.
func projectSkillFolders(h Harness, workingDir string) []string {
	if workingDir == "" {
		workingDir, _ = os.Getwd() // the child also starts there
	}
	dirs := []string{workingDir}
	for dir := workingDir; ; dirs = append(dirs, dir) {
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			break
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			dirs = dirs[:1]
			break
		}
		dir = parent
	}
	var out []string
	for _, dir := range dirs {
		for _, f := range SkillFolders(h) {
			if f.Project == "" {
				continue
			}
			path := filepath.Join(dir, f.Project)
			if fi, err := os.Stat(path); err == nil && fi.IsDir() {
				out = append(out, path)
			}
		}
	}
	return out
}

// skillScanDepth is the depth at which Codex stops.
const skillScanDepth = 6

// findSkills lists each skill below the folders. As the harnesses do, it
// follows links, reads skills inside skills, and skips hidden folders.
func findSkills(folders ...string) []loadedSkill {
	var out []loadedSkill
	var walk func(dir string, parents []string)
	walk = func(dir string, parents []string) {
		real := realPath(dir)
		if len(parents) > skillScanDepth || slices.Contains(parents, real) {
			return
		}
		if s, err := loadSkills([]Skill{{Dir: dir}}); err == nil {
			out = append(out, s...)
		}
		entries, _ := os.ReadDir(dir) // no folder has no skills
		for _, e := range entries {
			if (e.IsDir() || e.Type()&fs.ModeSymlink != 0) && !strings.HasPrefix(e.Name(), ".") {
				walk(filepath.Join(dir, e.Name()), append(slices.Clone(parents), real))
			}
		}
	}
	for _, dir := range folders {
		if dir != "" {
			walk(dir, nil)
		}
	}
	return out
}

func realPath(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	return path
}

// plainJSON removes the comments and the trailing commas that OpenCode
// accepts in its config.
func plainJSON(b []byte) []byte {
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); {
		rest := string(b[i:min(i+2, len(b))])
		switch {
		case b[i] == '"':
			_, end, err := scanJSONString(b, i)
			if err != nil {
				return b
			}
			out = append(out, b[i:end]...)
			i = end
			continue
		case rest == "//":
			for i < len(b) && b[i] != '\n' {
				i++
			}
			continue
		case rest == "/*":
			end := strings.Index(string(b[i:]), "*/")
			if end < 0 {
				return b
			}
			i += end + 2
			continue
		case b[i] == '}' || b[i] == ']':
			n := len(out)
			for n > 0 && isJSONWS(out[n-1]) {
				n--
			}
			if n > 0 && out[n-1] == ',' {
				out = out[:n-1]
			}
		}
		out = append(out, b[i])
		i++
	}
	return out
}
