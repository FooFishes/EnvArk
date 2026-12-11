// Package dotenv renders environment variables as a .env file that the
// common loaders (python-dotenv, Node dotenv, godotenv, Docker Compose, a
// POSIX shell's `source`) read back unchanged.
//
// A value is written in single quotes whenever it holds no single quote:
// every loader takes such a value literally, including #, $, backslashes,
// double quotes and line breaks, which stay real line breaks. A value that
// holds a single quote is written in double quotes with \\, \", \$, \` and
// line breaks escaped (\n, \r).
package dotenv

import (
	"fmt"
	"strings"
)

// Var is one variable of the file.
type Var struct {
	Name  string
	Value string
}

// Header is the comment at the top of every rendered file.
const Header = "# Written by envarkd. Changes are overwritten at the next sync.\n"

// Render returns the file. Names must already be valid variable names.
func Render(vars []Var) []byte {
	var b strings.Builder
	b.WriteString(Header)
	for _, v := range vars {
		b.WriteString(v.Name)
		b.WriteByte('=')
		b.WriteString(Quote(v.Value))
		b.WriteByte('\n')
	}
	return []byte(b.String())
}

// Quote returns the value as it appears after NAME= in the file.
func Quote(value string) string {
	if !strings.ContainsRune(value, '\'') {
		return "'" + value + "'"
	}
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range value {
		switch r {
		case '\\', '"', '$', '`':
			b.WriteByte('\\')
			b.WriteRune(r)
		case '\n':
			b.WriteString(`\n`)
		case '\r':
			b.WriteString(`\r`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// Parse reads a file written by Render. It exists for tests and for
// `envark status`, not as a general .env parser.
func Parse(data []byte) ([]Var, error) {
	var out []Var
	s := string(data)
	line := 1
	for len(s) > 0 {
		switch {
		case s[0] == '\n':
			s = s[1:]
			line++
			continue
		case s[0] == '#':
			i := strings.IndexByte(s, '\n')
			if i < 0 {
				return out, nil
			}
			s = s[i+1:]
			line++
			continue
		}
		name, rest, ok := strings.Cut(s, "=")
		if !ok || name == "" || strings.ContainsAny(name, " \n") {
			return nil, fmt.Errorf("line %d: expected NAME=", line)
		}
		if rest == "" {
			return nil, fmt.Errorf("line %d: missing value", line)
		}
		var value string
		switch rest[0] {
		case '\'':
			end := strings.IndexByte(rest[1:], '\'')
			if end < 0 {
				return nil, fmt.Errorf("line %d: unterminated value", line)
			}
			value = rest[1 : end+1]
			line += strings.Count(value, "\n")
			rest = rest[end+2:]
		case '"':
			var b strings.Builder
			i := 1
			for ; i < len(rest) && rest[i] != '"'; i++ {
				c := rest[i]
				if c != '\\' || i+1 == len(rest) {
					b.WriteByte(c)
					continue
				}
				i++
				switch rest[i] {
				case 'n':
					b.WriteByte('\n')
				case 'r':
					b.WriteByte('\r')
				default:
					b.WriteByte(rest[i])
				}
			}
			if i == len(rest) {
				return nil, fmt.Errorf("line %d: unterminated value", line)
			}
			value = b.String()
			rest = rest[i+1:]
		default:
			return nil, fmt.Errorf("line %d: value is not quoted", line)
		}
		if rest != "" && rest[0] != '\n' {
			return nil, fmt.Errorf("line %d: text after the value", line)
		}
		out = append(out, Var{Name: name, Value: value})
		s = rest
	}
	return out, nil
}
