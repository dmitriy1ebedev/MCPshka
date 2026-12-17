package officedocs

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	wordNS  = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	sheetNS = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	relNS   = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
)

func runOOXML(ctx context.Context, spec Spec, res fields, budget int) error {
	f, err := os.Open(spec.Path)
	if os.IsNotExist(err) && spec.Action == "edit" {
		return legacyRequired()
	}
	if err != nil {
		return err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return err
	}
	if !st.Mode().IsRegular() || st.Size() > MaxSourceBytes {
		return errors.New("expected a regular document no larger than 64 MiB")
	}
	z, err := zip.NewReader(f, st.Size())
	if err != nil {
		return errors.New("could not open the file (unknown or damaged format)")
	}
	parts := make(map[string]*zip.File)
	var expanded uint64
	for _, part := range z.File {
		if part.UncompressedSize64 > MaxSourceBytes-expanded || len(parts) >= 10000 {
			return errors.New("expanded document exceeds the ZIP budget")
		}
		expanded += part.UncompressedSize64
		if parts[part.Name] != nil {
			return fmt.Errorf("duplicate document part %q", part.Name)
		}
		parts[part.Name] = part
		if strings.HasSuffix(strings.ToLower(part.Name), "/vbaproject.bin") {
			return legacyRequired()
		}
	}
	var updates map[string][]byte
	if extension(spec.Path) == ".docx" {
		updates, err = runWord(parts, spec, res, budget)
	} else {
		updates, err = runWorkbook(parts, spec, res, budget)
	}
	if err != nil {
		return err
	}
	res["macros"] = []fields{}
	if spec.Action != "edit" {
		return nil
	}
	for name, raw := range updates {
		expanded = expanded - parts[name].UncompressedSize64 + uint64(len(raw))
	}
	if expanded > MaxSourceBytes {
		return errors.New("expanded document exceeds the ZIP budget")
	}
	return saveNative(spec.Output, res, func(w io.Writer) error {
		out := zip.NewWriter(w)
		for _, part := range z.File {
			if err := ctx.Err(); err != nil {
				return err
			}
			if raw, ok := updates[part.Name]; ok {
				header := part.FileHeader
				entry, err := out.CreateHeader(&header)
				if err != nil {
					return err
				}
				if _, err := entry.Write(raw); err != nil {
					return err
				}
			} else if err := out.Copy(part); err != nil {
				return err
			}
		}
		return out.Close()
	})
}

func readPart(parts map[string]*zip.File, name string) ([]byte, error) {
	part := parts[name]
	if part == nil {
		return nil, fmt.Errorf("missing document part %q", name)
	}
	r, err := part.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return boundedRead(r)
}

func decodePart(parts map[string]*zip.File, name string, into any) error {
	raw, err := readPart(parts, name)
	if err != nil {
		return err
	}
	return xml.Unmarshal(raw, into)
}

type wordParagraph struct {
	Style string
	Text  string
}

func (p *wordParagraph) UnmarshalXML(d *xml.Decoder, _ xml.StartElement) error {
	var text strings.Builder
	depth := 1
	for {
		token, err := d.Token()
		if err != nil {
			return err
		}
		switch t := token.(type) {
		case xml.StartElement:
			depth++
			if t.Name.Space != wordNS {
				continue
			}
			switch t.Name.Local {
			case "pStyle":
				for _, a := range t.Attr {
					if a.Name == (xml.Name{Space: wordNS, Local: "val"}) {
						p.Style = a.Value
					}
				}
			case "t":
				var s string
				if err := d.DecodeElement(&s, &t); err != nil {
					return err
				}
				text.WriteString(s)
				depth--
			case "tab":
				text.WriteByte('\t')
			case "br", "cr":
				text.WriteByte('\n')
			}
		case xml.EndElement:
			depth--
			if depth == 0 {
				p.Text = text.String()
				return nil
			}
		}
	}
}

type wordTable struct {
	Rows []struct {
		Cells []struct {
			Paragraphs []wordParagraph `xml:"p"`
		} `xml:"tc"`
	} `xml:"tr"`
}

func wordStyle(id string) string {
	switch id {
	case "", "Normal":
		return "Standard"
	case "Heading1", "Heading2", "Heading3", "Heading4", "Heading5", "Heading6", "Heading7", "Heading8", "Heading9":
		return "Heading " + id[len("Heading"):]
	default:
		return id
	}
}

func runWord(parts map[string]*zip.File, spec Spec, res fields, budget int) (map[string][]byte, error) {
	const document = "word/document.xml"
	raw, err := readPart(parts, document)
	if err != nil {
		return nil, err
	}
	res["kind"] = "writer"
	var additions bytes.Buffer
	done := make([]fields, 0, len(spec.Ops))
	for _, op := range spec.Ops {
		name, _ := op["op"].(string)
		switch name {
		case "append", "text", "paragraph", "add_paragraph":
		default:
			return nil, legacyRequired()
		}
		for key := range op {
			if key != "op" && key != "text" {
				return nil, legacyRequired()
			}
		}
		additions.WriteString("<w:p xmlns:w=\"" + wordNS + "\"><w:r>")
		for i, line := range strings.Split(textValue(op, "text"), "\n") {
			if i > 0 {
				additions.WriteString("<w:br/>")
			}
			for j, text := range strings.Split(line, "\t") {
				if j > 0 {
					additions.WriteString("<w:tab/>")
				}
				additions.WriteString("<w:t xml:space=\"preserve\">")
				if err := xml.EscapeText(&additions, []byte(text)); err != nil {
					return nil, err
				}
				additions.WriteString("</w:t>")
			}
		}
		additions.WriteString("</w:r></w:p>")
		done = append(done, fields{"op": "append"})
	}

	paras, tables, insert, err := readWord(raw, budget)
	if err != nil {
		return nil, err
	}
	updates := make(map[string][]byte)
	if spec.Action == "edit" {
		res["ops"] = done
		if additions.Len() > 0 {
			if insert < 0 || len(raw)+additions.Len() > MaxSourceBytes {
				return nil, legacyRequired()
			}
			updated := make([]byte, 0, len(raw)+additions.Len())
			updated = append(updated, raw[:insert]...)
			updated = append(updated, additions.Bytes()...)
			updated = append(updated, raw[insert:]...)
			paras, tables, _, err = readWord(updated, budget)
			if err != nil {
				return nil, err
			}
			updates[document] = updated
		}
	}
	res["text"] = fields{"paragraphs": paras, "tables": tables, "pages": nil}
	return updates, nil
}

func readWord(raw []byte, budget int) ([]fields, int, int, error) {
	d := xml.NewDecoder(bytes.NewReader(raw))
	paras := make([]fields, 0)
	depth, index, tables, insert := 0, 0, 0, -1
	inBody := false
	for {
		offset := int(d.InputOffset())
		token, err := d.Token()
		if err == io.EOF && insert >= 0 {
			return paras, tables, insert, nil
		}
		if err != nil {
			return nil, 0, 0, err
		}
		switch t := token.(type) {
		case xml.StartElement:
			depth++
			if depth == 1 && t.Name != (xml.Name{Space: wordNS, Local: "document"}) {
				return nil, 0, 0, legacyRequired()
			}
			if depth == 2 && t.Name == (xml.Name{Space: wordNS, Local: "body"}) {
				inBody = true
			}
			if depth != 3 || !inBody || t.Name.Space != wordNS {
				continue
			}
			switch t.Name.Local {
			case "sectPr":
				insert = offset
				continue
			case "p":
				var p wordParagraph
				if err := d.DecodeElement(&p, &t); err != nil {
					return nil, 0, 0, err
				}
				style := wordStyle(p.Style)
				if len(paras) < budget && (p.Text != "" || strings.HasPrefix(style, "Heading")) {
					paras = append(paras, fields{"i": index, "style": style, "text": limitRunes(p.Text, 2000)})
				}
			case "tbl":
				tables++
				if len(paras) < budget {
					var table wordTable
					if err := d.DecodeElement(&table, &t); err != nil {
						return nil, 0, 0, err
					}
					cells := make([][]string, min(50, len(table.Rows)))
					cols := 0
					for i, row := range table.Rows {
						cols = max(cols, len(row.Cells))
						if i >= len(cells) {
							continue
						}
						cells[i] = make([]string, len(row.Cells))
						for j, cell := range row.Cells {
							lines := make([]string, len(cell.Paragraphs))
							for k, p := range cell.Paragraphs {
								lines[k] = p.Text
							}
							cells[i][j] = limitRunes(strings.Join(lines, "\n"), 500)
						}
					}
					paras = append(paras, fields{"i": index, "table": fmt.Sprintf("Table%d", tables), "rows": len(table.Rows), "cols": cols, "cells": cells})
				} else if err := d.Skip(); err != nil {
					return nil, 0, 0, err
				}
			default:
				return nil, 0, 0, legacyRequired()
			}
			index++
			depth--
		case xml.EndElement:
			if depth == 2 && inBody {
				inBody = false
				if insert < 0 && !bytes.HasSuffix(raw[:offset], []byte("/>")) {
					insert = offset
				}
			}
			depth--
		}
	}
}
