package lang

import (
	"strings"
	"testing"
)

// TestOtaEvery: 'ota every <time>' (spec Appendix A 107) - a top-level line on a Wi-Fi board that can update itself, once per
// program, with the program on Wi-Fi. It pulls in the board-side updater (runtime/mujard_ota.h) and starts it in setup.
func TestOtaEvery(t *testing.T) {
	codes := func(src string) []string {
		_, diags := CheckSource(src)
		var out []string
		for _, d := range diags {
			out = append(out, d.Code)
		}
		return out
	}
	has := func(list []string, code string) bool {
		for _, c := range list {
			if c == code {
				return true
			}
		}
		return false
	}
	ok := "board esp32\n\nota every 1 h\n\nat start:\n    wifi.connect(secret(\"home_wifi\"))\n"

	f, diags := CheckSource(ok)
	if e := FirstError(diags); e != nil {
		t.Fatalf("a correct ota line: %v", e)
	}
	var d *OtaDecl
	for _, it := range f.Items {
		if o, is := it.(*OtaDecl); is {
			d = o
		}
	}
	if d == nil || d.At.Line != 3 {
		t.Fatalf("the ota line was not parsed as an OtaDecl: %#v", f.Items)
	}
	for _, board := range []string{"esp8266", "picow", "esp32s3"} {
		if c := codes(strings.Replace(ok, "esp32", board, 1)); has(c, "B416") {
			t.Errorf("%s can update over the air, got %v", board, c)
		}
	}
	if c := codes(strings.Replace(ok, "esp32", "uno", 1)); !has(c, "B416") && !has(c, "B412") {
		t.Errorf("an Uno can't update over the air: want B416, got %v", c)
	}
	if c := codes("board pico\n\nota every 1 h\n"); !has(c, "B416") {
		t.Errorf("a plain Pico (no Wi-Fi) can't: want B416, got %v", c)
	}
	if c := codes("board esp32\n\nota every 1 h\n\nevery 1 s:\n    print 1\n"); !has(c, "C334") {
		t.Errorf("ota without Wi-Fi: want C334, got %v", c)
	}
	if c := codes(strings.Replace(ok, "ota every 1 h\n", "ota every 1 h\nota every 2 h\n", 1)); !has(c, "C335") {
		t.Errorf("two ota lines: want C335, got %v", c)
	}
	if c := codes(strings.Replace(ok, "1 h", "5", 1)); !has(c, "U501") && !has(c, "C303") {
		t.Errorf("ota every with a plain number: want a unit error, got %v", c)
	}
	// 'ota' stays an ordinary name everywhere else
	if e := FirstError(func() []Diagnostic {
		_, d := CheckSource("board uno\n\nvar ota = 3\n\nat start:\n    print ota\n")
		return d
	}()); e != nil {
		t.Errorf("a variable called ota: %v", e)
	}

	info, diags := Analyze(f)
	if e := FirstError(diags); e != nil {
		t.Fatal(e)
	}
	sk, gd := Generate(f, info, "main.muj")
	if e := FirstError(gd); e != nil {
		t.Fatalf("generate: %v", e)
	}
	prog := sk.Files["mujard_program.cpp"]
	if !strings.Contains(prog, "#include \"mujard_ota.h\"") || !strings.Contains(prog, "mujard::ota_every(") {
		t.Errorf("the program should include the updater and start it:\n%s", prog)
	}
	if _, ok := sk.Files["mujard_ota.h"]; !ok {
		t.Errorf("the updater header must ship with the sketch: %v", keys(sk.Files))
	}
	if _, ok := sk.Files["mujard_http.h"]; !ok {
		t.Errorf("the updater's connection (mujard_http.h) must ship with the sketch: %v", keys(sk.Files))
	}
	if strings.Contains(prog, "MUJARD_OTA_KEY \"") || strings.Contains(sk.Files["mujard_ota.h"], "mjd_ota_0") {
		t.Errorf("no board key may be in the generated files")
	}
	// a program without the line gets none of it
	plain, _ := CheckSource("board esp32\n\nat start:\n    wifi.connect(secret(\"home_wifi\"))\n")
	pi, _ := Analyze(plain)
	ps, _ := Generate(plain, pi, "main.muj")
	if _, ok := ps.Files["mujard_ota.h"]; ok || strings.Contains(ps.Files["mujard_program.cpp"], "ota_every") {
		t.Errorf("a program without 'ota every' must not carry the updater")
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
