package anim

import "testing"

func TestSameFileNameInTwoPacks(t *testing.T) {
	l := NewLibrary()
	l.AddFile("animations/mob.json", []byte(`{"animations":{"animation.cow.walk":{},"animation.both":{"loop":false}}}`))
	l.AddFile("animations/mob.json", []byte(`{"animations":{"animation.pig.walk":{},"animation.both":{"loop":true}}}`))
	for _, id := range []string{"animation.cow.walk", "animation.pig.walk"} {
		if _, ok := l.get(id, parsed{}); !ok {
			t.Errorf("%s is gone", id)
		}
	}
	if raw, _ := l.get("animation.both", parsed{}); string(raw) != `{"loop":true}` {
		t.Errorf("the later file does not win: %s", raw)
	}
}
