// Package clilang puts what cobra itself says, such as the headings of the
// help and the errors about arguments, in the language of the terminal.
package clilang

import (
	"errors"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/FooFishes/EnvArk/internal/i18n"
)

// usageTemplate is cobra's own with Chinese headings, without the parts for
// command groups, which envark does not use.
const usageTemplate = `用法：{{if .Runnable}}
  {{.UseLine}}{{end}}{{if .HasAvailableSubCommands}}
  {{.CommandPath}} [命令]{{end}}{{if .HasExample}}

示例：
{{.Example}}{{end}}{{if .HasAvailableSubCommands}}

可用命令：{{range .Commands}}{{if (or .IsAvailableCommand (eq .Name "help"))}}
  {{rpad .Name .NamePadding }} {{.Short}}{{end}}{{end}}{{end}}{{if .HasAvailableLocalFlags}}

选项：
{{flagUsagesZH .LocalFlags.FlagUsages}}{{end}}{{if .HasAvailableInheritedFlags}}

全局选项：
{{flagUsagesZH .InheritedFlags.FlagUsages}}{{end}}{{if .HasAvailableSubCommands}}

执行 {{.CommandPath}} [命令] --help 查看某个命令的说明。{{end}}
`

var flagDefault = regexp.MustCompile(`(?m) \(default (.+)\)$`)

func init() {
	cobra.AddTemplateFunc("flagUsagesZH", func(s string) string {
		return strings.TrimRight(flagDefault.ReplaceAllString(s, "（默认 $1）"), " \n")
	})
}

// Localize adds the commands and flags cobra would add by itself, worded in
// the language of the terminal. Call it once every command is in place.
func Localize(root *cobra.Command) {
	if i18n.Current() != i18n.Chinese {
		return
	}
	root.SetUsageTemplate(usageTemplate)
	root.SetVersionTemplate("{{.Name}} 版本 {{.Version}}\n")
	root.InitDefaultHelpCmd()
	if root.HasSubCommands() {
		root.InitDefaultCompletionCmd()
	}
	root.InitDefaultVersionFlag()
	localize(root)
}

func localize(c *cobra.Command) {
	c.InitDefaultHelpFlag()
	if f := c.Flags().Lookup("help"); f != nil {
		f.Usage = "显示 " + c.CommandPath() + " 的说明"
	}
	if f := c.Flags().Lookup("version"); f != nil && c.Version != "" {
		f.Usage = "显示版本"
	}
	switch parent := c.Parent(); {
	case parent == nil:
	case c.Name() == "help" && parent.Parent() == nil:
		c.Use, c.Short = "help [命令]", "查看任意命令的说明"
		c.Long = "查看任意命令的说明。\n执行 " + c.Root().Name() + " help [命令] 查看完整说明。"
	case c.Name() == "completion":
		c.Short = "生成 Shell 自动补全脚本"
		c.Long = "生成 " + c.Root().Name() + " 在所选 Shell 中的自动补全脚本。\n每个子命令的说明写有脚本的安装方法。"
	case parent.Name() == "completion":
		localizeCompletion(c)
	}
	for _, sub := range c.Commands() {
		localize(sub)
	}
}

// localizeCompletion words how to load the script for one shell.
func localizeCompletion(c *cobra.Command) {
	name, shell := c.Root().Name(), c.Name()
	c.Short = "生成 " + shell + " 的自动补全脚本"
	if f := c.Flags().Lookup("no-descriptions"); f != nil {
		f.Usage = "补全时不显示说明"
	}
	now, always := "", ""
	switch shell {
	case "bash":
		now = "source <(" + name + " completion bash)"
		always = "Linux：\n\n	" + name + " completion bash > /etc/bash_completion.d/" + name +
			"\n\nmacOS：\n\n	" + name + " completion bash > $(brew --prefix)/etc/bash_completion.d/" + name +
			"\n\n脚本依赖 bash-completion，没有安装时先用系统的包管理器安装。"
	case "zsh":
		now = "source <(" + name + " completion zsh)"
		always = "Linux：\n\n	" + name + " completion zsh > \"${fpath[1]}/_" + name + "\"" +
			"\n\nmacOS：\n\n	" + name + " completion zsh > $(brew --prefix)/share/zsh/site-functions/_" + name +
			"\n\n没有启用补全时，先执行一次：\n\n	echo \"autoload -U compinit; compinit\" >> ~/.zshrc"
	case "fish":
		now = name + " completion fish | source"
		always = "	" + name + " completion fish > ~/.config/fish/completions/" + name + ".fish"
	case "powershell":
		now = name + " completion powershell | Out-String | Invoke-Expression"
		always = "把上面命令的输出加入 PowerShell 的配置文件。"
	default:
		return
	}
	c.Long = c.Short + "。\n\n在当前会话中启用：\n\n	" + now + "\n\n在每个新会话中启用：\n\n" + always
}

// said is one of cobra's errors and how it reads in both languages.
type said struct {
	pattern *regexp.Regexp
	en, zh  string
}

var errorsSaid = []said{
	{regexp.MustCompile(`^unknown command ("[^"]*") for "([^"]*)"`), "unknown command $1; run $2 --help to list commands", "没有命令 $1，执行 $2 --help 查看可用命令"},
	{regexp.MustCompile(`^unknown flag: (\S+)$`), "", "没有选项 $1"},
	{regexp.MustCompile(`^unknown shorthand flag: '(.)' in \S+$`), "unknown flag: -$1", "没有选项 -$1"},
	{regexp.MustCompile(`^flag needs an argument: '(.)' in \S+$`), "flag needs a value: -$1", "选项 -$1 需要一个值"},
	{regexp.MustCompile(`^flag needs an argument: (\S+)$`), "flag needs a value: $1", "选项 $1 需要一个值"},
	{regexp.MustCompile(`^invalid argument (".*") for "(?:-., )?(--[^"]+)" flag: .*$`), "invalid value $1 for $2", "选项 $2 的值 $1 不正确"},
	{regexp.MustCompile(`^accepts 1 arg\(s\), received (\d+)$`), "expected 1 argument, got $1", "需要 1 个参数，给出了 $1 个"},
	{regexp.MustCompile(`^accepts at most (\d+) arg\(s\), received (\d+)$`), "expected at most $1 argument(s), got $2", "最多 $1 个参数，给出了 $2 个"},
	{regexp.MustCompile(`^requires at least (\d+) arg\(s\), only received (\d+)$`), "expected at least $1 argument(s), got $2", "至少需要 $1 个参数，给出了 $2 个"},
}

// Error is err, reworded when it is cobra's own about the command line.
func Error(err error) error {
	var ours *i18n.Error
	if errors.As(err, &ours) {
		return err
	}
	first, rest, _ := strings.Cut(err.Error(), "\n")
	for _, s := range errorsSaid {
		if to := i18n.T(s.en, s.zh); to != "" && s.pattern.MatchString(first) {
			msg := s.pattern.ReplaceAllString(first, to)
			if rest = strings.TrimSpace(rest); rest != "" {
				msg += "\n\n" + strings.Replace(rest, "Did you mean this?", i18n.T("Did you mean this?", "是不是想执行："), 1)
			}
			return errors.New(msg)
		}
	}
	return err
}
