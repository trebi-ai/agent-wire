package shellcmd

import (
	"path/filepath"
	"slices"
	"testing"
)

func TestScriptUses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		script string
		dir    string
		want   []Use
	}{
		{"gh pr view | jq .x && just test || make", "/w", []Use{{Name: "gh", Dir: "/w", Sub: "pr"}, {Name: "jq", Dir: "/w"}, {Name: "just", Dir: "/w", Sub: "test"}, {Name: "make", Dir: "/w"}}},
		{"FOO=1 BAR=2 sling run", "", []Use{{Name: "sling", Sub: "run"}}},
		{"sudo -E env X=1 timeout 5 nohup ffmpeg -i a", "", []Use{{Name: "ffmpeg"}}},
		{"ls | xargs -n1 rg foo", "", []Use{{Name: "ls"}, {Name: "rg", Sub: "foo"}}},
		{"cat <<'EOF' > a.py\nimport json\nprune\nEOF\npython3 a.py", "", []Use{{Name: "cat"}, {Name: "python3"}}},
		{"python3 -c \"import os\nprint(1)\"", "", []Use{{Name: "python3"}}},
		{"echo $(jq -r .a f) `yq .b g`", "", []Use{{Name: "jq"}, {Name: "yq"}}},
		{"bash -lc 'rg x | sort'", "", []Use{{Name: "bash"}, {Name: "rg", Sub: "x"}, {Name: "sort"}}},
		{"/opt/homebrew/bin/jq .", "", []Use{{Name: "jq", Path: "/opt/homebrew/bin/jq"}}},
		{"./scripts/test.sh", "", []Use{{Name: "test.sh", Path: "./scripts/test.sh"}}},
		{"cd app && go test ./x", "/w", []Use{{Name: "go", Dir: filepath.Join("/w", "app"), Sub: "test"}}},
		{"cd $X && go test", "/w", []Use{{Name: "go", Dir: "/w", Sub: "test"}}},
		{"cd ~/p && go test", "/w", []Use{{Name: "go", Dir: "~/p", Sub: "test"}}},
		{"(cd sub && make) && make", "/w", []Use{{Name: "make", Dir: filepath.Join("/w", "sub")}, {Name: "make", Dir: "/w"}}},
		{"JQ .", "", []Use{{Name: "JQ"}}},
		{"if true; then gh api x; fi", "", []Use{{Name: "gh", Sub: "api"}}},
		{"for f in $(ls); do wc -l $f; done", "", []Use{{Name: "ls"}, {Name: "wc"}}},
		{"command -v jq && time rg x", "", []Use{{Name: "rg", Sub: "x"}}},
		{"echo \"a", "", nil},
		{"jq '.a' \"b", "", []Use{{Name: "jq"}}},
	}
	for _, tt := range tests {
		got := Script(tt.script).Uses(tt.dir)
		if !slices.Equal(got, tt.want) {
			t.Errorf("%q: uses = %+v, want %+v", tt.script, got, tt.want)
		}
	}
}

func TestScriptSub(t *testing.T) {
	t.Parallel()
	tests := []struct {
		script string
		dir    string
		want   []Use
	}{
		{"acme state set x", "", []Use{{Name: "acme", Sub: "state"}}},
		{"jq -r .a f", "", []Use{{Name: "jq"}}},
		{"acme intake list", "", []Use{{Name: "acme", Sub: "intake"}}},
		{"cat README", "", []Use{{Name: "cat"}}},
	}
	for _, tt := range tests {
		got := Script(tt.script).Uses(tt.dir)
		if !slices.Equal(got, tt.want) {
			t.Errorf("%q: uses = %+v, want %+v", tt.script, got, tt.want)
		}
	}
}

func TestScriptUnwrap(t *testing.T) {
	t.Parallel()
	tests := []struct {
		script string
		want   Script
	}{
		{"bash -lc 'rg x | sort'", "rg x | sort"},
		{`/bin/zsh -lc "jq ."`, "jq ."},
		{`sh -c "$X"`, `sh -c "$X"`},
		{"bash -lc 'a' && b", "bash -lc 'a' && b"},
		{"ls", "ls"},
	}
	for _, tt := range tests {
		if got := Script(tt.script).Unwrap(); got != tt.want {
			t.Errorf("%q: Unwrap = %q, want %q", tt.script, got, tt.want)
		}
	}
}
