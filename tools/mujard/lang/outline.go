package lang

import "strings"

// OutlineItem is one entry of a program's outline: what the editor's Outline panel lists and jumps to.
type OutlineItem struct {
	Name string `json:"name"`
	// Kind: "board", "device", "const", "var", "saved", "fn", "struct", "enum", "event", "task", "test", "safe_state",
	// "control", "import", "use".
	Kind   string `json:"kind"`
	Line   int    `json:"line"` // 1-based, like Pos
	Col    int    `json:"col"`
	Detail string `json:"detail,omitempty"`
}

// Outline lists a program's top-level parts in source order: the board, devices, constants and variables, functions,
// types, event blocks (every / at start / when / on ...), tasks and tests. It reads what parses - a program with
// errors still gets the outline of everything before them - and never fails.
func Outline(src string) []OutlineItem {
	f, _ := ParseSource(src)
	out := []OutlineItem{}
	if f == nil {
		return out
	}
	lines := strings.Split(src, "\n")
	header := func(p Pos) string { // the block's own line as written, without the trailing ':'
		if p.Line < 1 || p.Line > len(lines) {
			return ""
		}
		t := strings.TrimSpace(strings.TrimRight(lines[p.Line-1], "\r"))
		if i := strings.Index(t, "#"); i > 0 {
			t = strings.TrimSpace(t[:i])
		}
		return strings.TrimSuffix(t, ":")
	}
	if f.Board != "" {
		out = append(out, OutlineItem{Name: f.Board, Kind: "board", Line: f.BoardPos.Line, Col: f.BoardPos.Col})
	}
	for _, n := range f.Items {
		switch d := n.(type) {
		case *VarDecl:
			out = append(out, OutlineItem{Name: d.Name, Kind: d.Kind, Line: d.At.Line, Col: d.At.Col})
		case *DeviceDecl:
			detail := d.Kind
			if len(d.Pins) > 0 {
				pins := make([]string, len(d.Pins))
				for i, p := range d.Pins {
					pins[i] = p.Text
				}
				detail = d.Kind + " " + strings.Join(pins, ", ")
			}
			if d.Role != "" {
				detail += " as " + d.Role
			}
			out = append(out, OutlineItem{Name: d.Name, Kind: "device", Line: d.At.Line, Col: d.At.Col, Detail: detail})
		case *FnDecl:
			out = append(out, OutlineItem{Name: d.Name, Kind: "fn", Line: d.At.Line, Col: d.At.Col})
		case *StructDecl:
			out = append(out, OutlineItem{Name: d.Name, Kind: "struct", Line: d.At.Line, Col: d.At.Col})
		case *EnumDecl:
			out = append(out, OutlineItem{Name: d.Name, Kind: "enum", Line: d.At.Line, Col: d.At.Col, Detail: strings.Join(d.Values, ", ")})
		case *EventBlock:
			out = append(out, OutlineItem{Name: header(d.At), Kind: "event", Line: d.At.Line, Col: d.At.Col, Detail: d.Kind})
		case *TaskDecl:
			out = append(out, OutlineItem{Name: d.Name, Kind: "task", Line: d.At.Line, Col: d.At.Col})
		case *SpecialBlock:
			name := d.Name
			if d.Kind != "test" {
				name = d.Kind
			}
			out = append(out, OutlineItem{Name: name, Kind: d.Kind, Line: d.At.Line, Col: d.At.Col})
		case *ControlDecl:
			out = append(out, OutlineItem{Name: d.Label, Kind: "control", Line: d.At.Line, Col: d.At.Col})
		case *ImportDecl:
			out = append(out, OutlineItem{Name: header(d.At), Kind: "import", Line: d.At.Line, Col: d.At.Col})
		case *UseDecl:
			out = append(out, OutlineItem{Name: header(d.At), Kind: "use", Line: d.At.Line, Col: d.At.Col})
		}
	}
	return out
}

// CompileModules is Compile with 'import name' resolved against sources held in memory (file name -> source), the
// way the web editor's checker resolves them: the editor's "Generated C++" view shows what a build would compile.
func CompileModules(src, srcName string, modules map[string]string) (*Sketch, []Diagnostic) {
	f, diags := ParseSource(src)
	if FirstError(diags) != nil {
		return nil, sortDiags(diags)
	}
	info, cdiags := analyzeWith(f, moduleLoaderMap(modules), mapEnv(modules))
	diags = append(diags, cdiags...)
	if FirstError(diags) != nil || info.Board == nil {
		return nil, sortDiags(diags)
	}
	sk, gdiags := Generate(f, info, srcName)
	diags = append(diags, gdiags...)
	if FirstError(diags) != nil {
		return nil, sortDiags(diags)
	}
	return sk, sortDiags(diags)
}
