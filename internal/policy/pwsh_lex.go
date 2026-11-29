package policy

import (
	"fmt"
	"strings"
)

// PowerShell tokens. The lexer is deliberately small: it understands enough
// of the language to find every command that would run (including those
// inside script blocks and subexpressions) and to resolve literal arguments.
// Anything it cannot follow becomes unknown, never silently literal.

type psKind int

const (
	psWord  psKind = iota // a command name or argument
	psOp                  // ; newline | && || = += (statement and pipeline structure)
	psRedir               // > >> 2> *> 2>&1 ...
	psGroup               // ( ) $( ) @( ) { } @{ }: Inner holds the source
)

type psToken struct {
	kind    psKind
	text    string // source text
	value   string // resolved value for words (quotes and escapes removed)
	literal bool   // value is fully known before run time
	quoted  bool   // came from quotes (never a parameter name)
	inner   string // psGroup: the enclosed source; psWord: "$(...)" bodies joined by ";"
	group   byte   // psGroup: '(' '$' '@' '{' 'h' (hashtable)
}

func psLex(src string) ([]psToken, error) {
	var out []psToken
	i := 0
	for i < len(src) {
		c := src[i]
		switch {
		case c == '`' && i+1 < len(src) && (src[i+1] == '\n' || src[i+1] == '\r'):
			i += 2 // line continuation
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case c == '\n' || c == ';':
			out = append(out, psToken{kind: psOp, text: ";"})
			i++
		case c == '#':
			for i < len(src) && src[i] != '\n' {
				i++
			}
		case strings.HasPrefix(src[i:], "<#"):
			end := strings.Index(src[i+2:], "#>")
			if end < 0 {
				return nil, fmt.Errorf("unterminated block comment")
			}
			i += end + 4
		case strings.HasPrefix(src[i:], "&&") || strings.HasPrefix(src[i:], "||"):
			out = append(out, psToken{kind: psOp, text: ";"}) // either way the next statement may run
			i += 2
		case c == '|':
			out = append(out, psToken{kind: psOp, text: "|"})
			i++
		case c == '=' || strings.HasPrefix(src[i:], "+="):
			n := 1
			if c == '+' {
				n = 2
			}
			out = append(out, psToken{kind: psOp, text: src[i : i+n]})
			i += n
		case isRedirStart(src[i:]):
			n := redirLen(src[i:])
			out = append(out, psToken{kind: psRedir, text: src[i : i+n]})
			i += n
		case c == '(' || c == '{' || strings.HasPrefix(src[i:], "$(") || strings.HasPrefix(src[i:], "@(") || strings.HasPrefix(src[i:], "@{"):
			tok, n, err := psLexGroup(src[i:])
			if err != nil {
				return nil, err
			}
			out = append(out, tok)
			i += n
		case c == ')' || c == '}':
			return nil, fmt.Errorf("unbalanced %q", c)
		default:
			tok, n, err := psLexWord(src[i:])
			if err != nil {
				return nil, err
			}
			out = append(out, tok)
			i += n
		}
	}
	return out, nil
}

func isRedirStart(s string) bool { return redirLen(s) > 0 }

func redirLen(s string) int {
	for _, r := range []string{"2>&1", "1>&2", "*>>", "*>", "2>>", "3>>", "1>>", "2>", "3>", "1>", ">>", ">"} {
		if strings.HasPrefix(s, r) {
			return len(r)
		}
	}
	return 0
}

// psLexGroup reads a balanced (...), $(...), @(...), {...} or @{...}.
func psLexGroup(s string) (psToken, int, error) {
	open, start := s[0], 1
	g := s[0]
	if open == '$' || open == '@' {
		start, g = 2, s[0]
		if s[1] == '{' {
			g = 'h'
		}
	}
	closeCh := byte(')')
	if s[start-1] == '{' {
		closeCh = '}'
	}
	depth, i := 1, start
	for i < len(s) {
		switch c := s[i]; {
		case c == '\'' || c == '"':
			_, n, err := psLexString(s[i:])
			if err != nil {
				return psToken{}, 0, err
			}
			i += n
			continue
		case c == '`':
			i += 2
			continue
		case c == '(' || c == '{':
			depth++
		case c == ')' || c == '}':
			depth--
			if depth == 0 {
				if c != closeCh {
					return psToken{}, 0, fmt.Errorf("mismatched %q", c)
				}
				return psToken{kind: psGroup, text: s[:i+1], inner: s[start:i], group: g}, i + 1, nil
			}
		}
		i++
	}
	return psToken{}, 0, fmt.Errorf("unterminated %q", open)
}

// psLexWord reads a bare word, possibly glued to quoted parts ("a"b'c').
func psLexWord(s string) (psToken, int, error) {
	tok := psToken{kind: psWord, literal: true}
	var b strings.Builder
	var subs []string
	i := 0
	for i < len(s) {
		c := s[i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ';' || c == '|' || c == '(' || c == ')' ||
			c == '{' || c == '}' || (c == '=' && s[0] == '$') || isRedirStart(s[i:]) ||
			strings.HasPrefix(s[i:], "&&") || strings.HasPrefix(s[i:], "||") {
			if c == '(' && i > 0 && strings.HasPrefix(b.String(), "[") {
				// [Type]::Method(...): keep the argument list on the word
				g, n, err := psLexGroup(s[i:])
				if err != nil {
					return tok, 0, err
				}
				b.WriteString(g.text)
				subs = append(subs, g.inner)
				tok.literal = false
				i += n
				continue
			}
			break
		}
		switch {
		case c == '\'' || c == '"':
			str, n, err := psLexString(s[i:])
			if err != nil {
				return tok, 0, err
			}
			b.WriteString(str.value)
			tok.literal = tok.literal && str.literal
			tok.quoted = true
			if str.inner != "" {
				subs = append(subs, str.inner)
			}
			i += n
		case c == '`' && i+1 < len(s):
			b.WriteByte(s[i+1])
			i += 2
		case c == '$':
			n := psVarLen(s[i:])
			b.WriteString(s[i : i+n])
			tok.literal = false
			i += n
		default:
			b.WriteByte(c)
			i++
		}
	}
	tok.text, tok.value = s[:i], b.String()
	tok.inner = strings.Join(subs, ";")
	if i == 0 {
		return tok, 0, fmt.Errorf("unexpected %q", s[0])
	}
	return tok, i, nil
}

// psLexString reads '...' (literal, ” escapes a quote), "..." (expandable:
// variables and $(...) make it unknown; the subexpressions are returned in
// inner) and the here-string forms @'...'@ and @"..."@.
func psLexString(s string) (psToken, int, error) {
	q := s[0]
	tok := psToken{kind: psWord, literal: true}
	var b strings.Builder
	var subs []string
	i := 1
	for i < len(s) {
		c := s[i]
		switch {
		case c == q && q == '\'' && i+1 < len(s) && s[i+1] == '\'':
			b.WriteByte('\'')
			i += 2
		case c == q:
			tok.value, tok.inner = b.String(), strings.Join(subs, ";")
			return tok, i + 1, nil
		case q == '"' && c == '`' && i+1 < len(s):
			b.WriteByte(psEscape(s[i+1]))
			i += 2
		case q == '"' && strings.HasPrefix(s[i:], "$("):
			g, n, err := psLexGroup(s[i:])
			if err != nil {
				return tok, 0, err
			}
			subs = append(subs, g.inner)
			b.WriteString(g.text)
			tok.literal = false
			i += n
		case q == '"' && c == '$' && psVarLen(s[i:]) > 1:
			n := psVarLen(s[i:])
			b.WriteString(s[i : i+n])
			tok.literal = false
			i += n
		default:
			b.WriteByte(c)
			i++
		}
	}
	return tok, 0, fmt.Errorf("unterminated string")
}

func psEscape(c byte) byte {
	switch c {
	case 'n':
		return '\n'
	case 't':
		return '\t'
	case '0':
		return 0
	}
	return c
}

// psVarLen measures $name, $env:NAME, ${any name} or a lone "$".
func psVarLen(s string) int {
	if strings.HasPrefix(s, "${") {
		if end := strings.IndexByte(s, '}'); end > 0 {
			return end + 1
		}
		return len(s)
	}
	i := 1
	for i < len(s) {
		c := s[i]
		if c == ':' || c == '_' || c == '?' || (c >= '0' && c <= '9') || (c|0x20 >= 'a' && c|0x20 <= 'z') {
			i++
			continue
		}
		break
	}
	return i
}
