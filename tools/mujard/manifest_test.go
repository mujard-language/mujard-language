package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// expandFixture turns "@<N>x" strings into N letters x (the shared fixture's shorthand for the size limit).
func expandFixture(v *jval) {
	switch v.k {
	case jStr:
		if m := regexp.MustCompile(`^@(\d+)x$`).FindStringSubmatch(v.s); m != nil {
			n, _ := strconv.Atoi(m[1])
			v.s = strings.Repeat("x", n)
		}
	case jArr:
		for _, e := range v.arr {
			expandFixture(e)
		}
	case jObj:
		for _, kv := range v.obj {
			expandFixture(kv.val)
		}
	}
}

// TestManifestSharedCases: every shared conformance case normalises exactly as the platform's server does
// (its web editor and the Android app run the same list).
func TestManifestSharedCases(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "shared", "test-cases", "manifest-v1.json"))
	if os.IsNotExist(err) {
		t.Skip("the shared conformance cases are not in this checkout")
	}
	if err != nil {
		t.Fatal(err)
	}
	doc, err := parseOrdered(data)
	if err != nil {
		t.Fatal(err)
	}
	cases, _ := doc.get("cases")
	if len(cases.arr) < 20 {
		t.Fatalf("expected the shared cases, got %d", len(cases.arr))
	}
	for _, c := range cases.arr {
		nameV, _ := c.get("name")
		input, _ := c.get("input")
		expandFixture(input)
		got, err := normalizeManifest(input)
		if errV, ok := c.get("error"); ok {
			var me *manifestError
			if !errors.As(err, &me) || me.reason != errV.s {
				t.Errorf("%s: want error %s, got %v / %v", nameV.s, errV.s, err, got)
			}
			continue
		}
		want, _ := c.get("expect")
		if err != nil {
			t.Errorf("%s: unexpected error %v", nameV.s, err)
			continue
		}
		if got.String() != want.String() {
			t.Errorf("%s:\n got  %s\n want %s", nameV.s, got.String(), want.String())
		}
	}
}

// A CLI folder: a legacy one (only the package lock), init writes the manifest, pkg install keeps it in step, Studio's file reads.
func TestManifestFolder(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, pkgLockFile), []byte(`{"dht": "1.2.0"}`), 0o644)
	m, exists, err := loadProjectManifest(dir)
	if err != nil || exists {
		t.Fatalf("a legacy folder opens without a manifest file: %v %v", err, exists)
	}
	if deps, _ := m.get("dependencies"); deps.String() != `{"dht":"1.2.0"}` {
		t.Errorf("the lock's packages are the legacy folder's dependencies: %s", deps.String())
	}
	var out bytes.Buffer
	if code := runManifest([]string{"init", "--dir", dir, "--board", "esp32"}, &out); code != 0 {
		t.Fatalf("init: %d %s", code, out.String())
	}
	m, exists, err = loadProjectManifest(dir)
	if err != nil || !exists || manifestString(m, "board") != "esp32" || !regexp.MustCompile(`^mp_[0-9a-f]{20}$`).MatchString(manifestString(m, "id")) {
		t.Fatalf("init wrote board and a new id: %v %s", err, m)
	}
	id := manifestString(m, "id")
	if err := manifestAddDependency(dir, "ultra", "0.3.1"); err != nil {
		t.Fatal(err)
	}
	m, _, _ = loadProjectManifest(dir)
	if deps, _ := m.get("dependencies"); deps.String() != `{"dht":"1.2.0","ultra":"0.3.1"}` || manifestString(m, "id") != id {
		t.Errorf("pkg install records the package and keeps the id: %s", m)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, manifestFile))
	var check map[string]any
	if json.Unmarshal(raw, &check) != nil || check["schema"] != manifestSchema {
		t.Errorf("the file on disk is a v1 manifest: %s", raw)
	}
	// Studio's older board-only note is a legacy manifest.
	studio := t.TempDir()
	os.WriteFile(filepath.Join(studio, manifestFile), []byte(`{"board":"nano_old"}`), 0o644)
	if m, _, err := loadProjectManifest(studio); err != nil || manifestString(m, "board") != "nano_old" {
		t.Errorf("a board-only Studio note reads: %v %v", err, m)
	}
	// A newer Mujard's manifest is refused, never rewritten.
	newer := t.TempDir()
	os.WriteFile(filepath.Join(newer, manifestFile), []byte(`{"schema":"mujard-project.v2","board":"uno"}`), 0o644)
	if code := runManifest([]string{"init", "--dir", newer}, &out); code != 1 {
		t.Errorf("a newer manifest is refused: %d", code)
	}
	if b, _ := os.ReadFile(filepath.Join(newer, manifestFile)); string(b) != `{"schema":"mujard-project.v2","board":"uno"}` {
		t.Errorf("a newer manifest is never rewritten: %s", b)
	}
}
