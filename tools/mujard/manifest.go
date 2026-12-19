package main

// The Mujard project manifest v1 for the CLI (contract "mujard-project.v1"). The platform's server, its web editor, Mujard Studio
// and the Android app apply exactly the same rules, and all of them pass one shared list of conformance cases (manifest_test.go
// runs it when that list is present).
//
// A CLI project folder keeps the manifest in mujard-project.json - the same file Mujard Studio writes - next to
// mujard_packages.json, the lock `mujard pkg install` writes. The manifest's dependencies are what the project declares; the
// lock records what is installed. Key order matters (profiles and defines keep the order they were written in, as the
// backend's arrays do), so JSON is read here with its order kept.

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	manifestSchema     = "mujard-project.v1"
	manifestFile       = "mujard-project.json"
	maxManifestTargets = 8
	maxManifestDefines = 16
	maxManifestDeps    = 32
	maxManifestExtra   = 4096
)

var (
	mfID          = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{5,63}$`)
	mfBoard       = regexp.MustCompile(`^[A-Za-z0-9_:.\-]{1,160}$`)
	mfDefineName  = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,39}$`)
	mfDefineValue = regexp.MustCompile(`^[A-Za-z0-9_.+]{0,40}$`)
	mfSchema      = regexp.MustCompile(`^mujard-project\.v([1-9]\d*)$`)
	mfSecretValue = regexp.MustCompile(`(^|[^A-Za-z0-9])(mjd_live_|mjd_test_|mjd_at_|sk-|ghp_|AKIA)[A-Za-z0-9_\-]{8,}`)
	mfProfiles    = []string{"development", "debug", "release", "testing", "production"}
	mfOptimize    = []string{"default", "size", "speed", "debug"}
	mfEnvs        = []string{"Development", "Testing", "Staging", "Production"}
	mfKnown       = []string{"schema", "id", "name", "board", "config", "dependencies"}
	mfSecretKeys  = []string{"secrets", "secret", "password", "passwd", "token", "apikey", "api_key", "privatekey", "private_key", "credentials", "wifipassword"}
)

// manifestError is a refusal from the contract; reason is the shared code (invalid_board, contains_secret, ...).
type manifestError struct{ reason, msg string }

func (e *manifestError) Error() string { return e.msg }

func mfErr(reason, msg string) error { return &manifestError{reason, msg} }

/* ---------------- JSON with its key order kept ---------------- */

type jkind int

const (
	jNull jkind = iota
	jBool
	jNum
	jStr
	jArr
	jObj
)

type jval struct {
	k   jkind
	b   bool
	s   string // string, or a number's text
	arr []*jval
	obj []jkv
}

type jkv struct {
	key string
	val *jval
}

func parseOrdered(data []byte) (*jval, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	v, err := readVal(d)
	if err != nil {
		return nil, err
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, fmt.Errorf("trailing data after the JSON value")
	}
	return v, nil
}

func readVal(d *json.Decoder) (*jval, error) {
	t, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch x := t.(type) {
	case json.Delim:
		if x == '[' {
			v := &jval{k: jArr}
			for d.More() {
				e, err := readVal(d)
				if err != nil {
					return nil, err
				}
				v.arr = append(v.arr, e)
			}
			_, err := d.Token()
			return v, err
		}
		v := &jval{k: jObj}
		for d.More() {
			kt, err := d.Token()
			if err != nil {
				return nil, err
			}
			e, err := readVal(d)
			if err != nil {
				return nil, err
			}
			key := kt.(string)
			replaced := false
			for i := range v.obj { // a repeated key keeps its first place with the last value, as PHP's json_decode does
				if v.obj[i].key == key {
					v.obj[i].val, replaced = e, true
				}
			}
			if !replaced {
				v.obj = append(v.obj, jkv{key, e})
			}
		}
		_, err := d.Token()
		return v, err
	case bool:
		return &jval{k: jBool, b: x}, nil
	case json.Number:
		return &jval{k: jNum, s: x.String()}, nil
	case string:
		return &jval{k: jStr, s: x}, nil
	}
	return &jval{k: jNull}, nil
}

func (v *jval) get(key string) (*jval, bool) {
	if v == nil || v.k != jObj {
		return nil, false
	}
	for _, kv := range v.obj {
		if kv.key == key {
			return kv.val, true
		}
	}
	return nil, false
}

func (v *jval) isNull() bool { return v == nil || v.k == jNull }

// pairs is PHP's view of an array: an object's entries in order, or a list's (index => value).
func (v *jval) pairs() []jkv {
	if v == nil {
		return nil
	}
	if v.k == jObj {
		return v.obj
	}
	if v.k == jArr {
		out := make([]jkv, len(v.arr))
		for i, e := range v.arr {
			out[i] = jkv{fmt.Sprint(i), e}
		}
		return out
	}
	return nil
}

func (v *jval) isPHPArray() bool { return v != nil && (v.k == jObj || v.k == jArr) }

// phpTruthy is PHP's !empty().
func (v *jval) phpTruthy() bool {
	if v.isNull() {
		return false
	}
	switch v.k {
	case jBool:
		return v.b
	case jNum:
		return v.s != "0" && v.s != "0.0" && v.s != "-0"
	case jStr:
		return v.s != "" && v.s != "0"
	case jArr:
		return len(v.arr) > 0
	case jObj:
		return len(v.obj) > 0
	}
	return false
}

// encode writes canonical JSON: keys in the order held, no HTML escaping, slashes and unicode unescaped (PHP's
// JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE).
func (v *jval) encode(b *bytes.Buffer) {
	switch {
	case v.isNull():
		b.WriteString("null")
	case v.k == jBool:
		if v.b {
			b.WriteString("true")
		} else {
			b.WriteString("false")
		}
	case v.k == jNum:
		b.WriteString(v.s)
	case v.k == jStr:
		writeJSONString(b, v.s)
	case v.k == jArr:
		b.WriteByte('[')
		for i, e := range v.arr {
			if i > 0 {
				b.WriteByte(',')
			}
			e.encode(b)
		}
		b.WriteByte(']')
	default:
		b.WriteByte('{')
		for i, kv := range v.obj {
			if i > 0 {
				b.WriteByte(',')
			}
			writeJSONString(b, kv.key)
			b.WriteByte(':')
			kv.val.encode(b)
		}
		b.WriteByte('}')
	}
}

func writeJSONString(b *bytes.Buffer, s string) {
	var t bytes.Buffer
	e := json.NewEncoder(&t)
	e.SetEscapeHTML(false)
	_ = e.Encode(s)
	b.Write(bytes.TrimRight(t.Bytes(), "\n"))
}

func (v *jval) String() string {
	var b bytes.Buffer
	v.encode(&b)
	return b.String()
}

func jstr(s string) *jval { return &jval{k: jStr, s: s} }
func jobj(kvs ...jkv) *jval {
	if kvs == nil {
		kvs = []jkv{}
	}
	return &jval{k: jObj, obj: kvs}
}
func jnull() *jval { return &jval{k: jNull} }
func jstrOrNull(s *string) *jval {
	if s == nil {
		return jnull()
	}
	return jstr(*s)
}

/* ---------------- the rules ---------------- */

func inList(s string, list []string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func (v *jval) strIn(list []string) bool { return v != nil && v.k == jStr && inList(v.s, list) }

// mfText is ProjectConfig::text: control characters become spaces, trimmed (PHP's trim set), capped in characters.
func mfText(v *jval, max int) string {
	if v == nil || v.k != jStr {
		return ""
	}
	s := strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, v.s)
	s = strings.Trim(s, " \t\n\r\x00\x0B")
	if utf8.RuneCountInString(s) > max {
		s = string([]rune(s)[:max])
	}
	return s
}

// defineValue is ProjectConfig's value coercion: bool -> "", number -> its text, string as is; ok=false otherwise.
func defineValue(v *jval) (string, bool) {
	switch {
	case v == nil:
		return "", false
	case v.k == jBool:
		return "", true
	case v.k == jNum:
		return v.s, true
	case v.k == jStr:
		return v.s, true
	}
	return "", false
}

func cleanProfileJ(raw *jval) *jval {
	p := raw
	if p == nil || p.k != jObj {
		p = jobj()
	}
	defs := jobj()
	if d, ok := p.get("defines"); ok && d.isPHPArray() {
		ps := d.pairs()
		if len(ps) > maxManifestDefines {
			ps = ps[:maxManifestDefines]
		}
		for _, kv := range ps {
			if val, ok := defineValue(kv.val); ok && mfDefineName.MatchString(kv.key) && mfDefineValue.MatchString(val) {
				defs.obj = append(defs.obj, jkv{kv.key, jstr(val)})
			}
		}
	}
	opt := "default"
	if o, ok := p.get("optimize"); ok && o.strIn(mfOptimize) {
		opt = o.s
	}
	dbg, _ := p.get("debugInfo")
	return jobj(jkv{"optimize", jstr(opt)}, jkv{"debugInfo", &jval{k: jBool, b: dbg.phpTruthy()}}, jkv{"defines", defs})
}

// cleanConfigJ is ProjectConfig::clean: lenient - anything unusable is dropped.
func cleanConfigJ(raw *jval) *jval {
	c := raw
	if c == nil || c.k != jObj {
		c = jobj()
	}
	targets := &jval{k: jArr, arr: []*jval{}}
	if t, ok := c.get("targets"); ok && t.isPHPArray() {
		ps := t.pairs()
		if len(ps) > maxManifestTargets {
			ps = ps[:maxManifestTargets]
		}
		for _, kv := range ps {
			b, _ := kv.val.get("board")
			if kv.val.k != jObj || b == nil || b.k != jStr || !mfBoard.MatchString(b.s) {
				continue
			}
			roleV, _ := kv.val.get("role")
			role := mfText(roleV, 40)
			if role == "" {
				role = "Main"
			}
			devV, _ := kv.val.get("device")
			prof := ""
			if pv, ok := kv.val.get("profile"); ok && pv.strIn(mfProfiles) {
				prof = pv.s
			}
			targets.arr = append(targets.arr, jobj(jkv{"board", jstr(b.s)}, jkv{"role", jstr(role)}, jkv{"framework", jstr("arduino")}, jkv{"device", jstr(mfText(devV, 40))}, jkv{"profile", jstr(prof)}))
		}
	}
	profile := "development"
	if p, ok := c.get("profile"); ok && p.strIn(mfProfiles) {
		profile = p.s
	}
	env := "Development"
	if e, ok := c.get("environment"); ok && e.strIn(mfEnvs) {
		env = e.s
	}
	notesV, _ := c.get("notes")
	profiles := jobj()
	if ps, ok := c.get("profiles"); ok && ps.isPHPArray() {
		for _, kv := range ps.pairs() {
			if inList(kv.key, mfProfiles) {
				profiles.obj = append(profiles.obj, jkv{kv.key, cleanProfileJ(kv.val)})
			}
		}
	}
	return jobj(jkv{"v", &jval{k: jNum, s: "1"}}, jkv{"targets", targets}, jkv{"profile", jstr(profile)}, jkv{"environment", jstr(env)}, jkv{"profiles", profiles}, jkv{"notes", jstr(mfText(notesV, 500))})
}

func checkConfigJ(c *jval) error {
	if c.k != jObj {
		return mfErr("invalid_config", "The project configuration must be a JSON object.")
	}
	if t, ok := c.get("targets"); ok {
		if t.k != jArr {
			return mfErr("invalid_target", "Targets must be a list.")
		}
		if len(t.arr) > maxManifestTargets {
			return mfErr("too_many_targets", fmt.Sprintf("A project can target at most %d boards.", maxManifestTargets))
		}
		for _, e := range t.arr {
			b, _ := e.get("board")
			pv, hasP := e.get("profile")
			if e.k != jObj || b == nil || b.k != jStr || !mfBoard.MatchString(b.s) || (hasP && !(pv.k == jStr && (pv.s == "" || inList(pv.s, mfProfiles)))) {
				return mfErr("invalid_target", "Each target needs a valid board id (and a known profile, if it names one).")
			}
		}
	}
	if p, ok := c.get("profile"); ok && !p.strIn(mfProfiles) {
		return mfErr("invalid_profile", "Unknown build profile.")
	}
	if e, ok := c.get("environment"); ok && !e.strIn(mfEnvs) {
		return mfErr("invalid_environment", "Unknown environment.")
	}
	if n, ok := c.get("notes"); ok && n.k != jStr {
		return mfErr("invalid_config", "Notes must be text.")
	}
	if ps, ok := c.get("profiles"); ok {
		if !(ps.k == jObj || (ps.k == jArr && len(ps.arr) == 0)) {
			return mfErr("invalid_profile", "Profiles must be a map.")
		}
		for _, kv := range ps.pairs() {
			if !inList(kv.key, mfProfiles) || !kv.val.isPHPArray() {
				return mfErr("invalid_profile", fmt.Sprintf("Unknown build profile %q.", kv.key))
			}
			if o, ok := kv.val.get("optimize"); ok && !o.strIn(mfOptimize) {
				return mfErr("invalid_optimize", "Unknown optimisation.")
			}
			if d, ok := kv.val.get("defines"); ok {
				if !(d.k == jObj || (d.k == jArr && len(d.arr) == 0)) || len(d.pairs()) > maxManifestDefines {
					return mfErr("invalid_define", "Defines must be a map.")
				}
				for _, dv := range d.pairs() {
					val, ok := defineValue(dv.val)
					if !ok || !mfDefineName.MatchString(dv.key) || !mfDefineValue.MatchString(val) {
						return mfErr("invalid_define", fmt.Sprintf("Define %q is not allowed.", dv.key))
					}
				}
			}
		}
	}
	return nil
}

func refuseSecretsJ(raw *jval) error {
	keys := []string{}
	for _, kv := range raw.obj {
		keys = append(keys, kv.key)
	}
	if c, ok := raw.get("config"); ok && c.k == jObj {
		for _, kv := range c.obj {
			keys = append(keys, kv.key)
		}
	}
	for _, k := range keys {
		if inList(strings.ToLower(k), mfSecretKeys) {
			return mfErr("contains_secret", fmt.Sprintf("A project manifest must not hold secrets (%q).", k))
		}
	}
	var walk func(v *jval) bool
	walk = func(v *jval) bool {
		switch v.k {
		case jStr:
			return mfSecretValue.MatchString(v.s)
		case jArr:
			for _, e := range v.arr {
				if walk(e) {
					return true
				}
			}
		case jObj:
			for _, kv := range v.obj {
				if walk(kv.val) {
					return true
				}
			}
		}
		return false
	}
	if walk(raw) {
		return mfErr("contains_secret", "A project manifest must not hold keys or tokens.")
	}
	return nil
}

func dependenciesJ(raw *jval) (*jval, error) {
	out := jobj()
	if raw.isNull() {
		return out, nil
	}
	if !(raw.k == jObj || (raw.k == jArr && len(raw.arr) == 0)) {
		return nil, mfErr("invalid_dependency", "Dependencies must be a map of package name to version.")
	}
	ps := raw.pairs()
	if len(ps) > maxManifestDeps {
		return nil, mfErr("too_many_dependencies", fmt.Sprintf("A project can declare at most %d packages.", maxManifestDeps))
	}
	for _, kv := range ps {
		if !pkgName.MatchString(kv.key) || kv.val.k != jStr || !pkgVersion.MatchString(kv.val.s) {
			return nil, mfErr("invalid_dependency", fmt.Sprintf("Package %q needs a name like dht and a version like 1.2.0.", kv.key))
		}
		out.obj = append(out.obj, jkv{kv.key, jstr(kv.val.s)})
	}
	sort.SliceStable(out.obj, func(i, j int) bool { return out.obj[i].key < out.obj[j].key })
	return out, nil
}

// normalizeManifest turns a manifest (or a legacy document) into the canonical v1 form, or refuses it with a *manifestError.
func normalizeManifest(raw *jval) (*jval, error) {
	if raw == nil || raw.k != jObj {
		return nil, mfErr("invalid_manifest", "A project manifest must be a JSON object.")
	}
	if err := refuseSecretsJ(raw); err != nil {
		return nil, err
	}
	schemaV, strict := raw.get("schema")
	if strict {
		var m []string
		if schemaV.k == jStr {
			m = mfSchema.FindStringSubmatch(schemaV.s)
		}
		if m == nil {
			return nil, mfErr("invalid_schema", "This is not a Mujard project manifest.")
		}
		if m[1] != "1" {
			return nil, mfErr("unsupported_version", "This project was saved by a newer Mujard ("+schemaV.s+"). Update Mujard to open it.")
		}
	}
	var id *string
	if v, ok := raw.get("id"); ok && !v.isNull() {
		if v.k != jStr || !mfID.MatchString(v.s) {
			return nil, mfErr("invalid_id", "The project id is not valid.")
		}
		id = &v.s
	}
	var name *string
	if v, ok := raw.get("name"); ok && !v.isNull() {
		if v.k != jStr {
			if strict {
				return nil, mfErr("invalid_name", "The project name must be text.")
			}
		} else if t := mfText(v, 60); t != "" {
			name = &t
		}
	}
	var board *string
	if v, ok := raw.get("board"); ok && !v.isNull() {
		if v.k != jStr || !mfBoard.MatchString(v.s) {
			if strict {
				return nil, mfErr("invalid_board", "The board id is not valid.")
			}
		} else {
			board = &v.s
		}
	}
	config, _ := raw.get("config")
	if strict && !config.isNull() {
		if err := checkConfigJ(config); err != nil {
			return nil, err
		}
	}
	depsV, _ := raw.get("dependencies")
	deps, err := dependenciesJ(depsV)
	if err != nil {
		return nil, err
	}
	out := jobj(jkv{"schema", jstr(manifestSchema)}, jkv{"id", jstrOrNull(id)}, jkv{"name", jstrOrNull(name)}, jkv{"board", jstrOrNull(board)},
		jkv{"config", cleanConfigJ(config)}, jkv{"dependencies", deps})
	var extra []jkv
	for _, kv := range raw.obj {
		if !inList(kv.key, mfKnown) {
			extra = append(extra, kv)
		}
	}
	sort.SliceStable(extra, func(i, j int) bool { return extra[i].key < extra[j].key })
	size := 0
	for _, kv := range extra {
		size += len(kv.key) + len(kv.val.String())
	}
	if size > maxManifestExtra {
		return nil, mfErr("extra_too_large", fmt.Sprintf("The extra fields in this manifest are too large (at most %d bytes).", maxManifestExtra))
	}
	out.obj = append(out.obj, extra...)
	return out, nil
}

func newManifestID() string {
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	return "mp_" + hex.EncodeToString(b)
}

/* ---------------- a project folder ---------------- */

// loadProjectManifest reads a folder's project: mujard-project.json when there is one (a board-only file from an older
// Studio is a legacy manifest), else the legacy CLI folder - its mujard_packages.json lock becomes the dependencies.
// The result is normalised; exists says whether the folder had a manifest file.
func loadProjectManifest(dir string) (m *jval, exists bool, err error) {
	raw := jobj()
	if b, e := os.ReadFile(filepath.Join(dir, manifestFile)); e == nil {
		if len(b) > 16384 {
			return nil, true, mfErr("invalid_manifest", manifestFile+" is too large.")
		}
		if raw, err = parseOrdered(b); err != nil {
			return nil, true, mfErr("invalid_manifest", manifestFile+" is not valid JSON: "+err.Error())
		}
		exists = true
	}
	if _, has := raw.get("dependencies"); !has && raw.k == jObj {
		if b, e := os.ReadFile(filepath.Join(dir, pkgLockFile)); e == nil {
			if lock, e := parseOrdered(b); e == nil && lock.k == jObj {
				raw.obj = append(raw.obj, jkv{"dependencies", lock})
			}
		}
	}
	m, err = normalizeManifest(raw)
	return m, exists, err
}

func writeProjectManifest(dir string, m *jval) error {
	var b bytes.Buffer
	m.encode(&b)
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, b.Bytes(), "", "  "); err != nil {
		return err
	}
	pretty.WriteByte('\n')
	return os.WriteFile(filepath.Join(dir, manifestFile), pretty.Bytes(), 0o644)
}

// manifestSet replaces (or appends) a top-level field of a normalised manifest, keeping the canonical order.
func manifestSet(m *jval, key string, v *jval) {
	for i := range m.obj {
		if m.obj[i].key == key {
			m.obj[i].val = v
			return
		}
	}
	m.obj = append(m.obj, jkv{key, v})
}

func manifestString(m *jval, key string) string {
	if v, ok := m.get(key); ok && v.k == jStr {
		return v.s
	}
	return ""
}

/* ---------------- mujard manifest ---------------- */

// runManifest: mujard manifest show|init|check [--dir d] [--board b]
//
//	show   the folder's project as every Mujard client reads it (normalised manifest v1)
//	init   writes mujard-project.json: a new stable id, the board (--board), the dependencies from mujard_packages.json
//	check  validates mujard-project.json; exit 1 when the contract refuses it
func runManifest(args []string, w io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(w, "mujard manifest show|init|check [--dir d] [--board b]")
		return 2
	}
	sub := args[0]
	dir, board := ".", ""
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "--dir", "-d":
			if i+1 < len(args) {
				dir, i = args[i+1], i+1
			}
		case "--board", "-b":
			if i+1 < len(args) {
				board, i = args[i+1], i+1
			}
		default:
			fmt.Fprintf(w, "Unknown option %s.\n", args[i])
			return 2
		}
	}
	m, exists, err := loadProjectManifest(dir)
	if err != nil {
		fmt.Fprintln(w, "This project's manifest is refused:", err)
		return 1
	}
	switch sub {
	case "show", "check":
		if sub == "check" {
			if !exists {
				fmt.Fprintf(w, "No %s here (a legacy folder: it still builds). mujard manifest init writes one.\n", manifestFile)
				return 0
			}
			fmt.Fprintf(w, "%s is a valid %s manifest.\n", manifestFile, manifestSchema)
			return 0
		}
		var b, pretty bytes.Buffer
		m.encode(&b)
		_ = json.Indent(&pretty, b.Bytes(), "", "  ")
		fmt.Fprintln(w, pretty.String())
		return 0
	case "init":
		if board != "" {
			if !mfBoard.MatchString(board) {
				fmt.Fprintf(w, "%q is not a board id.\n", board)
				return 2
			}
			manifestSet(m, "board", jstr(board))
		}
		if manifestString(m, "id") == "" {
			manifestSet(m, "id", jstr(newManifestID()))
		}
		if manifestString(m, "name") == "" {
			if abs, err := filepath.Abs(dir); err == nil {
				if n := mfText(jstr(filepath.Base(abs)), 60); n != "" {
					manifestSet(m, "name", jstr(n))
				}
			}
		}
		if err := writeProjectManifest(dir, m); err != nil {
			fmt.Fprintln(w, "Couldn't write", manifestFile+":", err)
			return 1
		}
		fmt.Fprintf(w, "Wrote %s (id %s). Studio, the website and this CLI now read the same project settings.\n", filepath.Join(dir, manifestFile), manifestString(m, "id"))
		return 0
	}
	fmt.Fprintf(w, "Unknown: mujard manifest %s. Use show, init or check.\n", sub)
	return 2
}

// manifestAddDependency records an installed package in the folder's manifest, when the folder has one (pkg install).
func manifestAddDependency(dir, name, version string) error {
	m, exists, err := loadProjectManifest(dir)
	if err != nil || !exists {
		return err
	}
	deps, _ := m.get("dependencies")
	found := false
	for i := range deps.obj {
		if deps.obj[i].key == name {
			deps.obj[i].val, found = jstr(version), true
		}
	}
	if !found {
		deps.obj = append(deps.obj, jkv{name, jstr(version)})
		sort.SliceStable(deps.obj, func(i, j int) bool { return deps.obj[i].key < deps.obj[j].key })
	}
	if len(deps.obj) > maxManifestDeps {
		return mfErr("too_many_dependencies", fmt.Sprintf("A project can declare at most %d packages.", maxManifestDeps))
	}
	return writeProjectManifest(dir, m)
}
