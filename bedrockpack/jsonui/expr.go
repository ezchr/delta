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
	dec  bool // a float token (".5"); digit-prefixed numbers are whole
}

// decimal is a float value inside an expression. The game keeps ints and floats apart
// (ExprToken): int op int stays an int (so / truncates), anything with a float is a float. Bag
// values that are whole numbers count as ints, others as floats. Eval hands back float64.
type decimal float64

func isDec(v any) bool {
	switch t := v.(type) {
	case decimal:
		return true
	case float64:
		return t != math.Trunc(t)
	}
	return false
}

func isWord(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

var exprTokCache = map[string][]token{}

// tokens splits an expression as UIEval::evalExpression does: ( and ) group, the one-character
// operators * + - / < = > stand alone, '...' and "..." are strings, and every other run of
// characters up to a space, $, a bracket or an operator is one word, classified by
// ExprToken::createStringToken: and/or/not are operators, a leading # makes a property, a digit
// prefix is a whole number ("64x" reads 64, "0.5" reads 0), ".5" is a float, true/false a bool,
// anything else a plain string. $name|default stays a name for the caller's scope.
func tokens(src string) []token {
	if t, ok := exprTokCache[src]; ok {
		return t
	}
	var out []token
	rs := []rune(src)
	n := len(rs)
	end := func(r rune) bool {
		return unicode.IsSpace(r) || r == '$' || r == '(' || r == ')' || strings.ContainsRune("*+-/<=>", r)
	}
	pos := 0
	for pos < n {
		c := rs[pos]
		if unicode.IsSpace(c) {
			pos++
			continue
		}
		switch {
		case c == '(' || c == ')' || strings.ContainsRune("*+-/<=>", c):
			out = append(out, token{kind: "op", s: string(c)})
			pos++
		case c == '\'' || c == '"':
			j := pos + 1
			for j < n && rs[j] != c {
				j++
			}
			// An unterminated string logs "Unterminated string in expression" in the game; the
			// rest of the expression is read as the string here.
			out = append(out, token{kind: "str", s: string(rs[pos+1 : j])})
			pos = j + 1
		case c == '$':
			j := pos + 1
			for j < n && !end(rs[j]) {
				j++
			}
			out = append(out, token{kind: "name", s: string(rs[pos:j])})
			pos = j
		default:
			j := pos
			for j < n && !end(rs[j]) {
				j++
			}
			out = append(out, wordToken(string(rs[pos:j])))
			pos = j
		}
	}
	if len(exprTokCache) > 20000 {
		exprTokCache = map[string][]token{}
	}
	exprTokCache[src] = out
	return out
}

// wordToken classifies an unquoted word (ExprToken::createStringToken).
func wordToken(w string) token {
	switch w {
	case "and", "or", "not", "true", "false":
		return token{kind: "word", s: w}
	}
	if strings.HasPrefix(w, "#") && len(w) > 1 {
		return token{kind: "name", s: w}
	}
	if w[0] >= '0' && w[0] <= '9' {
		j := 0
		for j < len(w) && w[j] >= '0' && w[j] <= '9' {
			j++
		}
		f, _ := strconv.ParseFloat(w[:j], 64)
		return token{kind: "num", f: f}
	}
	if w[0] == '.' && len(w) > 1 && w[1] >= '0' && w[1] <= '9' {
		j := 1
		for j < len(w) && (w[j] >= '0' && w[j] <= '9') {
			j++
		}
		f, _ := strconv.ParseFloat(w[:j], 64)
		return token{kind: "num", f: f, dec: true}
	}
	return token{kind: "str", s: w}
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
	case decimal:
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
	case decimal:
		return float64(t)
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
	case decimal:
		return Text(float64(t))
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
		if t.dec {
			return decimal(t.f)
		}
		return t.f
	case t.kind == "str":
		return t.s
	case t.kind == "name":
		if p.look != nil {
			return p.look(t.s)
		}
		return nil
	case t.kind == "op" && t.s == "-":
		v := p.atom()
		if isDec(v) {
			return decimal(-Num(v))
		}
		return -Num(v)
	case t.kind == "op" && t.s == "+":
		return p.atom()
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
		// UiExpression reducer: strings compare as bytes, a bool compares as bool, else as
		// numbers; a string against a number is equal only when both are falsy.
		_, ab := a.(bool)
		_, bb := b.(bool)
		switch {
		case as && bs:
			return a.(string) == b.(string)
		case ab || bb:
			return Truthy(a) == Truthy(b)
		case (as || bs) && (a == nil || b == nil):
			return Text(a) == Text(b)
		case as || bs:
			return !Truthy(a) && !Truthy(b)
		}
		return Num(a) == Num(b)
	case "<":
		if as && bs {
			return a.(string) < b.(string)
		}
		return Num(a) < Num(b)
	case ">":
		if as && bs {
			return a.(string) > b.(string)
		}
		return Num(a) > Num(b)
	case "+":
		if as || bs {
			return reread(Text(a)+Text(b), look)
		}
		return numOut(Num(a)+Num(b), a, b)
	case "-":
		if as && bs {
			if b.(string) == "" {
				return reread(a, look)
			}
			return reread(strings.ReplaceAll(a.(string), b.(string), ""), look)
		}
		if as || bs {
			return a // string - number is the string, number - string the number
		}
		return numOut(Num(a)-Num(b), a, b)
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
			return b // any other string on the left gives the right side
		}
		if bs {
			return a
		}
		return numOut(Num(a)*Num(b), a, b)
	case "/":
		d := Num(b)
		if d == 0 {
			return a
		}
		if !isDec(a) && !isDec(b) {
			return math.Trunc(Num(a) / d) // int / int truncates
		}
		return decimal(Num(a) / d)
	}
	return nil
}

// numOut is a numeric result: a float when either side was one.
func numOut(v float64, a, b any) any {
	if isDec(a) || isDec(b) {
		return decimal(v)
	}
	return v
}

func validTail(s string) bool { return strings.ToValidUTF8(s, "\x00") == s }

// Eval evaluates an expression.
func Eval(src string, look Lookup) any {
	p := &parser{t: tokens(src), look: look}
	v := p.expr(0)
	for p.i < len(p.t) && p.t[p.i].kind == "op" && p.t[p.i].s == ")" {
		p.i++ // a stray ")" is not reported
	}
	if p.i < len(p.t) {
		// UiExpression::evaluate: not exactly one value left -> "Invalid expression", null.
		return nil
	}
	if d, ok := v.(decimal); ok {
		return float64(d)
	}
	return v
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
