package i18n

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var (
	kana = regexp.MustCompile(`[\p{Hiragana}\p{Katakana}\p{Han}、。「」]`)
	verb = regexp.MustCompile(`%(?:\[(\d+)\])?[-+# 0-9.]*([a-zA-Z%])`)
)

// verbs lists the arguments a format uses, by position.
func verbs(format string) []string {
	var out []string
	next := 1
	for _, m := range verb.FindAllStringSubmatch(format, -1) {
		if m[2] == "%" {
			continue
		}
		if m[1] != "" {
			next, _ = strconv.Atoi(m[1])
		}
		out = append(out, strconv.Itoa(next)+m[2])
		next++
	}
	slices.Sort(out)
	return out
}

// text returns the literal parts of an expression.
func text(e ast.Expr) string {
	var b strings.Builder
	ast.Inspect(e, func(n ast.Node) bool {
		if l, ok := n.(*ast.BasicLit); ok && l.Kind == token.STRING {
			s, _ := strconv.Unquote(l.Value)
			b.WriteString(s)
		}
		return true
	})
	return b.String()
}

// formatted: the text has its arguments already, which go vet looks at.
func formatted(e ast.Expr) (yes bool) {
	ast.Inspect(e, func(n ast.Node) bool {
		_, call := n.(*ast.CallExpr)
		yes = yes || call
		return true
	})
	return yes
}

// TestEveryTextHasBothLanguages reads the code of the app and of merry: a
// Japanese text must come with an English one that takes the same arguments.
func TestEveryTextHasBothLanguages(t *testing.T) {
	files := token.NewFileSet()
	found := 0
	check := func(path string) {
		f, err := parser.ParseFile(files, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		translated := map[ast.Node]bool{}
		functions := 0 // how many the walk is inside of
		var stack []ast.Node
		ast.Inspect(f, func(n ast.Node) bool {
			if n == nil {
				switch stack[len(stack)-1].(type) {
				case *ast.FuncDecl, *ast.FuncLit:
					functions--
				}
				stack = stack[:len(stack)-1]
				return true
			}
			stack = append(stack, n)
			switch n := n.(type) {
			case *ast.FuncDecl, *ast.FuncLit:
				functions++
			case *ast.CallExpr:
				name := ""
				switch fn := n.Fun.(type) {
				case *ast.SelectorExpr:
					name = fn.Sel.Name
				case *ast.Ident:
					name = fn.Name
				}
				k := len(n.Args) - 2 // the labels of the tray menu have an argument before
				if !slices.Contains([]string{"T", "Lazy", "Error", "labelled"}, name) || k < 0 || !kana.MatchString(text(n.Args[k])) {
					break
				}
				found++
				at := files.Position(n.Pos())
				ja, en := text(n.Args[k]), text(n.Args[k+1])
				ast.Inspect(n.Args[k], func(n ast.Node) bool { translated[n] = true; return true })
				if strings.TrimSpace(en) == "" {
					t.Errorf("%s: %q has no English text", at, ja)
				}
				if !formatted(n.Args[k]) && !slices.Equal(verbs(ja), verbs(en)) {
					t.Errorf("%s: %q and %q take different arguments", at, ja, en)
				}
				if name == "T" && functions == 0 {
					t.Errorf("%s: %q is made before the language is known; use Lazy or Error", at, ja)
				}
			case *ast.BasicLit:
				if n.Kind == token.STRING && kana.MatchString(n.Value) && !translated[n] {
					t.Errorf("%s: %s is only in Japanese", files.Position(n.Pos()), n.Value)
				}
			}
			return true
		})
	}
	for _, dir := range []string{"../../internal", "../../cmd/merry", "../../cmd/merry-desktop", "../../cmd/engine-agent"} {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err == nil && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
				check(path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if found < 400 {
		t.Errorf("only %d texts found: the test looks in the wrong place", found)
	}
}

// firstArgument returns where the first argument of a call ends, from behind
// its parenthesis, or -1.
func firstArgument(s string) int {
	depth := 0
	quote := rune(0)
	var templates []int // depths at which a ${ of a template was opened
	escaped := false
	for i, r := range s {
		switch {
		case escaped:
			escaped = false
		case r == '\\' && quote != 0:
			escaped = true
		case quote == '`' && r == '{' && strings.HasSuffix(s[:i], "$"):
			templates, quote = append(templates, depth), 0
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '`':
			quote = r
		case r == '}' && len(templates) > 0 && templates[len(templates)-1] == depth:
			templates, quote = templates[:len(templates)-1], '`'
		case strings.ContainsRune("([{", r):
			depth++
		case strings.ContainsRune(")]}", r):
			depth--
		case r == ',' && depth == 0:
			return i
		}
	}
	return -1
}

// TestEveryTextOfTheWindowsHasBothLanguages: what is Japanese in the pages is
// the first argument of t(), or in an element with lang="ja" next to one with
// lang="en".
func TestEveryTextOfTheWindowsHasBothLanguages(t *testing.T) {
	comment := regexp.MustCompile(`(?s:/\*.*?\*/)|(?m:(^|\s)//.*$)`)
	call := regexp.MustCompile(`\bt\(`)
	// The name of a language is in that language. The last one is a pattern.
	own := strings.NewReplacer(`>日本語<`, "", `"言語 / Language"`, "", `[\s:、]`, "", `[^\s、(]`, "")
	found := 0
	err := filepath.WalkDir("../../frontend/src", func(path string, d fs.DirEntry, err error) error {
		if err != nil || !strings.HasSuffix(path, ".ts") && !strings.HasSuffix(path, ".tsx") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		src := own.Replace(comment.ReplaceAllString(string(data), ""))
		for {
			at := call.FindStringIndex(src)
			if at == nil {
				break
			}
			n := firstArgument(src[at[1]:])
			if n < 0 {
				t.Fatalf("%s: cannot read the arguments of t(%.60s", path, src[at[1]:])
			}
			end := at[1] + n
			if kana.MatchString(src[at[1]:end]) {
				found++
			}
			for _, line := range strings.Split(src[:at[0]], "\n") {
				if kana.MatchString(line) {
					t.Errorf("%s: only in Japanese: %s", path, strings.TrimSpace(line))
				}
			}
			src = src[end:]
		}
		for _, line := range strings.Split(src, "\n") {
			if kana.MatchString(line) {
				t.Errorf("%s: only in Japanese: %s", path, strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found < 300 {
		t.Errorf("only %d texts found: the test looks in the wrong place", found)
	}

	japanese := regexp.MustCompile(`(?s)<(\w+)([^<>]*) lang="ja">.*?</(\w+)>\s*<(\w+)([^<>]*) lang="en">`)
	for _, name := range []string{"index", "settings", "setup"} {
		data, err := os.ReadFile("../../frontend/" + name + ".html")
		if err != nil {
			t.Fatal(err)
		}
		_, body, _ := strings.Cut(string(data), "<body")
		for i, m := range regexp.MustCompile(`(?m) lang="(ja|en)">.*$`).FindAllString(strings.ReplaceAll(body, "</", "\n</"), -1) {
			if want := []string{` lang="ja"`, ` lang="en"`}[i%2]; !strings.HasPrefix(m, want) {
				t.Fatalf("%s.html: the two languages must alternate, but here comes%s", name, m)
			}
		}
		for _, line := range strings.Split(japanese.ReplaceAllString(string(data), ""), "\n") {
			if kana.MatchString(line) {
				t.Errorf("%s.html: only in Japanese: %s", name, strings.TrimSpace(line))
			}
		}
	}
}

func TestLanguage(t *testing.T) {
	defer Set(Current())
	phrase, failure := Lazy("止", "stop"), Error("止", "stop")
	for lang, want := range map[Lang][2]string{Japanese: {"止", "(止)"}, English: {"stop", " (stop)"}, "fr": {"stop", " (stop)"}} {
		Set(lang)
		if phrase.String() != want[0] || failure.Error() != want[0] || Paren(phrase.String()) != want[1] {
			t.Errorf("%s: %q, %q, %q", lang, phrase, failure, Paren(phrase.String()))
		}
	}
	if Count(1, "day") != "1 day" || Count(0, "day") != "0 days" || Count(12, "day") != "12 days" {
		t.Error("wrong plurals")
	}
}
