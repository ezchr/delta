package jsonui

import "testing"

func TestExprGameRules(t *testing.T) {
	bag := map[string]any{"#t": "64x Coal", "#n": 5.0, "#s": "abc", "#e": "", "#b": true, "#form-button": "no"}
	look := func(k string) any { return bag[k] }
	cases := []struct {
		src  string
		want any
	}{
		{"64x", 64.0},                     // digit prefix reads as a whole number
		{"0.5", 0.0},                      // whole number first
		{".5", 0.5},                       // only .5 reaches the float reader
		{`"quoted text"`, "quoted text"},  // double quotes are strings too
		{"#t - 'x Coal'", 64.0},           // string results are read again
		{"#s + 0", "abc0"},                // string + number joins
		{"#n - #s", 5.0},                  // number - string is the number
		{"#s - 1", "abc"},                 // string - number is the string
		{"'abc' * 'xyz'", "xyz"},          // other string on the left gives the right side
		{"'%.2s' * #s", "ab"},             // %.Ns cuts
		{"#n * 'x'", 5.0},                 // number * string is the number
		{"7 / 2", 3.0},                    // whole numbers divide as ints
		{"7 / 0", 7.0},                    // x / 0 is x
		{"#e = 0", true},                  // string vs number: equal when both falsy
		{"#s = 1", false},                 //
		{"#b = 1", true},                  // a bool compares as bool
		{"'b' > 'a'", true},               // strings compare by text
		{"+3", 3.0},                       // unary plus
		{"not #b = 0", true},              // not binds tighter than =
		{"1 + 2 * 3", 7.0},                // precedence
		{"#form-button", nil},             // "#form" - "button": #form is missing (null) - string = null
	}
	for _, c := range cases {
		if got := Eval(c.src, look); got != c.want {
			t.Errorf("%s = %#v, want %#v", c.src, got, c.want)
		}
	}
}

func TestExprIntsAndFloats(t *testing.T) {
	bag := map[string]any{"#h": 1.5, "#w": 7.0}
	look := func(k string) any { return bag[k] }
	cases := []struct {
		src  string
		want any
	}{
		{"7 / 2", 3.0},          // int / int truncates
		{".5 * 4 / 8", 0.25},    // a float stays a float through the chain
		{"#w / 2", 3.0},         // a whole bag number is an int
		{"#h * 2 / 4", 0.75},    // a decimal bag number is a float
		{"1 2", nil},            // two values left: invalid, null
		{"(1 + 2))", 3.0},       // a stray ) is not reported
		{"-.5 * 2", -1.0},       //
	}
	for _, c := range cases {
		if got := Eval(c.src, look); got != c.want {
			t.Errorf("%s = %#v, want %#v", c.src, got, c.want)
		}
	}
}
