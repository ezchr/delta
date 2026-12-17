package jsonui

import (
	"fmt"
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Binding and variable expressions as the game parses them. Operators * + - / < = >, and, or,
// not; precedence from low: and/or, comparisons, + -, * /; unary not and - bind tightest. Number
// literals are read as whole numbers first ("0.5" reads 0, ".5" reads 0.5). String - string
// removes every occurrence; string - number is the string; "abc" + 0 joins; x / 0 is x. Every
// string result is read again as a token: a number-looking one becomes a number, "true"/"false"
// a bool, "#x" a property. A missing #prop is null (0, false, ""). Values are nil (null), bool,
// float64, string, []any and map[string]any.

type token struct {
	kind string // num, str, name, word, op
	s    string
	f    float64
}

func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

var exprTokCache = map[string][]token{}

func tokens(src string) []token {
	if t, ok := exprTokCache[src]; ok {
		return t
	}
	var out []token
	rs := []rune(src)
	n := len(rs)
	pos := 0
	for pos < n {
		for pos < n && unicode.IsSpace(rs[pos]) {
			pos++
		}
		if pos >= n {
			break
		}
		matched := false
		for _, w := range []string{"not", "and", "or", "true", "false"} {
			wl := len(w)
			if pos+wl <= n && string(rs[pos:pos+wl]) == w && (pos+wl == n || !isWord(rs[pos+wl])) {
				out = append(out, token{kind: "word", s: w})
				pos += wl
				matched = true
				break
			}
		}
		if matched {
			continue
		}
		c := rs[pos]
		switch {
		case c >= '0' && c <= '9' || (c == '.' && pos+1 < n && rs[pos+1] >= '0' && rs[pos+1] <= '9'):
			j := pos
			if c == '.' {
				j++
				for j < n && rs[j] >= '0' && rs[j] <= '9' {
					j++
				}
				f, _ := strconv.ParseFloat(string(rs[pos:j]), 64)
				out = append(out, token{kind: "num", f: f})
			} else {
				for j < n && rs[j] >= '0' && rs[j] <= '9' {
					j++
				}
				f, _ := strconv.ParseFloat(string(rs[pos:j]), 64)
				if j < n && rs[j] == '.' {
					j++
					for j < n && rs[j] >= '0' && rs[j] <= '9' {
						j++
					}
				}
				out = append(out, token{kind: "num", f: f})
			}
			pos = j
		case c == '\'' && strings.ContainsRune(string(rs[pos+1:]), '\''):
			j := pos + 1
			for rs[j] != '\'' {
				j++
			}
			out = append(out, token{kind: "str", s: string(rs[pos+1 : j])})
			pos = j + 1
		case (c == '#' || c == '$') && pos+1 < n && (isWord(rs[pos+1]) || (c == '#' && rs[pos+1] == '.') || (c == '$' && rs[pos+1] == '|')):
			j := pos + 1
			for j < n && (isWord(rs[j]) || (c == '#' && rs[j] == '.') || (c == '$' && rs[j] == '|')) {
				j++
			}
			out = append(out, token{kind: "name", s: string(rs[pos:j])})
			pos = j
		case !strings.ContainsRune("()*+/<=>'#$%-", c) && !unicode.IsSpace(c):
			j := pos + 1
			for j < n && !unicode.IsSpace(rs[j]) && !strings.ContainsRune("()*+/<=>'-", rs[j]) {
				j++
			}
			out = append(out, token{kind: "str", s: string(rs[pos:j])})
			pos = j
		default:
			out = append(out, token{kind: "op", s: string(c)})
			pos++
		}
	}
	if len(exprTokCache) > 20000 {
		exprTokCache = map[string][]token{}
	}
	exprTokCache[src] = out
	return out
}

var (
	reInt   = regexp.MustCompile(`^-?\d+$`)
	reFloat = regexp.MustCompile(`^-?(\d+\.\d*|\.\d+)$`)
	reProp  = regexp.MustCompile(`^#[\w.]+$`)
	reFmt   = regexp.MustCompile(`^%\.(\d+)s$`)
)

// Lookup gives a property's (or variable's) value; nil when it has none.
type Lookup func(name string) any

func reread(v any, look Lookup) any {
	s, ok := v.(string)
	if !ok {
		return v
	}
	t := strings.TrimSpace(s)
	switch {
	case reInt.MatchString(t):
		f, _ := strconv.ParseFloat(t, 64)
		return f
	case reFloat.MatchString(t):
		f, _ := strconv.ParseFloat(t, 64)
		return f
	case t == "true":
		return true
	case t == "false":
		return false
	case strings.HasPrefix(t, "#") && look != nil && reProp.MatchString(t):
		return look(t)
	}
	return v
}

// Truthy is a value as a condition.
func Truthy(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case string:
		return t != "" && t != "false"
	case bool:
		return t
	case float64:
		return t != 0
	case int:
		return t != 0
	case []any:
		return len(t) > 0
	case map[string]any:
		return len(t) > 0
	}
	return true
}

// Num is a value as a number.
func Num(v any) float64 {
	switch t := v.(type) {
	case nil:
		return 0
	case bool:
		if t {
			return 1
		}
		return 0
	case float64:
		return t
	case int:
		return float64(t)
	case string:
		s := strings.TrimSpace(t)
		if i, err := strconv.ParseInt(strings.ReplaceAll(s, "_", ""), 10, 64); err == nil {
			return float64(i)
		}
		if f, err := strconv.ParseFloat(s, 64); err == nil && !strings.ContainsAny(s, "xXpP") {
			return f
		}
	}
	return 0
}

// Text is a value as text.
func Text(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case bool:
		if t {
			return "true"
		}
		return "false"
	case float64:
		if t == math.Trunc(t) && math.Abs(t) < 1e16 {
			return strconv.FormatInt(int64(t), 10)
		}
		return strconv.FormatFloat(t, 'g', -1, 64)
	case int:
		return strconv.Itoa(t)
	case string:
		return t
	}
	return fmt.Sprint(v)
}

var prec = map[string]int{"or": 1, "and": 1, "=": 2, "<": 2, ">": 2, "+": 3, "-": 3, "*": 4, "/": 4}

type parser struct {
	t    []token
	i    int
	look Lookup
}

func (p *parser) peek() (token, bool) {
	if p.i < len(p.t) {
		return p.t[p.i], true
	}
	return token{}, false
}

func (p *parser) take() (token, bool) {
	t, ok := p.peek()
	p.i++
	return t, ok
}

func (p *parser) atom() any {
	t, ok := p.take()
	if !ok {
		return nil
	}
	switch {
	case t.kind == "op" && t.s == "(":
		r := p.expr(0)
		if n, ok := p.peek(); ok && n.kind == "op" && n.s == ")" {
			p.take()
		}
		return r
	case t.kind == "word" && t.s == "not":
		return !Truthy(p.atom())
	case t.kind == "word" && (t.s == "true" || t.s == "false"):
		return t.s == "true"
	case t.kind == "num":
		return t.f
	case t.kind == "str":
		return t.s
	case t.kind == "name":
		if p.look != nil {
			return p.look(t.s)
		}
		return nil
	case t.kind == "op" && t.s == "-":
		return -Num(p.atom())
	case t.kind == "op":
		return 0.0 // an invalid expression gives 0
	}
	return nil
}

func (p *parser) expr(minp int) any {
	left := p.atom()
	for {
		t, ok := p.peek()
		if !ok || (t.kind != "op" && t.kind != "word") {
			return left
		}
		pr, ok := prec[t.s]
		if !ok || pr < minp {
			return left
		}
		p.take()
		right := p.expr(pr + 1)
		left = apply(t.s, left, right, p.look)
	}
}

func apply(op string, a, b any, look Lookup) any {
	_, as := a.(string)
	_, bs := b.(string)
	switch op {
	case "and":
		return Truthy(a) && Truthy(b)
	case "or":
		return Truthy(a) || Truthy(b)
	case "=":
		if as || bs {
			if (as && bs) || a == nil || b == nil {
				return Text(a) == Text(b)
			}
			return false
		}
		return Num(a) == Num(b)
	case "<":
		return Num(a) < Num(b)
	case ">":
		return Num(a) > Num(b)
	case "+":
		if as || bs {
			return reread(Text(a)+Text(b), look)
		}
		return Num(a) + Num(b)
	case "-":
		if as && bs {
			if b.(string) == "" {
				return reread(a, look)
			}
			return reread(strings.ReplaceAll(a.(string), b.(string), ""), look)
		}
		if as {
			return a
		}
		return Num(a) - Num(b)
	case "*":
		if as {
			if m := reFmt.FindStringSubmatch(a.(string)); m != nil {
				n, _ := strconv.Atoi(m[1])
				s := Text(b)
				if n < len(s) {
					s = strings.ToValidUTF8(s[:n], "")
					for len(s) > 0 && !validTail(s) {
						s = s[:len(s)-1]
					}
				}
				return reread(s, look)
			}
		}
		return Num(a) * Num(b)
	case "/":
		d := Num(b)
		if d == 0 {
			return Num(a)
		}
		return Num(a) / d
	}
	return nil
}

func validTail(s string) bool { return strings.ToValidUTF8(s, "\x00") == s }

// Eval evaluates an expression.
func Eval(src string, look Lookup) any {
	p := &parser{t: tokens(src), look: look}
	return p.expr(0)
}

// NamesIn lists the #properties an expression reads.
func NamesIn(src string) []string {
	var out []string
	for _, t := range tokens(src) {
		if t.kind == "name" && strings.HasPrefix(t.s, "#") {
			out = append(out, t.s)
		}
	}
	return out
}

func jsonEqual(a, b any) bool { return reflect.DeepEqual(a, b) }
