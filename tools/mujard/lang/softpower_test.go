package lang

import (
	"os"
	"strings"
	"testing"
)

// TestSoftpower: the laptop-style power switch (spec 10.4). The sample's own tests run on the PC against the
// simulated board: a short press doesn't fire, a hold fires 'on softpower.off' once and switches the
// outputs off before sleep(). The generated sketch carries the runtime object and the deep-sleep call.
func TestSoftpower(t *testing.T) {
	cxx := testCxx(t)
	src, err := os.ReadFile(examplesDir + "/ok/42_softpower.muj")
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range runTests(t, cxx, string(src)) {
		if !r.Passed {
			t.Errorf("42_softpower.muj %q (line %d) failed: %s (line %d)\n%s", r.Name, r.Line, r.Message, r.FailLine, r.Output)
		}
	}

	sk, diags := Compile(string(src), "42_softpower.muj")
	if e := FirstError(diags); e != nil {
		t.Fatalf("the sample doesn't compile: %v", e)
	}
	cpp := sk.Files["mujard_program.cpp"]
	for _, want := range []string{
		`#include "mujard_softpower.h"`,
		"mujard::softpower_rt.watch(&power_btn)",
		"mujard::softpower_rt.hold_time = ((mujard::Time)500000LL)",
		"if (mujard::softpower_rt.off())",
		"backlight.off(); buzzer.off();",
		"mujard::softpower_rt.sleep(((mujard::Time)0LL))",
	} {
		if !strings.Contains(cpp, want) {
			t.Errorf("missing %q in\n%s", want, cpp)
		}
	}
	if strings.Count(cpp, "backlight.off()") != 1 {
		t.Errorf("outputs must be switched off exactly once before sleep:\n%s", cpp)
	}
	if sk.Files["mujard_softpower.h"] == "" {
		t.Error("the sketch must carry mujard_softpower.h")
	}
}

// TestSoftpowerWarnings: the board's wake rules are warnings, never silent fakes (spec 10.4).
func TestSoftpowerWarnings(t *testing.T) {
	prog := func(board, pin string) string {
		return "board " + board + "\nuse mujard.softpower\n" +
			"btn = pin " + pin + " as input pullup\n" +
			"at start:\n    softpower.watch(btn)\n" +
			"on softpower.off:\n    softpower.sleep()\n"
	}
	for _, tc := range []struct {
		name, src, code string
	}{
		{"esp32 RTC pin is fine", prog("esp32", "14"), ""},
		{"esp32 non-RTC pin warns", prog("esp32", "18"), "W624"},
		{"avr interrupt pin is fine", prog("uno", "2"), ""},
		{"avr non-interrupt pin warns", prog("uno", "4"), "W624"},
		{"esp8266 can't wake on a pin", prog("esp8266", "0"), "W625"},
		{"rp2040 restarts instead", prog("pico", "0"), "W625"},
	} {
		d := check(t, tc.src)
		if tc.code == "" {
			if e := FirstError(d); e != nil {
				t.Errorf("%s: unexpected %s", tc.name, e)
			}
			for _, w := range d {
				if w.Code == "W624" || w.Code == "W625" || w.Code == "W626" {
					t.Errorf("%s: unexpected %s", tc.name, w)
				}
			}
		} else if !hasDiag(d, tc.code) {
			t.Errorf("%s: want %s, got %v", tc.name, tc.code, d)
		}
	}

	// 'on softpower.off' without a watch never fires
	d := check(t, "board esp32\nuse mujard.softpower\non softpower.off:\n    print 1\n")
	if !hasDiag(d, "W626") {
		t.Errorf("off without watch: want W626, got %v", d)
	}
	// sleep_mode is read-only
	d = check(t, "board esp32\nuse mujard.softpower\nat start:\n    softpower.sleep_mode = \"x\"\n")
	if e := FirstError(d); e == nil || e.Code != "C306" {
		t.Errorf("sleep_mode assignment: want C306, got %v", d)
	}
	// watch wants an input device
	d = check(t, "board esp32\nuse mujard.softpower\nled = pin 4 as output\nat start:\n    softpower.watch(led)\n")
	if e := FirstError(d); e == nil || e.Code != "C303" {
		t.Errorf("watch(output): want C303, got %v", d)
	}
}

// TestPowerWakeLevel: wake_on lowers to the pin's wake LEVEL (HIGH/LOW), which is what the runtime's
// power_sleep/power_deep_sleep take - ESP32's level-triggered wakeup and AVR's edge translation both
// read it (spec 6.10).
func TestPowerWakeLevel(t *testing.T) {
	for _, tc := range []struct {
		board, opts, event, want string
	}{
		{"esp32", "pullup", "pressed", "LOW"},   // a pullup button pulls the wire LOW when pressed
		{"esp32", "pullup", "released", "HIGH"}, // and back HIGH on release
		{"esp32", "", "pressed", "HIGH"},        // no pull: pressed reads HIGH
		{"esp32", "pullup inverted", "pressed", "HIGH"},
		{"uno", "pullup", "pressed", "LOW"},
	} {
		src := "board " + tc.board + "\nuse mujard.softpower\n" +
			"btn = pin 2 as input " + tc.opts + "\n" +
			"every 1 s:\n    power.deep_sleep(0 s, wake_on: btn." + tc.event + ")\n"
		sk, diags := Compile(src, "p.muj")
		if e := FirstError(diags); e != nil {
			t.Fatalf("%s %s %s: %v", tc.board, tc.opts, tc.event, e)
		}
		want := "mujard::power_deep_sleep(((mujard::Time)0LL), btn.pin(), " + tc.want + ")"
		if !strings.Contains(sk.Files["mujard_program.cpp"], want) {
			t.Errorf("%s %s %s: missing %q", tc.board, tc.opts, tc.event, want)
		}
	}
}

// TestSoftpowerRules: the handoff's constraints, held by the checker - sleeping is not allowed in a fast handler
// (C314: it runs as an interrupt), and the sample stays clean under 'safety strict'.
func TestSoftpowerRules(t *testing.T) {
	d := check(t, "board esp32\nuse mujard.softpower\nbtn = pin 14 as input pullup\n"+
		"at start:\n    softpower.watch(btn)\non btn.pressed fast:\n    softpower.sleep()\n")
	if !hasDiag(d, "C314") {
		t.Errorf("softpower.sleep() in a fast handler: want C314, got %v", d)
	}
	src, err := os.ReadFile(examplesDir + "/ok/42_softpower.muj")
	if err != nil {
		t.Fatal(err)
	}
	strict := strings.Replace(string(src), "board esp32\n", "board esp32\nsafety strict\n", 1)
	for _, w := range check(t, strict) {
		t.Errorf("42_softpower.muj under safety strict: unexpected %s", w)
	}
}

// TestSoftpowerRuntimeWake guards the board-side half of 'until the next press', which no PC test can run
// (spec 6.10): softpower.sleep() passes 0 s, so the ESP32 must not arm a 0 us timer (it would wake the chip
// the instant it slept), AVR must keep sleeping while t is 0 and a wake pin is armed, AVR's LOW wake must be
// the LOW-level interrupt (FALLING needs the I/O clock power-down stops - it never wakes an Uno), and a pin
// that can't wake the chip gets the timed hour instead of sleeping for good.
func TestSoftpowerRuntimeWake(t *testing.T) {
	read := func(name string) string {
		b, err := runtimeFS.ReadFile("runtime/" + name)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	rt, sp := read("mujard_rt.cpp"), read("mujard_softpower.h")
	for _, want := range []string{
		"if (t > 0 || !pinArmed) esp_sleep_enable_timer_wakeup(",
		"bool untilWake = want == 0 && ip >= 0;",
		"attachInterrupt((uint8_t)ip, wakeIsr, mode == LOW ? LOW :",
		"bool power_wake_capable(int8_t pin)",
	} {
		if !strings.Contains(rt, want) {
			t.Errorf("mujard_rt.cpp lost %q", want)
		}
	}
	if strings.Contains(rt, "mode == LOW ? FALLING") {
		t.Error("mujard_rt.cpp: a LOW wake must not be a FALLING interrupt on AVR")
	}
	if !strings.Contains(sp, "if (t <= 0 && !power_wake_capable(p)) t = 3600000000LL;") {
		t.Error("mujard_softpower.h: a pin that can't wake must fall back to the timed hour")
	}
}
