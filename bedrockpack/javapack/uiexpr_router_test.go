package javapack

import "testing"

// TestRouterFold: the kit's router adds up (found * index) over properties that hold "true" or
// "false", starting from one no binding set, and names the property bag entry with it.
func TestRouterFold(t *testing.T) {
	vars := map[string]string{"#jk_f1": "false", "#jk_f2": "true"}
	s1, _ := evalUI("(#jk_f1 * 1)", vars)
	vars["#jk_s1"] = s1.str()
	s2, _ := evalUI("(#jk_s1 + (#jk_f2 * 2))", vars)
	vars["#jk_s2"] = s2.str()
	if s2.str() != "2" {
		t.Fatalf("fold = %q", s2.str())
	}
	if _, err := evalUI("('#jk_r' + (#jk_t0 + #jk_s2))", vars); err != errUnknown {
		t.Errorf("an unset property is not unknown: %v", err)
	}
	if v, _ := evalUILax("('#jk_r' + (#jk_t0 + #jk_s2))", vars); v.str() != "#jk_r2" {
		t.Errorf("lax = %q", v.str())
	}
}
