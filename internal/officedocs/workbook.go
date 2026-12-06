package officedocs

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"path"
	"strconv"
	"strings"
)

type sheetRef struct {
	Name string `xml:"name,attr"`
	ID   string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
}

type workbook struct {
	XMLName xml.Name   `xml:"http://schemas.openxmlformats.org/spreadsheetml/2006/main workbook"`
	Sheets  []sheetRef `xml:"sheets>sheet"`
}

type workbookRels struct {
	Items []struct {
		ID     string `xml:"Id,attr"`
		Target string `xml:"Target,attr"`
		Mode   string `xml:"TargetMode,attr"`
		Type   string `xml:"Type,attr"`
	} `xml:"Relationship"`
}

type sheetText struct {
	Text string `xml:"t"`
	Runs []struct {
		Text string `xml:"t"`
	} `xml:"r"`
}

func (s sheetText) value() string {
	var text strings.Builder
	text.WriteString(s.Text)
	for _, run := range s.Runs {
		text.WriteString(run.Text)
	}
	return text.String()
}

type sheetCell struct {
	Address string `xml:"r,attr"`
	Type    string `xml:"t,attr"`
	Value   string `xml:"v"`
	Formula *struct {
		Kind string `xml:"t,attr"`
		Text string `xml:",chardata"`
	} `xml:"f"`
	Inline sheetText `xml:"is"`
}

type cellPosition struct{ row, col int }

func readAddress(a string) (cellPosition, error) {
	var p cellPosition
	a = strings.ToUpper(strings.ReplaceAll(a, "$", ""))
	i := 0
	for i < len(a) && a[i] >= 'A' && a[i] <= 'Z' {
		p.col = p.col*26 + int(a[i]-'A') + 1
		if p.col > 16384 {
			return p, fmt.Errorf("invalid cell address %q", a)
		}
		i++
	}
	n, err := strconv.Atoi(a[i:])
	if i == 0 || err != nil || n < 1 || n > 1048576 {
		return p, fmt.Errorf("invalid cell address %q", a)
	}
	p.row = n
	return p, nil
}

func (p cellPosition) address() string {
	var col string
	for c := p.col; c > 0; c = (c - 1) / 26 {
		col = string(rune('A'+(c-1)%26)) + col
	}
	return col + strconv.Itoa(p.row)
}

func readRange(s string) (cellPosition, cellPosition, error) {
	if s == "" {
		return cellPosition{1, 1}, cellPosition{1048576, 16384}, nil
	}
	first, last, ok := strings.Cut(s, ":")
	if !ok {
		last = first
	}
	start, err := readAddress(first)
	if err != nil {
		return start, start, err
	}
	end, err := readAddress(last)
	if err != nil || start.row > end.row || start.col > end.col {
		return start, end, fmt.Errorf("invalid range %q", s)
	}
	return start, end, nil
}

func runWorkbook(parts map[string]*zip.File, spec Spec, res fields, budget int) (map[string][]byte, error) {
	res["kind"] = "calc"
	if len(spec.Ops) > 0 {
		return nil, legacyRequired()
	}
	var book workbook
	if err := decodePart(parts, "xl/workbook.xml", &book); err != nil {
		return nil, err
	}
	var rels workbookRels
	if err := decodePart(parts, "xl/_rels/workbook.xml.rels", &rels); err != nil {
		return nil, err
	}
	targets := make(map[string]string)
	var shared []sheetText
	for _, rel := range rels.Items {
		if rel.Mode == "External" {
			continue
		}
		if rel.Type != relNS+"/worksheet" && rel.Type != relNS+"/sharedStrings" {
			continue
		}
		target, err := url.PathUnescape(rel.Target)
		if err != nil {
			return nil, err
		}
		if strings.HasPrefix(target, "/") {
			target = path.Clean(strings.TrimPrefix(target, "/"))
		} else {
			target = path.Join("xl", target)
		}
		if rel.Type == relNS+"/sharedStrings" {
			var table struct {
				Items []sheetText `xml:"si"`
			}
			if err := decodePart(parts, target, &table); err != nil {
				return nil, err
			}
			shared = table.Items
		} else {
			targets[rel.ID] = target
		}
	}

	start, end, err := readRange(spec.Range)
	if err != nil {
		return nil, err
	}
	sheets := make([]fields, 0, len(book.Sheets))
	remaining := budget
	for _, sh := range book.Sheets {
		target, ok := targets[sh.ID]
		if !ok {
			return nil, legacyRequired()
		}
		raw, err := readPart(parts, target)
		if err != nil {
			return nil, err
		}
		selected := remaining > 0 && (spec.Sheet == "" || spec.Sheet == sh.Name)
		info, n, err := inspectSheet(raw, sh.Name, shared, start, end, selected, remaining, budget)
		if err != nil {
			return nil, err
		}
		sheets = append(sheets, info)
		remaining -= n
	}
	res["sheets"] = sheets
	if spec.Action == "edit" {
		res["ops"] = []fields{}
	}
	return nil, nil
}

func inspectSheet(raw []byte, name string, shared []sheetText, start, end cellPosition, selected bool, remaining, budget int) (fields, int, error) {
	d := xml.NewDecoder(bytes.NewReader(raw))
	var stack []xml.Name
	used := cellPosition{1, 1}
	cells := make([]fields, 0)
	for {
		token, err := d.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, 0, err
		}
		switch t := token.(type) {
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.StartElement:
			if len(stack) == 0 && t.Name != (xml.Name{Space: sheetNS, Local: "worksheet"}) {
				return nil, 0, legacyRequired()
			}
			if len(stack) != 3 || stack[1] != (xml.Name{Space: sheetNS, Local: "sheetData"}) ||
				stack[2] != (xml.Name{Space: sheetNS, Local: "row"}) || t.Name != (xml.Name{Space: sheetNS, Local: "c"}) {
				stack = append(stack, t.Name)
				continue
			}
			var c sheetCell
			if err := d.DecodeElement(&c, &t); err != nil {
				return nil, 0, err
			}
			p, err := readAddress(c.Address)
			if err != nil {
				return nil, 0, err
			}
			used.row, used.col = max(used.row, p.row), max(used.col, p.col)
			inside := p.row >= start.row && p.row <= end.row && p.col >= start.col && p.col <= end.col
			if !selected || !inside || len(cells) >= remaining {
				continue
			}
			if c.Formula == nil && c.Value == "" && c.Type != "inlineStr" {
				continue
			}
			item, err := c.result(p.address(), shared)
			if err != nil {
				return nil, 0, err
			}
			cells = append(cells, item)
		}
	}
	info := fields{"name": name, "used": "A1:" + used.address(), "rows": used.row, "cols": used.col}
	if selected {
		info["cells"], info["truncated"] = cells, len(cells) >= budget
	}
	return info, len(cells), nil
}

func (c sheetCell) result(address string, shared []sheetText) (fields, error) {
	entry := fields{"a": address}
	var value any = c.Value
	switch c.Type {
	case "inlineStr":
		value = c.Inline.value()
	case "s":
		i, err := strconv.Atoi(c.Value)
		if err != nil || i < 0 || i >= len(shared) {
			return nil, errors.New("invalid shared string index")
		}
		value = shared[i].value()
	case "b":
		value = 0
		if c.Value == "1" {
			value = 1
		}
	case "", "n":
		if c.Value == "" {
			return nil, legacyRequired()
		}
		n, err := strconv.ParseFloat(c.Value, 64)
		if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
			return nil, errors.New("invalid numeric cell value")
		}
		value = n
	case "str":
	default:
		return nil, legacyRequired()
	}
	entry["v"] = value
	if c.Formula != nil {
		if c.Formula.Text == "" || c.Formula.Kind != "" && c.Formula.Kind != "normal" {
			return nil, legacyRequired()
		}
		entry["f"] = "=" + c.Formula.Text
	}
	return entry, nil
}
