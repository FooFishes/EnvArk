package i18n

import (
	"errors"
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
)

func TestDetect(t *testing.T) {
	for _, tc := range []struct {
		env    map[string]string
		system []string
		want   Lang
	}{
		{want: English},
		{env: map[string]string{"LANG": "zh_CN.UTF-8"}, want: Chinese},
		{env: map[string]string{"LANG": "zh_TW.UTF-8"}, want: Chinese},
		{env: map[string]string{"LANG": "de_DE.UTF-8"}, want: English},
		{env: map[string]string{"LANG": "zh_CN.UTF-8", "LC_ALL": "C.UTF-8"}, want: English},
		{env: map[string]string{"LANG": "en_US.UTF-8", "LC_MESSAGES": "zh_CN"}, want: Chinese},
		{env: map[string]string{"LANG": "en_US.UTF-8", EnvLang: "zh-CN"}, want: Chinese},
		{env: map[string]string{"LANG": "zh_CN.UTF-8", EnvLang: "en"}, want: English},
		{env: map[string]string{"LANG": "zh_CN.UTF-8", EnvLang: "xx"}, want: Chinese},
		{system: []string{"fr-FR", "zh-Hans-CN", "en-US"}, want: Chinese},
		{env: map[string]string{"LANG": "en_US.UTF-8"}, system: []string{"zh-Hans-CN"}, want: English},
	} {
		got := detect(func(k string) string { return tc.env[k] }, func() []string { return tc.system })
		if got != tc.want {
			t.Errorf("detect(%v, %v) = %s, want %s", tc.env, tc.system, got, tc.want)
		}
	}
}

func TestParseAccept(t *testing.T) {
	for header, want := range map[string]Lang{
		"": English, "zh-CN": Chinese, "zh-TW,en;q=0.8": Chinese, "en-US,zh;q=0.9": English, "ja, zh;q=0.5": Chinese, "ja": English,
	} {
		if got := ParseAccept(header); got != want {
			t.Errorf("ParseAccept(%q) = %s, want %s", header, got, want)
		}
	}
}

func TestErrorIsWordedForTheReader(t *testing.T) {
	defer Set(Current())
	Set(English)
	cause := NewError("not logged in", "没有登录")
	err := Errorf("can't read %s: %w", "无法读取 %s：%w", List{"a", "b"}, cause)
	if !errors.Is(err, cause) {
		t.Fatal("the cause is lost")
	}
	if got := err.Error(); got != "can't read a, b: not logged in" {
		t.Fatalf("Error() = %q", got)
	}
	if got := Render(err, Chinese); got != "无法读取 a、b：没有登录" {
		t.Fatalf("in Chinese: %q", got)
	}
	plain := fmt.Errorf("x: %w", err)
	if got := Render(plain, Chinese); got != plain.Error() {
		t.Fatalf("an error of others: %q", got)
	}
	if got := Render(NewError("100% done", "100% 完成"), Chinese); got != "100% 完成" {
		t.Fatalf("without arguments: %q", got)
	}
}

func TestCount(t *testing.T) {
	if Count(1, "day", "days") != "1 day" || Count(0, "day", "days") != "0 days" || Count(3, "day", "days") != "3 days" {
		t.Fatal("wrong noun")
	}
}

var (
	verb = regexp.MustCompile(`%(?:\[(\d+)\])?[-+#0]*[\d.]*([a-zA-Z%])`)
	han  = regexp.MustCompile(`\p{Han}`)
)

// verbs lists the verb of each argument a format uses.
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
		out = append(out, fmt.Sprintf("%d%s", next, m[2]))
		next++
	}
	slices.Sort(out)
	return out
}

// TestPairs reads every pair of texts in the source: the English one comes
// first and has no Chinese, and both use the same arguments.
func TestPairs(t *testing.T) {
	// first is where the English text stands among the arguments.
	first := map[string]int{
		"i18n.T": 0, "i18n.Sprintf": 0, "i18n.Textf": 0, "i18n.NewError": 0, "i18n.Errorf": 0, "i18n.In": 1,
		"usererr.Wrap": 1, "usererr.Wrapf": 1, "Wrap": 1, "Wrapf": 1,
	}
	pairs := 0
	check := func(path string) {
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			name := ""
			switch f := call.Fun.(type) {
			case *ast.Ident:
				name = f.Name
			case *ast.SelectorExpr:
				if x, ok := f.X.(*ast.Ident); ok {
					name = x.Name + "." + f.Sel.Name
				}
			}
			i, ok := first[name]
			if !ok || len(call.Args) < i+2 {
				return true
			}
			en, ok1 := text(call.Args[i])
			zh, ok2 := text(call.Args[i+1])
			if !ok1 || !ok2 {
				return true // put together from parts
			}
			pairs++
			if han.MatchString(en) || strings.ContainsAny(en, "，。：；（）「」、") {
				t.Errorf("%s: Chinese in the English text %q", fset.Position(call.Pos()), en)
			}
			if !slices.Equal(verbs(en), verbs(zh)) {
				t.Errorf("%s: %q and %q use different arguments", fset.Position(call.Pos()), en, zh)
			}
			if strings.HasSuffix(en, "\n") != strings.HasSuffix(zh, "\n") {
				t.Errorf("%s: only one of %q and %q ends its line", fset.Position(call.Pos()), en, zh)
			}
			return true
		})
	}
	for _, root := range []string{"..", "../../cmd"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() && strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
				check(path)
			}
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if pairs < 300 {
		t.Fatalf("found only %d pairs", pairs)
	}
}

func text(e ast.Expr) (string, bool) {
	l, ok := e.(*ast.BasicLit)
	if !ok || l.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(l.Value)
	return s, err == nil
}
