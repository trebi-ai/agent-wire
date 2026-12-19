package agentwire

import "path/filepath"

// UserMemory is the global instruction file of one harness: the file that the
// vendor reads for the instructions of the user.
type UserMemory struct {
	// Home is the path relative to the config folder of the harness
	// (UserConfigDir).
	Home string `json:"home"`
	// Format is the file format of the instructions.
	Format string `json:"format"`
}

// UserMemoryFile gives the global instruction file of h. Claude reads
// CLAUDE.md. Codex, Grok, OpenCode, OpenCode 2, Pi, and OMP read AGENTS.md.
// A harness with no file gives false.
func UserMemoryFile(h Harness) (UserMemory, bool) {
	switch h {
	case Claude:
		return UserMemory{Home: "CLAUDE.md", Format: "markdown"}, true
	case Codex, Grok, OpenCode, OpenCode2, Pi, OMP:
		return UserMemory{Home: "AGENTS.md", Format: "markdown"}, true
	}
	return UserMemory{}, false
}

// UserMemoryPath gives the absolute path of the global instruction file of
// h, below the config folder of the harness with its env override. A nil
// getenv reads no env. A harness with no file, or with no config folder,
// gives false.
func UserMemoryPath(h Harness, userHome string, getenv func(string) string) (string, bool) {
	f, ok := UserMemoryFile(h)
	if !ok {
		return "", false
	}
	dir := UserConfigDir(h, userHome, getenv)
	if dir == "" {
		return "", false
	}
	return filepath.Join(dir, f.Home), true
}
