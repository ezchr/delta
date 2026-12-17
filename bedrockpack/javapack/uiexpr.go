package javapack

import (
	"errors"
	"math"
	"strconv"
	"strings"
)

// JSON UI binding expressions, the part layouts use to cut a form's text apart and to decide what
// shows:
//
//	'%.16s' * #form_text        the first 16 bytes
//	a - b                       a without b (how a prefix is cut off, and how "holds b" is tested:
//	                            (a - b) = a is false when a holds b)
//	a + b                       joined
//	a = b                       equal
//	not x, x and y, x or y
//
// Operators have no precedence here: layouts bracket everything, and what is left is read left
// to right. A variable the caller does not give makes the whole expression unknown (errUnknown).

var errUnknown = errors.New("unknown variable")

type uiValue struct {
	s      string
	b      bool
	isBool bool
	quoted bool // a 'string' literal: never a number
}

// num is the value as a number, when it is one (a quoted literal is not).
func (v uiValue) num() (float64, bool) {
	if v.isBool || v.quoted {
		return 0, false
	}
	f, err := strconv.ParseFloat(strings.TrimSpace(v.s), 64)
	return f, err == nil
}

func numValue(f float64) uiValue {
	if f == math.Trunc(f) && math.Abs(f) < 1e15 {
		return uiValue{s: strconv.FormatInt(int64(f), 10)}
	}
	return uiValue{s: strconv.FormatFloat(f, 'f', -1, 64)}
}

// test is the value as a test's result: a bool, or the text "true" or "false" a property holds.
func (v uiValue) test() (bool, bool) {
	if v.isBool {
		return v.b, true
	}
	if !v.quoted && (v.s == "true" || v.s == "false") {
		return v.s == "true", true
	}
	return false, false
}

func boolNum(b bool) float64 {
	if b {
		return 1
	}
	return 0
}

func (v uiValue) truth() bool {
	if v.isBool {
		return v.b
	}
	return v.s != "" && v.s != "false"
}

func (v uiValue) str() string {
	if v.isBool {
		return strconv.FormatBool(v.b)
	}
	return v.s
}

type uiParser struct {
	src  string
	pos  int
	vars map[string]string
	lax  bool // a name not given is ""
}

// evalUI evaluates a binding expression with the given variables ("#form_text" -> its value).
func evalUI(expr string, vars map[string]string) (uiValue, error) {
	return evalUIOn(expr, vars, false)
}

// evalUILax is evalUI with a name the caller does not give read as "", as the client reads a
// property no binding set.
func evalUILax(expr string, vars map[string]string) (uiValue, error) {
	return evalUIOn(expr, vars, true)
}

func evalUIOn(expr string, vars map[string]string, lax bool) (uiValue, error) {
	p := &uiParser{src: expr, vars: vars, lax: lax}
	v, err := p.expr()
	if err != nil {
		return uiValue{}, err
	}
	p.space()
	if p.pos < len(p.src) {
		return uiValue{}, errors.New("unexpected " + p.src[p.pos:])
	}
	return v, nil
}

func (p *uiParser) space() {
	for p.pos < len(p.src) && (p.src[p.pos] == ' ' || p.src[p.pos] == '\t' || p.src[p.pos] == '\n') {
		p.pos++
	}
}

func (p *uiParser) word() string {
	p.space()
	i := p.pos
	for i < len(p.src) && (p.src[i] >= 'a' && p.src[i] <= 'z') {
		i++
	}
	return p.src[p.pos:i]
}

func (p *uiParser) expr() (uiValue, error) {
	left, err := p.unary()
	if err != nil {
		return left, err
	}
	for {
		p.space()
		if p.pos >= len(p.src) || p.src[p.pos] == ')' {
			return left, nil
		}
		op := ""
		switch c := p.src[p.pos]; c {
		case '+', '-', '*', '=', '/', '%':
			op = string(c)
			p.pos++
		case '<', '>':
			op = string(c)
			p.pos++
			if p.pos < len(p.src) && p.src[p.pos] == '=' {
				op += "="
				p.pos++
			}
		default:
			op = p.word()
			if op != "and" && op != "or" {
				return left, errors.New("unexpected " + p.src[p.pos:])
			}
			p.pos += len(op)
		}
		right, err := p.unary()
		if err != nil {
			return left, err
		}
		ln, lok := left.num()
		rn, rok := right.num()
		if op == "*" || op == "+" || op == "-" {
			// A test in arithmetic is 1 or 0 (the kit's router adds up (found * index)).
			lb, lt := left.test()
			rb, rt := right.test()
			if lt && (rok || rt) {
				ln, lok = boolNum(lb), true
			}
			if rt && (lok || lt) {
				rn, rok = boolNum(rb), true
			}
		}
		if lok && rok {
			// Two numbers: arithmetic and comparison.
			switch op {
			case "+":
				left = numValue(ln + rn)
				continue
			case "-":
				left = numValue(ln - rn)
				continue
			case "*":
				left = numValue(ln * rn)
				continue
			case "/":
				if rn != 0 {
					left = numValue(ln / rn)
				}
				continue
			case "%":
				if rn != 0 {
					left = numValue(math.Mod(ln, rn))
				}
				continue
			case "<", ">", "<=", ">=":
				b := map[string]bool{"<": ln < rn, ">": ln > rn, "<=": ln <= rn, ">=": ln >= rn}[op]
				left = uiValue{b: b, isBool: true}
				continue
			case "=":
				left = uiValue{b: ln == rn, isBool: true}
				continue
			}
		}
		switch op {
		case "/", "%", "<", ">", "<=", ">=":
			left = uiValue{}
		case "+":
			left = uiValue{s: left.str() + right.str()}
		case "-":
			left = uiValue{s: strings.Replace(left.str(), right.str(), "", 1)}
		case "*":
			left = uiValue{s: formatPrefix(left.str(), right.str())}
		case "=":
			left = uiValue{b: left.str() == right.str(), isBool: true}
		case "and":
			left = uiValue{b: left.truth() && right.truth(), isBool: true}
		case "or":
			left = uiValue{b: left.truth() || right.truth(), isBool: true}
		}
	}
}

// formatPrefix is '%.Ns' * s: the first N bytes of s. Any other format gives s.
func formatPrefix(format, s string) string {
	if strings.HasPrefix(format, "%.") && strings.HasSuffix(format, "s") {
		if n, err := strconv.Atoi(format[2 : len(format)-1]); err == nil && n >= 0 {
			if n < len(s) {
				return s[:n]
			}
			return s
		}
	}
	return s
}

func (p *uiParser) unary() (uiValue, error) {
	p.space()
	if p.pos >= len(p.src) {
		return uiValue{}, errors.New("unexpected end")
	}
	switch c := p.src[p.pos]; {
	case c == '(':
		p.pos++
		v, err := p.expr()
		if err != nil {
			return v, err
		}
		p.space()
		if p.pos >= len(p.src) || p.src[p.pos] != ')' {
			return v, errors.New("missing )")
		}
		p.pos++
		return v, nil
	case c == '\'':
		end := strings.IndexByte(p.src[p.pos+1:], '\'')
		if end < 0 {
			return uiValue{}, errors.New("unclosed string")
		}
		s := p.src[p.pos+1 : p.pos+1+end]
		p.pos += end + 2
		return uiValue{s: s, quoted: true}, nil
	case c == '#' || c == '$':
		i := p.pos + 1
		for i < len(p.src) && (p.src[i] == '_' || p.src[i] >= 'a' && p.src[i] <= 'z' || p.src[i] >= 'A' && p.src[i] <= 'Z' || p.src[i] >= '0' && p.src[i] <= '9') {
			i++
		}
		name := p.src[p.pos:i]
		p.pos = i
		v, ok := p.vars[name]
		if !ok && !p.lax {
			return uiValue{}, errUnknown
		}
		return uiValue{s: v}, nil
	case c >= '0' && c <= '9':
		i := p.pos
		for i < len(p.src) && (p.src[i] >= '0' && p.src[i] <= '9' || p.src[i] == '.') {
			i++
		}
		s := p.src[p.pos:i]
		p.pos = i
		return uiValue{s: s}, nil
	}
	if w := p.word(); w == "not" {
		p.pos += len(w)
		v, err := p.unary()
		return uiValue{b: !v.truth(), isBool: true}, err
	} else if w == "true" || w == "false" {
		p.pos += len(w)
		return uiValue{b: w == "true", isBool: true}, nil
	}
	return uiValue{}, errors.New("unexpected " + p.src[p.pos:])
}
