package clilang

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/FooFishes/EnvArk/internal/i18n"
)

func command() *cobra.Command {
	root := &cobra.Command{Use: "envark", Short: "x", Version: "1", SilenceErrors: true, SilenceUsage: true}
	sub := &cobra.Command{Use: "issue", Short: "y", Args: cobra.ExactArgs(1), RunE: func(*cobra.Command, []string) error { return nil }}
	sub.Flags().IntP("days", "d", 30, "z")
	root.AddCommand(sub)
	Localize(root)
	return root
}

func run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	root := command()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	err := root.Execute()
	return out.String(), err
}

// TestErrors runs cobra itself, so a new wording of its errors shows here.
func TestErrors(t *testing.T) {
	defer i18n.Set(i18n.Current())
	for _, tc := range []struct {
		args   []string
		en, zh string
	}{
		{[]string{"isue"}, `unknown command "isue"; run envark --help to list commands`, `没有命令 "isue"，执行 envark --help 查看可用命令`},
		{[]string{"issue"}, "expected 1 argument, got 0", "需要 1 个参数，给出了 0 个"},
		{[]string{"issue", "--nope"}, "unknown flag: --nope", "没有选项 --nope"},
		{[]string{"issue", "-z"}, "unknown flag: -z", "没有选项 -z"},
		{[]string{"issue", "--days"}, "flag needs a value: --days", "选项 --days 需要一个值"},
		{[]string{"issue", "-d"}, "flag needs a value: -d", "选项 -d 需要一个值"},
		{[]string{"issue", "--days", "q"}, `invalid value "q" for --days`, `选项 --days 的值 "q" 不正确`},
	} {
		for l, want := range map[i18n.Lang]string{i18n.English: tc.en, i18n.Chinese: tc.zh} {
			i18n.Set(l)
			_, err := run(t, tc.args...)
			if err == nil {
				t.Fatalf("%v succeeded", tc.args)
			}
			if first, _, _ := strings.Cut(Error(err).Error(), "\n"); first != want {
				t.Errorf("%s %v: %q, want %q", l, tc.args, first, want)
			}
		}
	}
}

func TestChineseHelpHasNoEnglishOfCobra(t *testing.T) {
	defer i18n.Set(i18n.Current())
	i18n.Set(i18n.Chinese)
	for _, args := range [][]string{{"--help"}, {"issue", "--help"}, {"help", "--help"}, {"completion", "--help"}, {"completion", "zsh", "--help"}, {"completion", "bash", "--help"}} {
		out, err := run(t, args...)
		if err != nil {
			t.Fatal(err)
		}
		for _, english := range []string{"Usage", "Flags:", "Available", "help for", "(default", "Generate", "for more information", "disable completion", "Help"} {
			if strings.Contains(out, english) {
				t.Errorf("%v says %q:\n%s", args, english, out)
			}
		}
	}
}
