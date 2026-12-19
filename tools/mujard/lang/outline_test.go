package lang

import (
	"strings"
	"testing"
)

func TestOutlineListsTopLevelParts(t *testing.T) {
	src := "# a night light\nboard uno\n\nconst DARK = 30 %\nled = pin 13 as output\nlight = analog A0\nvar count = 0\n\nfn blink(times: int):\n    led.toggle()\n\nevery 500 ms:\n    led.toggle()\n\nat start:\n    count = 0\n\ntest \"blinks\":\n    advance(600 ms)\n"
	got := Outline(src)
	want := []struct {
		kind, name string
		line       int
	}{
		{"board", "uno", 2}, {"const", "DARK", 4}, {"device", "led", 5}, {"device", "light", 6}, {"var", "count", 7},
		{"fn", "blink", 9}, {"event", "every 500 ms", 12}, {"event", "at start", 15}, {"test", "blinks", 18},
	}
	if len(got) != len(want) {
		t.Fatalf("got %d items %+v, want %d", len(got), got, len(want))
	}
	for i, w := range want {
		if got[i].Kind != w.kind || got[i].Name != w.name || got[i].Line != w.line {
			t.Errorf("item %d = %+v, want %s %q line %d", i, got[i], w.kind, w.name, w.line)
		}
	}
	if !strings.Contains(got[2].Detail, "13") || !strings.Contains(got[2].Detail, "output") {
		t.Errorf("device detail = %q", got[2].Detail)
	}
}

func TestOutlineNeverFails(t *testing.T) {
	if got := Outline(""); got == nil {
		t.Fatal("empty source must give an empty list, not nil")
	}
	// A broken line: what parsed before it still shows (or nothing at all) - never a panic.
	_ = Outline("board uno\nled = pin 13 as output\nevery :\n")
}

func TestCompileModulesGeneratesTheProgram(t *testing.T) {
	sk, diags := CompileModules("board uno\n\nimport blinker\n\nevery 1 s:\n    blinker.go()\n", "sketch.muj",
		map[string]string{"blinker.muj": "led = pin 13 as output\n\nfn go():\n    led.toggle()\n"})
	if sk == nil {
		t.Fatalf("no sketch: %v", diags)
	}
	if !strings.Contains(sk.Files["mujard_program.cpp"]+sk.Files["sketch.ino"], "toggle") {
		t.Errorf("the generated program should contain the module's code")
	}
	if sk, _ := CompileModules("board uno\nled = pin 99 as output\n", "sketch.muj", nil); sk != nil {
		t.Errorf("a program with errors must not generate")
	}
}
