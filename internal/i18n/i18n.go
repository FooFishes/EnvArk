// Package i18n words what EnvArk's programs and mails say in English and
// Simplified Chinese. Both texts stand next to each other in the code:
//
//	i18n.Errorf("can't reach %s: %w", "无法连接 %s：%w", server, err)
//
// The command-line programs speak the language of the terminal, see Detect.
// Text for someone else, such as a mail or an answer of envarkd to envark,
// is rendered with In.
package i18n

import (
	"errors"
	"fmt"
	"strings"
)

// Lang is a language, named as the web console names it.
type Lang string

const (
	English Lang = "en"
	Chinese Lang = "zh-CN"
)

// Parse reads a language tag or a POSIX locale, e.g. zh-CN, zh_CN.UTF-8 or
// en_US. Every kind of Chinese is Simplified Chinese; ok is false for a
// language there are no texts in.
func Parse(tag string) (l Lang, ok bool) {
	primary := strings.ToLower(tag)
	if i := strings.IndexAny(primary, "-_.@"); i >= 0 {
		primary = primary[:i]
	}
	switch primary {
	case "zh":
		return Chinese, true
	case "en":
		return English, true
	}
	return English, false
}

// ParseAccept picks the first language there are texts in from an
// Accept-Language header, in the order given; English when there is none.
func ParseAccept(header string) Lang {
	for part := range strings.SplitSeq(header, ",") {
		tag, _, _ := strings.Cut(part, ";")
		if l, ok := Parse(strings.TrimSpace(tag)); ok {
			return l
		}
	}
	return English
}

// current is the language of this process, found before any other package
// initializes so package-level texts are in it too.
var current = Detect()

// Current is the language of this process.
func Current() Lang { return current }

// Set changes the language of this process, for tests.
func Set(l Lang) { current = l }

// T is the text in the language of this process.
func T(en, zh string) string { return In(current, en, zh) }

// In is the text in the language l.
func In(l Lang, en, zh string) string {
	if l == Chinese {
		return zh
	}
	return en
}

// Sprintf formats in the language of this process.
func Sprintf(en, zh string, args ...any) string { return fmt.Sprintf(T(en, zh), args...) }

// Count is a number with its English noun: "1 day", "3 days".
func Count(n int, one, other string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, other)
}

// Localized renders itself in a language.
type Localized interface{ In(Lang) string }

// Render is v in the language l, as far as v knows how.
func Render(v any, l Lang) string {
	switch v := v.(type) {
	case Localized:
		return v.In(l)
	case error:
		return v.Error()
	}
	return fmt.Sprint(v)
}

// Text is a text in both languages, for a reader whose language is only
// known later.
type Text struct {
	en, zh string
	args   []any
}

// Textf is a text with a format; localized arguments follow its language.
func Textf(en, zh string, args ...any) Text { return Text{en: en, zh: zh, args: args} }

func (t Text) String() string { return t.In(current) }

// In renders the text in the language l.
func (t Text) In(l Lang) string {
	format := In(l, t.en, t.zh)
	if t.args == nil {
		return format
	}
	args := make([]any, len(t.args))
	for i, a := range t.args {
		if loc, ok := a.(Localized); ok {
			a = loc.In(l)
		}
		args[i] = a
	}
	return fmt.Sprintf(strings.ReplaceAll(format, "%w", "%v"), args...)
}

// Error is an error worded in both languages.
type Error struct {
	Text
	cause error
}

func (e *Error) Error() string { return e.String() }

// Unwrap is what %w named, or the error given to Wrap.
func (e *Error) Unwrap() error { return e.cause }

// NewError is errors.New in both languages.
func NewError(en, zh string) error { return &Error{Text: Text{en: en, zh: zh}} }

// Errorf is fmt.Errorf in both languages; both formats take the same
// arguments.
func Errorf(en, zh string, args ...any) error {
	return &Error{Text: Textf(en, zh, args...), cause: errors.Unwrap(fmt.Errorf(en, args...))}
}

// Wrap is an error with a text of its own that still matches err.
func Wrap(err error, t Text) error { return &Error{Text: t, cause: err} }

// List names several things, separated the way the language does.
type List []string

func (s List) String() string { return s.In(current) }

// In joins the list in the language l.
func (s List) In(l Lang) string { return strings.Join(s, In(l, ", ", "、")) }
