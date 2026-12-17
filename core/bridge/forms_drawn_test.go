package bridge

import (
	"encoding/json"
	"testing"
)

// A drawn custom form's values, changed as clicks change them, answer the form in element order.
func TestDrawnCustomAnswer(t *testing.T) {
	var bf bedrockForm
	err := json.Unmarshal([]byte(`{"type":"custom_form","title":"T","content":[
		{"type":"label","text":"hi"},
		{"type":"toggle","text":"a","default":true},
		{"type":"slider","text":"b","min":0,"max":10,"step":2,"default":4},
		{"type":"step_slider","text":"c","steps":["x","y","z"],"default":1},
		{"type":"dropdown","text":"d","options":["p","q"],"default":5},
		{"type":"input","text":"e","placeholder":"type","default":"old"}]}`), &bf)
	if err != nil {
		t.Fatal(err)
	}
	es := customElements(&bf)
	if !es[1].On || es[2].Value != 4 || es[3].Index != 1 || es[4].Index != 1 || es[5].Input != "old" || es[5].Placeholder != "type" {
		t.Fatalf("first values %+v", es)
	}
	resp, _ := formResponse(&bf, -1, customValues(es))
	if string(resp) != `[null,true,4,1,1,"old"]` {
		t.Errorf("untouched answer %s", resp)
	}
	es[1].On = false
	es[2].Value = es[2].StepValue(5)
	es[3].Index = 2
	es[4].Index = 0
	es[5].Input = "new"
	resp, _ = formResponse(&bf, -1, customValues(es))
	if string(resp) != `[null,false,10,2,0,"new"]` {
		t.Errorf("answer %s", resp)
	}
}
