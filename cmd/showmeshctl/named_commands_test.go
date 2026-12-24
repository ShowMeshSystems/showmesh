package main

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Exact prose that reads like a command. An entry matching no source fails the test.
var namedCommandExemptions = []string{
	// Says which word "showmeshctl node" reserves; "uses" is a verb.
	"showmeshctl node uses it as a command name",
	// Says the CLI as a whole cannot reach a path; "at" is a preposition.
	"showmeshctl at any scope",
}

var (
	namedMention = regexp.MustCompile(`\bshowmeshctl\s+`)
	namedWord    = regexp.MustCompile(`^[a-z][a-z0-9-]*`)
	namedFlag    = regexp.MustCompile(`^\[?--?([a-z][a-z0-9-]*)`)
)

// sourceText is one string literal, or one "+" chain of them.
type sourceText struct {
	file  string
	text  string
	parts []textPart
}

type textPart struct {
	offset, line int
	raw          bool
}

func (s sourceText) line(offset int) int {
	part := s.parts[0]
	for _, p := range s.parts {
		if p.offset <= offset {
			part = p
		}
	}
	if part.raw {
		return part.line + strings.Count(s.text[part.offset:offset], "\n")
	}
	return part.line
}

func stringTexts(fset *token.FileSet, file string, root ast.Node) []sourceText {
	var texts []sourceText
	var visit func(ast.Node) bool
	visit = func(n ast.Node) bool {
		expr, ok := n.(ast.Expr)
		if !ok {
			return true
		}
		s := sourceText{file: file}
		var others []ast.Expr
		var join func(ast.Expr)
		join = func(e ast.Expr) {
			switch v := e.(type) {
			case *ast.ParenExpr:
				join(v.X)
				return
			case *ast.BinaryExpr:
				if v.Op == token.ADD {
					join(v.X)
					join(v.Y)
					return
				}
			case *ast.BasicLit:
				if v.Kind == token.STRING {
					if value, err := strconv.Unquote(v.Value); err == nil {
						s.parts = append(s.parts, textPart{len(s.text), fset.Position(v.Pos()).Line, v.Value[0] == '`'})
						s.text += value
						return
					}
				}
			}
			s.text += "%s"
			others = append(others, e)
		}
		join(expr)
		if len(s.parts) == 0 {
			return true
		}
		texts = append(texts, s)
		for _, other := range others {
			ast.Inspect(other, visit)
		}
		return false
	}
	ast.Inspect(root, visit)
	return texts
}

// parseCommand reads the words and flags that follow "showmeshctl". Punctuation
// or a quote ends the command.
func parseCommand(rest string) (path, flags []string) {
	inPath := true
	for _, field := range strings.Fields(rest) {
		if field == "showmeshctl" {
			break
		}
		if m := namedFlag.FindStringSubmatch(field); m != nil {
			flags = append(flags, m[1])
			inPath = false
		} else if inPath {
			word := namedWord.FindString(field)
			if word != "" {
				path = append(path, word)
			}
			inPath = word == field
		}
		if strings.ContainsAny(field, "`\"'") || strings.ContainsAny(field[len(field)-1:], ".,;:!?)") {
			break
		}
	}
	return path, flags
}

func runHelp(path []string) (string, bool) {
	var out bytes.Buffer
	code := run(append(slices.Clone(path), "--help"), &out, &out, time.Now)
	return out.String(), code == exitOK
}

// Some groups exit non-zero on --help and print their own usage (mqtt-broker)
// or the parent's usage listing their subcommands (preview layout).
func isGroupUsage(path []string, help string) bool {
	if strings.HasPrefix(help, "usage: showmeshctl "+strings.Join(path, " ")+" <") {
		return true
	}
	parent, last := strings.Join(path[:len(path)-1], " "), path[len(path)-1]
	listed := regexp.MustCompile(`(?m)^  ` + regexp.QuoteMeta(last) + ` [a-z]`)
	return parent != "" && strings.HasPrefix(help, "usage: showmeshctl "+parent+" <") && listed.MatchString(help)
}

func commandHelp(path []string) (string, bool) {
	help, ok := runHelp(path)
	if len(path) == 0 {
		return help, ok
	}
	if !ok {
		return help, isGroupUsage(path, help)
	}
	// A command that also accepts a made-up last word is ignoring that word.
	_, lenient := runHelp(append(slices.Clone(path[:len(path)-1]), "no-such-command"))
	return help, !lenient
}

func checkNamedCommands(texts []sourceText, exemptions []string) []string {
	var problems []string
	used := map[string]bool{}
	found := 0
	for _, s := range texts {
	mentions:
		for _, m := range namedMention.FindAllStringIndex(s.text, -1) {
			for _, e := range exemptions {
				if strings.HasPrefix(s.text[m[0]:], e) {
					used[e] = true
					continue mentions
				}
			}
			path, flags := parseCommand(s.text[m[1]:])
			if len(path) == 0 && len(flags) == 0 {
				continue
			}
			found++
			at := fmt.Sprintf("%s:%d", s.file, s.line(m[0]))
			command := strings.TrimSpace("showmeshctl " + strings.Join(path, " "))
			help, ok := commandHelp(path)
			if !ok {
				problems = append(problems, fmt.Sprintf("%s: %q is not a command", at, command))
				continue
			}
			for _, f := range flags {
				defined := regexp.MustCompile(`(?m)^  -` + regexp.QuoteMeta(f) + `(\s|$)`)
				if f != "help" && (len(path) == 0 || !defined.MatchString(help)) {
					problems = append(problems, fmt.Sprintf("%s: %q has no flag --%s", at, command, f))
				}
			}
		}
	}
	for _, e := range exemptions {
		if !used[e] {
			problems = append(problems, fmt.Sprintf("exemption %q matches no source string", e))
		}
	}
	if found == 0 {
		problems = append(problems, "no showmeshctl commands found in the searched sources")
	}
	return problems
}

func TestNamedCommandsExist(t *testing.T) {
	// A path that is not really help must fail to connect rather than reach a coordinator.
	t.Setenv("SHOWMESH_SERVER", "http://127.0.0.1:1")

	repo := filepath.Join("..", "..")
	fset := token.NewFileSet()
	var texts []sourceText
	for _, root := range []string{"internal", "pkg", "cmd/showmesh-coordinator", "cmd/showmesh-agent", "cmd/showmesh-fpp-plugin"} {
		err := filepath.WalkDir(filepath.Join(repo, root), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			file, err := parser.ParseFile(fset, path, nil, 0)
			if err != nil {
				return err
			}
			name, err := filepath.Rel(repo, path)
			if err != nil {
				return err
			}
			texts = append(texts, stringTexts(fset, filepath.ToSlash(name), file)...)
			return nil
		})
		if err != nil {
			t.Fatalf("read %s: %v", root, err)
		}
	}
	for _, p := range checkNamedCommands(texts, namedCommandExemptions) {
		t.Error(p)
	}
}

func TestCommandHelp(t *testing.T) {
	t.Setenv("SHOWMESH_SERVER", "http://127.0.0.1:1")

	for command, want := range map[string]bool{
		"sitepower get": true, "sitepower set": true, "sitepower revisions": true,
		"sitepower on": true, "sitepower off": true,
		"seqtest get": true, "seqtest set": true, "seqtest sequences": true,
		"show mode get": true, "mqtt-broker": true, "mqtt-broker get": true,
		"emergency-stop config set": true, "node enrollments cancel": true,
		"preview camera": true, "preview gateway": true, "preview layout": true, "preview ndi": true,
		"preview layout move": true, "preview layout hide": true, "preview layout show": true,
		"preview bogus": false, "preview layout bogus": false, "preview snapshot bogus": false,
		"version bogus": false, "config set show": false, "node enroll bogus": false,
		"mqtt-broker bogus": false, "show mode bogus": false, "bogus": false,
	} {
		if _, got := commandHelp(strings.Fields(command)); got != want {
			t.Errorf("commandHelp(%q) = %v, want %v", command, got, want)
		}
	}
}

func TestCheckNamedCommands(t *testing.T) {
	t.Setenv("SHOWMESH_SERVER", "http://127.0.0.1:1")

	const good = `"Run showmeshctl config set."`
	cases := []struct {
		name, expr string
		exemptions []string
		want       []string
	}{
		{name: "real command", expr: good},
		{name: "unknown command", expr: `"Run showmeshctl fpp-endpoints set."`,
			want: []string{`x.go:3: "showmeshctl fpp-endpoints set" is not a command`}},
		{name: "unknown subcommand", expr: `"Run showmeshctl config destroy"`,
			want: []string{`x.go:3: "showmeshctl config destroy" is not a command`}},
		{name: "extra word a command ignores", expr: `"Run showmeshctl version bogus"`,
			want: []string{`x.go:3: "showmeshctl version bogus" is not a command`}},
		{name: "real flag after a placeholder", expr: `"showmeshctl node enroll <id> --reenroll"`},
		{name: "invented flag", expr: `"showmeshctl node enroll --force %s."`,
			want: []string{`x.go:3: "showmeshctl node enroll" has no flag --force`}},
		{name: "flag in the next sentence", expr: `"showmeshctl config set. Then pass --force."`},
		{name: "split literal", expr: "\"`showmeshctl assets \" +\n\"settings set --bogus <url>`.\"",
			want: []string{`x.go:3: "showmeshctl assets settings set" has no flag --bogus`}},
		{name: "line of a later literal", expr: "\"first \" +\n\"showmeshctl nope\"",
			want: []string{`x.go:4: "showmeshctl nope" is not a command`}},
		{name: "literal inside a joined call", expr: `"a " + f("showmeshctl nope")`,
			want: []string{`x.go:3: "showmeshctl nope" is not a command`}},
		{name: "exempt prose", expr: `f("showmeshctl node uses it as a command name", "the API or showmeshctl at any scope, by design", ` + good + `)`,
			exemptions: namedCommandExemptions},
		{name: "stale exemption", expr: good, exemptions: []string{"showmeshctl gone"},
			want: []string{`exemption "showmeshctl gone" matches no source string`}},
		{name: "nothing found", expr: `"no command here"`,
			want: []string{"no showmeshctl commands found in the searched sources"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fset := token.NewFileSet()
			file, err := parser.ParseFile(fset, "x.go", "package x\n\nvar s = "+c.expr+"\n", 0)
			if err != nil {
				t.Fatal(err)
			}
			got := checkNamedCommands(stringTexts(fset, "x.go", file), c.exemptions)
			if !slices.Equal(got, c.want) {
				t.Errorf("problems = %q, want %q", got, c.want)
			}
		})
	}
}
