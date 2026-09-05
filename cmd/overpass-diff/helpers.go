package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ebuckley/overpass-go/datatypes"
)

// xmlValue preserves namespace URIs and every token that can affect XML.
type xmlValue struct {
	Kind, Space, Local, Text string
	Attr                     []xmlAttr
	Children                 []xmlValue
}
type xmlAttr struct{ Space, Local, Value string }

func parseXML(b []byte) (xmlValue, error) {
	d := xml.NewDecoder(bytes.NewReader(b))
	root := xmlValue{Kind: "document"}
	stack := []*xmlValue{&root}
	for {
		t, e := d.Token()
		if e != nil {
			if e == io.EOF {
				break
			}
			return root, e
		}
		var v xmlValue
		switch x := t.(type) {
		case xml.StartElement:
			v = xmlValue{Kind: "element", Space: x.Name.Space, Local: x.Name.Local}
			for _, a := range x.Attr {
				v.Attr = append(v.Attr, xmlAttr{a.Name.Space, a.Name.Local, a.Value})
			}
			sort.Slice(v.Attr, func(i, j int) bool { return v.Attr[i].Space+v.Attr[i].Local < v.Attr[j].Space+v.Attr[j].Local })
			p := stack[len(stack)-1]
			p.Children = append(p.Children, v)
			stack = append(stack, &p.Children[len(p.Children)-1])
		case xml.EndElement:
			if len(stack) == 1 {
				return root, fmt.Errorf("unexpected end element")
			}
			stack = stack[:len(stack)-1]
		case xml.CharData:
			v = xmlValue{Kind: "text", Text: string(x)}
		case xml.Comment:
			v = xmlValue{Kind: "comment", Text: string(x)}
		case xml.ProcInst:
			v = xmlValue{Kind: "instruction", Local: x.Target, Text: string(x.Inst)}
		case xml.Directive:
			v = xmlValue{Kind: "directive", Text: string(x)}
		}
		if v.Kind != "" && v.Kind != "element" {
			p := stack[len(stack)-1]
			p.Children = append(p.Children, v)
		}
	}
	if len(stack) != 1 {
		return root, fmt.Errorf("unclosed XML element")
	}
	return root, nil
}
func elementValue(source any) any {
	attrs := map[string]any{}
	children := []any{}
	tag := func(k, v string) {
		children = append(children, map[string]any{"name": "tag", "attrs": map[string]any{"k": k, "v": v}})
	}
	switch x := source.(type) {
	case datatypes.NodeSkeleton:
		attrs["id"] = fmt.Sprint(x.ID)
		attrs["version"] = fmt.Sprint(x.Version)
		attrs["lat"] = strconv.FormatFloat(x.Lat, 'f', 7, 64)
		attrs["lon"] = strconv.FormatFloat(x.Lon, 'f', 7, 64)
		for _, k := range sortedTags(x.Tags) {
			tag(k, x.Tags[k])
		}
		return map[string]any{"name": "node", "attrs": attrs, "children": children}
	case datatypes.WaySkeleton:
		attrs["id"] = fmt.Sprint(x.ID)
		attrs["version"] = fmt.Sprint(x.Version)
		for _, id := range x.NodeRefs {
			children = append(children, map[string]any{"name": "nd", "attrs": map[string]any{"ref": fmt.Sprint(id)}})
		}
		for _, k := range sortedTags(x.Tags) {
			tag(k, x.Tags[k])
		}
		return map[string]any{"name": "way", "attrs": attrs, "children": children}
	case datatypes.RelationSkeleton:
		attrs["id"] = fmt.Sprint(x.ID)
		attrs["version"] = fmt.Sprint(x.Version)
		for _, m := range x.Members {
			children = append(children, map[string]any{"name": "member", "attrs": map[string]any{"type": m.Type, "ref": fmt.Sprint(m.Ref), "role": m.Role}})
		}
		for _, k := range sortedTags(x.Tags) {
			tag(k, x.Tags[k])
		}
		return map[string]any{"name": "relation", "attrs": attrs, "children": children}
	}
	return nil
}
func sortedTags(m map[string]string) []string {
	k := make([]string, 0, len(m))
	for x := range m {
		k = append(k, x)
	}
	sort.Strings(k)
	return k
}
func oneElement(b []byte, typ string, id uint64) (any, error) {
	x, e := parseXML(b)
	if e != nil {
		return nil, e
	}
	var find func(xmlValue) (any, bool)
	find = func(v xmlValue) (any, bool) {
		if v.Kind == "element" && v.Local == typ && attr(v, "", "id") == fmt.Sprint(id) {
			return simpleElement(v), true
		}
		for _, c := range v.Children {
			if out, ok := find(c); ok {
				return out, true
			}
		}
		return nil, false
	}
	if out, ok := find(x); ok {
		return out, nil
	}
	return nil, fmt.Errorf("element is absent")
}
func attr(x xmlValue, space, local string) string {
	for _, a := range x.Attr {
		if a.Space == space && a.Local == local {
			return a.Value
		}
	}
	return ""
}
func simpleElement(x xmlValue) any {
	a := map[string]any{}
	for _, z := range x.Attr {
		if z.Space == "" && (z.Local == "id" || z.Local == "version" || z.Local == "lat" || z.Local == "lon" || z.Local == "type" || z.Local == "ref" || z.Local == "role" || z.Local == "k" || z.Local == "v") {
			a[z.Local] = z.Value
		}
	}
	c := []any{}
	for _, z := range x.Children {
		if z.Kind == "element" {
			c = append(c, simpleElement(z))
		}
	}
	return map[string]any{"name": x.Local, "attrs": a, "children": c}
}

// compare checks protocol values and normalized documents. It does not apply
// known-absence rules.
func compare(q queryCase, a, b response) *difference {
	if a.Status != b.Status {
		return &difference{Path: "/status", Local: fmt.Sprint(a.Status), Public: fmt.Sprint(b.Status)}
	}
	wantType := contentType(q.Format)
	if a.ContentType != wantType || b.ContentType != wantType {
		return &difference{Path: "/content-type", Local: a.ContentType, Public: b.ContentType, LocalContext: "want " + wantType, PublicContext: "want " + wantType}
	}
	av, e := normal(a.Body, q.Format, q.VolatilePaths)
	if e != nil {
		return &difference{Path: "/local", Local: e.Error(), Public: "valid document expected"}
	}
	bv, e := normal(b.Body, q.Format, q.VolatilePaths)
	if e != nil {
		return &difference{Path: "/public", Local: "valid document expected", Public: e.Error()}
	}
	return diffValue("", av, bv)
}

// compareCase applies only reviewed known-absence rules after it has checked
// status, content type, and document validity. Exact path rules are removed
// from both values, then every remaining difference is checked. Thus an
// approved missing field cannot hide an unapproved difference.
func compareCase(q queryCase, a, b response) (*difference, bool) {
	d := compare(q, a, b)
	if d == nil || d.Path == "/status" || d.Path == "/content-type" || d.Path == "/local" || d.Path == "/public" {
		return d, false
	}
	if q.KnownAbsenceProbe {
		return d, allowedKnownAbsence(q, d.Path)
	}
	if !allowedKnownAbsence(q, d.Path) {
		return d, false
	}
	av, _ := normal(a.Body, q.Format, q.VolatilePaths)
	bv, _ := normal(b.Body, q.Format, q.VolatilePaths)
	for _, p := range q.KnownAbsencePaths {
		deletePath(&av, strings.Split(strings.TrimPrefix(p, "/"), "/"))
		deletePath(&bv, strings.Split(strings.TrimPrefix(p, "/"), "/"))
	}
	if remaining := diffValue("", av, bv); remaining != nil {
		return remaining, false
	}
	return d, true
}
func contentType(format string) string {
	if format == "json" {
		return "application/json"
	}
	return "application/osm3s+xml"
}

func normal(b []byte, format string, volatile []string) (any, error) {
	var v any
	var e error
	if format == "json" {
		d := json.NewDecoder(bytes.NewReader(b))
		d.UseNumber()
		e = d.Decode(&v)
		if e == nil {
			var extra any
			if tail := d.Decode(&extra); tail != io.EOF {
				if tail == nil {
					e = errors.New("JSON has trailing values")
				} else {
					e = tail
				}
			}
		}
	} else {
		var x xmlValue
		x, e = parseXML(b)
		if e == nil {
			v, e = canonicalXMLDocument(x)
		}
	}
	if e != nil {
		return nil, e
	}
	for _, p := range volatile {
		deletePath(&v, strings.Split(strings.TrimPrefix(p, "/"), "/"))
	}
	return v, nil
}

// canonicalXMLDocument compares one XML document element. It rejects multiple
// roots so that a second top-level element cannot disappear during normalization.
// The XML declaration and formatting outside the root have no element-data meaning.
func canonicalXMLDocument(x xmlValue) (any, error) {
	var root *xmlValue
	for i := range x.Children {
		child := x.Children[i]
		if child.Kind == "text" && strings.TrimSpace(child.Text) == "" {
			continue
		}
		if child.Kind == "instruction" && strings.EqualFold(child.Local, "xml") {
			continue
		}
		if child.Kind != "element" {
			return nil, fmt.Errorf("XML document has top-level %s", child.Kind)
		}
		if root != nil {
			return nil, errors.New("XML document has multiple root elements")
		}
		root = &x.Children[i]
	}
	if root == nil {
		return nil, errors.New("XML document has no element")
	}
	return canonicalXML(*root), nil
}

func canonicalXML(x xmlValue) any {
	v := map[string]any{"kind": x.Kind}
	if x.Space != "" {
		v["space"] = x.Space
	}
	if x.Local != "" {
		v["local"] = x.Local
	}
	if x.Text != "" {
		v["text"] = x.Text
	}
	if len(x.Attr) != 0 {
		a := map[string]any{}
		for _, z := range x.Attr {
			a[z.Space+"|"+z.Local] = z.Value
		}
		v["attrs"] = a
	}
	if len(x.Children) != 0 {
		c := make([]any, 0, len(x.Children))
		for _, z := range x.Children {
			// Indentation has no element-data meaning. Other text stays visible.
			if z.Kind == "text" && strings.TrimSpace(z.Text) == "" {
				continue
			}
			c = append(c, canonicalXML(z))
		}
		if len(c) != 0 {
			v["children"] = c
		}
	}
	return v
}
func deletePath(v *any, p []string) {
	if len(p) == 0 {
		return
	}
	if m, ok := (*v).(map[string]any); ok {
		if len(p) == 1 {
			delete(m, p[0])
			return
		}
		x, ok := m[p[0]]
		if ok {
			deletePath(&x, p[1:])
			m[p[0]] = x
		}
		return
	}
	if a, ok := (*v).([]any); ok {
		i, err := strconv.Atoi(p[0])
		if err == nil && i >= 0 && i < len(a) {
			deletePath(&a[i], p[1:])
		}
	}
}
func diffValue(path string, a, b any) *difference {
	ab, _ := json.Marshal(a)
	bb, _ := json.Marshal(b)
	if bytes.Equal(ab, bb) {
		return nil
	}
	am, aok := a.(map[string]any)
	bm, bok := b.(map[string]any)
	if aok && bok {
		keys := map[string]bool{}
		for k := range am {
			keys[k] = true
		}
		for k := range bm {
			keys[k] = true
		}
		ks := make([]string, 0, len(keys))
		for k := range keys {
			ks = append(ks, k)
		}
		sort.Strings(ks)
		for _, k := range ks {
			if d := diffValue(path+"/"+k, am[k], bm[k]); d != nil {
				return d
			}
		}
	}
	aa, aok := a.([]any)
	ba, bok := b.([]any)
	if aok && bok {
		common := len(aa)
		if len(ba) < common {
			common = len(ba)
		}
		for i := 0; i < common; i++ {
			if d := diffValue(fmt.Sprintf("%s/%d", path, i), aa[i], ba[i]); d != nil {
				d.LocalContext = context(aa, i)
				d.PublicContext = context(ba, i)
				return d
			}
		}
		if len(aa) != len(ba) {
			return &difference{Path: path + "/length", Local: fmt.Sprint(len(aa)), Public: fmt.Sprint(len(ba)), LocalContext: context(aa, common), PublicContext: context(ba, common)}
		}
	}
	return &difference{Path: path, Local: string(ab), Public: string(bb)}
}
func context(a []any, i int) string {
	lo, hi := i-1, i+2
	if lo < 0 {
		lo = 0
	}
	if hi > len(a) {
		hi = len(a)
	}
	b, _ := json.Marshal(a[lo:hi])
	return string(b)
}
func allowedKnownAbsence(q queryCase, path string) bool {
	// A named probe permits only its declared result subtree. Its first changed
	// path can change when the public result has another historical version.
	if q.KnownAbsenceProbe {
		if path == q.KnownAbsenceResultPath || strings.HasPrefix(path, q.KnownAbsenceResultPath+"/") {
			return true
		}
		return path == resultLengthPath(q.KnownAbsenceResultPath)
	}
	for _, p := range q.KnownAbsencePaths {
		if p == path {
			return true
		}
	}
	return false
}

// resultLengthPath returns the parent array length path for a result subtree.
// diffValue compares the shared envelope before it reports this length.
func resultLengthPath(resultPath string) string {
	i := strings.LastIndex(resultPath, "/")
	if i < 0 {
		return ""
	}
	return resultPath[:i] + "/length"
}
func writeArtifact(root string, q queryCase, class resultClass, a, b response, d *difference) error {
	dir := filepath.Join(root, time.Now().UTC().Format("20060102T150405.000000000Z")+"-"+safeName(q.Name))
	if e := os.MkdirAll(dir, 0755); e != nil {
		return e
	}
	write := func(n string, v []byte) error { return os.WriteFile(filepath.Join(dir, n), v, 0644) }
	if e := write("local.raw", a.Body); e != nil {
		return e
	}
	if e := write("public.raw", b.Body); e != nil {
		return e
	}
	la, _ := normal(a.Body, q.Format, q.VolatilePaths)
	pa, _ := json.MarshalIndent(la, "", "  ")
	if e := write("local.normalized.json", pa); e != nil {
		return e
	}
	lb, _ := normal(b.Body, q.Format, q.VolatilePaths)
	pb, _ := json.MarshalIndent(lb, "", "  ")
	if e := write("public.normalized.json", pb); e != nil {
		return e
	}
	if e := write("query.txt", []byte(q.Query)); e != nil {
		return e
	}
	machine, _ := json.MarshalIndent(struct {
		Class      resultClass `json:"class"`
		Case       string      `json:"case"`
		Local      response    `json:"local"`
		Public     response    `json:"public"`
		Difference *difference `json:"difference"`
	}{class, q.Name, a, b, d}, "", "  ")
	if e := write("difference.json", machine); e != nil {
		return e
	}
	return write("report.txt", []byte(fmt.Sprintf("%s\ncase: %s\npath: %s\nlocal status/content type: %d %s\npublic status/content type: %d %s\nlocal: %s\npublic: %s\nlocal context: %s\npublic context: %s\n", class, q.Name, d.Path, a.Status, a.ContentType, b.Status, b.ContentType, d.Local, d.Public, d.LocalContext, d.PublicContext)))
}
func safeName(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' {
			return r
		}
		return '-'
	}, s)
}
