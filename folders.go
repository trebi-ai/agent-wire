package agentwire

import (
	"path/filepath"
	"runtime"
)

// SkillFolder is one folder where a harness reads skills.
//
// Exactly one of Home, User, and Project is set. Home is relative to the
// config folder of the harness, User is relative to the user home, and
// Project is relative to a repository root. Shared marks a folder that two
// or more harnesses read. Vendor names entries inside the folder that the
// vendor writes. VendorOnly marks a folder that only the vendor writes.
type SkillFolder struct {
	Home       string   `json:"home,omitempty"`
	User       string   `json:"user,omitempty"`
	Project    string   `json:"project,omitempty"`
	Shared     bool     `json:"shared,omitempty"`
	Vendor     []string `json:"vendor,omitempty"`
	VendorOnly bool     `json:"vendor_only,omitempty"`
}

// skillFolderTable lists the skill folders of each harness: the own folder
// first, then the shared user folders, then the project folders.
var skillFolderTable = map[Harness][]SkillFolder{
	Claude: {
		{Home: "skills", Shared: true, Vendor: []string{"synced", ".trash"}},
		{Project: ".claude/skills", Shared: true},
	},
	Codex: {
		{Home: "skills", Vendor: []string{".system"}},
		{User: ".agents/skills", Shared: true},
		{Project: ".agents/skills", Shared: true},
	},
	OpenCode: {
		{Home: "skills", Shared: true},
		{User: ".claude/skills", Shared: true},
		{User: ".agents/skills", Shared: true},
		{Project: ".opencode/skills", Shared: true},
		{Project: ".claude/skills", Shared: true},
		{Project: ".agents/skills", Shared: true},
	},
	OpenCode2: {
		{Home: "skills", Shared: true},
		{User: ".claude/skills", Shared: true},
		{User: ".agents/skills", Shared: true},
		{Project: ".opencode/skills", Shared: true},
		{Project: ".claude/skills", Shared: true},
		{Project: ".agents/skills", Shared: true},
	},
	OMP: {
		{Home: "skills"},
		{User: ".claude/skills", Shared: true},
		{User: ".agents/skills", Shared: true},
		{Project: ".omp/skills"},
		{Project: ".claude/skills", Shared: true},
		{Project: ".agents/skills", Shared: true},
	},
	Grok: {
		{Home: "skills"},
	},
	Pi: {
		{Home: "skills"},
		{User: ".agents/skills", Shared: true},
		{Project: ".pi/skills"},
		{Project: ".agents/skills", Shared: true},
	},
	Cursor: {
		{Home: "skills-cursor", VendorOnly: true},
	},
}

// SkillFolders gives the folders where h reads skills: the own folder first,
// then the shared user folders, then the project folders. It returns a clone.
// A harness with no skills gives nil.
func SkillFolders(h Harness) []SkillFolder {
	list := skillFolderTable[h]
	if len(list) == 0 {
		return nil
	}
	out := make([]SkillFolder, len(list))
	for i, f := range list {
		out[i] = f
		out[i].Vendor = append([]string(nil), f.Vendor...)
	}
	return out
}

// SkillDedup reports that h shows a skill name one time when two folders that
// it reads both hold that name. A harness that the live check did not cover
// returns false, the safe value.
func SkillDedup(h Harness) bool {
	return h == OMP
}

// UserConfigDir gives the config folder of h for the user. A non-empty env
// value overrides the default below userHome. A nil getenv reads no env. It
// returns "" for a harness with no config folder.
func UserConfigDir(h Harness, userHome string, getenv func(string) string) string {
	env := func(key string) string {
		if getenv == nil {
			return ""
		}
		return getenv(key)
	}
	switch h {
	case Claude:
		if d := env("CLAUDE_CONFIG_DIR"); d != "" {
			return d
		}
		return filepath.Join(userHome, ".claude")
	case Codex:
		if d := env("CODEX_HOME"); d != "" {
			return d
		}
		return filepath.Join(userHome, ".codex")
	case Grok:
		if d := env("GROK_HOME"); d != "" {
			return d
		}
		return filepath.Join(userHome, ".grok")
	case Pi:
		if d := env("PI_CODING_AGENT_DIR"); d != "" {
			return d
		}
		return filepath.Join(userHome, ".pi", "agent")
	case OMP:
		if d := env("PI_CODING_AGENT_DIR"); d != "" {
			return d
		}
		return filepath.Join(userHome, ".omp", "agent")
	case OpenCode, OpenCode2:
		base := env("XDG_CONFIG_HOME")
		if base == "" {
			base = filepath.Join(userHome, ".config")
		}
		return filepath.Join(base, "opencode")
	case Cursor:
		if d := env("CURSOR_CONFIG_DIR"); d != "" {
			return d
		}
		return filepath.Join(userHome, ".cursor")
	}
	return ""
}

func defaultGOOS(goos string) string {
	if goos == "" {
		return runtime.GOOS
	}
	return goos
}
