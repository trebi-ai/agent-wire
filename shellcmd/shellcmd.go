// Package shellcmd finds the commands of a shell script.
package shellcmd

import (
	"path/filepath"
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// Script is the text of one shell call.
type Script string

// Use is one command of a script. Name is the command name with exact
// case. Path is the word as typed when it has a slash. Dir is the work
// folder of this use; it can start with "~". Sub is the word right after
// the command when it is a literal lower-case word, for example "state" in
// "acme state set".
type Use struct {
	Name string
	Path string
	Dir  string
	Sub  string
}

// word is one word of a command: its text when it is a literal.
type word struct {
	text string
	lit  bool
}

// prefix is a word that runs the next word as the command, for example
// sudo. args are its options that take a value. positional counts the
// words after the options that are not the command (the duration of
// timeout). assign skips NAME=value words (env).
type prefix struct {
	args       string
	positional int
	assign     bool
}

// scriptWalker collects the uses of one script.
type scriptWalker struct {
	uses  []Use
	depth int
}

var (
	heredocStart = regexp.MustCompile(`<<-?\s*['"]?([A-Za-z_][A-Za-z0-9_]*)['"]?`)
	splitParts   = regexp.MustCompile("\\|\\||&&|[|;&\\n]|\\$\\(|`|\\(|\\)")
	assignWord   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	subWord      = regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`)
)

// Unwrap gives the text that a shell wrapper holds around one script. The
// wrapper is one simple command: sh, bash, zsh or a path to one, short flags
// with c, and a literal text. Any other script gives itself.
func (s Script) Unwrap() Script {
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(string(s)), "")
	if err != nil || len(f.Stmts) != 1 {
		return s
	}
	c, ok := f.Stmts[0].Cmd.(*syntax.CallExpr)
	if !ok || len(c.Assigns) > 0 || len(c.Args) < 3 {
		return s
	}
	words := make([]word, len(c.Args))
	for i, a := range c.Args {
		words[i] = literal(a)
	}
	if !words[0].lit || !shells[filepath.Base(words[0].text)] {
		return s
	}
	if text, ok := shellText(words[1:]); ok {
		return Script(text)
	}
	return s
}

// Uses gives the commands of the script in order, with duplicates. It
// parses the script as bash, so heredoc bodies and quoted text give no
// command. It skips assignments, prefix words such as sudo and env, and
// shell builtins. A leading "cd <path>" moves Dir for the next commands of
// the same list. A script that does not parse goes through a simple split.
func (s Script) Uses(dir string) []Use {
	w := &scriptWalker{}
	w.script(string(s), dir)
	return w.uses
}

// script parses one script and walks it, or splits it when it does not
// parse.
func (w *scriptWalker) script(text, dir string) {
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(text), "")
	if err != nil {
		w.fallback(text, dir)
		return
	}
	w.stmts(f.Stmts, dir)
}

// stmts walks a list. A cd moves the folder for the next statements.
func (w *scriptWalker) stmts(list []*syntax.Stmt, dir string) string {
	for _, st := range list {
		dir = w.stmt(st, dir)
	}
	return dir
}

// stmt walks one statement and gives the folder for the next one.
func (w *scriptWalker) stmt(st *syntax.Stmt, dir string) string {
	if st == nil {
		return dir
	}
	switch c := st.Cmd.(type) {
	case *syntax.CallExpr:
		return w.call(c, dir)
	case *syntax.BinaryCmd:
		next := w.stmt(c.X, dir)
		if c.Op == syntax.Pipe || c.Op == syntax.PipeAll {
			w.stmt(c.Y, dir)
			return dir
		}
		return w.stmt(c.Y, next)
	case *syntax.Block:
		return w.stmts(c.Stmts, dir)
	case *syntax.Subshell:
		w.stmts(c.Stmts, dir)
		return dir
	case nil:
		return dir
	}
	w.nested(st.Cmd, dir)
	return dir
}

// nested walks a compound command: each call and each substitution in it.
func (w *scriptWalker) nested(n syntax.Node, dir string) {
	syntax.Walk(n, func(n syntax.Node) bool {
		switch n := n.(type) {
		case *syntax.Stmt:
			if n.Cmd != nil {
				w.stmt(n, dir)
			}
			return false
		case *syntax.CmdSubst:
			w.stmts(n.Stmts, dir)
			return false
		case *syntax.ProcSubst:
			w.stmts(n.Stmts, dir)
			return false
		}
		return true
	})
}

// call walks one simple command and gives the folder for the next one.
func (w *scriptWalker) call(c *syntax.CallExpr, dir string) string {
	for _, a := range c.Assigns {
		if a.Value != nil {
			w.nested(a.Value, dir)
		}
	}
	words := make([]word, len(c.Args))
	for i, a := range c.Args {
		w.nested(a, dir)
		words[i] = literal(a)
	}
	return w.command(words, dir)
}

// command finds the command of the words and adds it. It gives the folder
// for the next command.
func (w *scriptWalker) command(words []word, dir string) string {
	i, ok := skipPrefixes(words)
	if !ok || i >= len(words) || !words[i].lit {
		return dir
	}
	name := words[i].text
	if name == "cd" {
		return cdTarget(words[i+1:], dir)
	}
	if name == "" || strings.HasPrefix(name, "-") || builtins[name] {
		return dir
	}
	u := Use{Name: name, Dir: dir}
	if strings.ContainsRune(name, '/') {
		u.Name, u.Path = filepath.Base(name), name
	}
	if i+1 < len(words) && words[i+1].lit && subWord.MatchString(words[i+1].text) {
		u.Sub = words[i+1].text
	}
	w.uses = append(w.uses, u)
	if w.depth == 0 && shells[u.Name] {
		if text, ok := shellText(words[i+1:]); ok {
			w.depth++
			w.script(text, dir)
			w.depth--
		}
	}
	return dir
}

// fallback strips heredoc bodies, splits the text on the list and pipe
// operators, and takes the command of each part.
func (w *scriptWalker) fallback(text, dir string) {
	var kept []string
	end := ""
	for _, l := range strings.Split(text, "\n") {
		if end != "" {
			if strings.TrimSpace(l) == end {
				end = ""
			}
			continue
		}
		kept = append(kept, l)
		if m := heredocStart.FindStringSubmatch(l); m != nil {
			end = m[1]
		}
	}
	for _, part := range splitParts.Split(strings.Join(kept, "\n"), -1) {
		var words []word
		for _, f := range strings.Fields(part) {
			t := strings.Trim(f, `"'`)
			words = append(words, word{text: t, lit: !strings.ContainsAny(t, "$`")})
		}
		dir = w.command(words, dir)
	}
}

// literal gives the text of a word that has no expansion.
func literal(wd *syntax.Word) word {
	var b strings.Builder
	for _, p := range wd.Parts {
		switch p := p.(type) {
		case *syntax.Lit:
			b.WriteString(p.Value)
		case *syntax.SglQuoted:
			b.WriteString(p.Value)
		case *syntax.DblQuoted:
			for _, q := range p.Parts {
				l, ok := q.(*syntax.Lit)
				if !ok {
					return word{}
				}
				b.WriteString(l.Value)
			}
		default:
			return word{}
		}
	}
	return word{text: b.String(), lit: true}
}

// skipPrefixes gives the index of the command after the assignments and
// the prefix words. ok is false when the words only look up a command
// (command -v).
func skipPrefixes(words []word) (int, bool) {
	i := 0
	for i < len(words) && words[i].lit && assignWord.MatchString(words[i].text) {
		i++
	}
	for i < len(words) && words[i].lit {
		p, isPrefix := prefixes[words[i].text]
		if !isPrefix {
			break
		}
		var run bool
		if i, run = p.skipOptions(words, i+1, words[i].text == "command"); !run {
			return i, false
		}
		i += p.positional
	}
	return i, true
}

// skipOptions gives the index after the options of a prefix word that
// starts at i. run is false at "command -v" and "command -V".
func (p prefix) skipOptions(words []word, i int, lookup bool) (next int, run bool) {
	for i < len(words) && words[i].lit {
		t := words[i].text
		switch {
		case lookup && (t == "-v" || t == "-V"):
			return i, false
		case t == "--":
			return i + 1, true
		case strings.HasPrefix(t, "-") && len(t) > 1:
			i++
			if strings.Contains(p.args, " "+t+" ") {
				i++
			}
		case p.assign && assignWord.MatchString(t):
			i++
		default:
			return i, true
		}
	}
	return i, true
}

// cdTarget gives the folder after "cd args". A path with an expansion, a
// glob or ~user does not move the folder.
func cdTarget(args []word, dir string) string {
	i := 0
	for i < len(args) && args[i].lit && cdFlags[args[i].text] {
		i++
	}
	if i == len(args) {
		return "~"
	}
	a := args[i]
	switch {
	case !a.lit || a.text == "-" || strings.ContainsAny(a.text, "*?[$"):
		return dir
	case a.text == "~" || strings.HasPrefix(a.text, "~/"):
		return filepath.ToSlash(filepath.Clean(a.text))
	case strings.HasPrefix(a.text, "~"):
		return dir
	case filepath.IsAbs(a.text) || strings.HasPrefix(a.text, "/"):
		return filepath.Clean(a.text)
	case dir == "":
		return dir
	}
	return filepath.Join(dir, a.text)
}

// shellText gives the text of "-c <text>" (also -lc and other short
// flags with c).
func shellText(args []word) (string, bool) {
	for i, a := range args {
		if !a.lit || !strings.HasPrefix(a.text, "-") || strings.HasPrefix(a.text, "--") {
			return "", false
		}
		if strings.Contains(a.text, "c") && i+1 < len(args) && args[i+1].lit {
			return args[i+1].text, true
		}
	}
	return "", false
}

// The words that this file treats in a special way. They are constant
// tables.
var (
	cdFlags  = map[string]bool{"-P": true, "-L": true, "--": true} //nolint:gochecknoglobals // a constant table
	prefixes = map[string]prefix{                                  //nolint:gochecknoglobals // a constant table
		"sudo":       {args: " -u -g -C -D -h -p -r -t -T -U "},
		"env":        {args: " -u -C -S --unset --chdir --split-string ", assign: true},
		"time":       {args: " -f -o --format --output "},
		"nohup":      {},
		"exec":       {args: " -a "},
		"command":    {},
		"builtin":    {},
		"nice":       {args: " -n --adjustment "},
		"timeout":    {args: " -s -k --signal --kill-after ", positional: 1},
		"xargs":      {args: " -a -d -E -I -L -n -P -s --arg-file --delimiter --max-args --max-procs --max-lines --max-chars --replace "},
		"caffeinate": {args: " -t -w "},
		"stdbuf":     {args: " -i -o -e --input --output --error "},
	}
	builtins = sliceSet( //nolint:gochecknoglobals // a constant table
		"cd", "echo", "printf", "test", "[", "[[", "]]", "export", "source", ".", "read", "set", "unset", "local", "return",
		"exit", "true", "false", "pwd", "alias", "unalias", "type", "wait", "trap", "shift", "eval", "if", "then", "else",
		"elif", "fi", "for", "while", "until", "do", "done", "case", "esac", "function", "declare", "typeset", "readonly",
		"let", "pushd", "popd", "dirs", "ulimit", "umask", "hash", "jobs", "fg", "bg", "disown", "shopt", "getopts",
		"break", "continue", ":", "{", "}", "!", "in", "select", "history", "complete", "compgen", "mapfile", "readarray",
	)
	shells = sliceSet("sh", "bash", "zsh") //nolint:gochecknoglobals // a constant table
)

func sliceSet(names ...string) map[string]bool {
	m := make(map[string]bool, len(names))
	for _, n := range names {
		m[n] = true
	}
	return m
}
