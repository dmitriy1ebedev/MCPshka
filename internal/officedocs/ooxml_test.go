package officedocs

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func officeFixture(t *testing.T, name string, parts map[string]string) string {
	t.Helper()
	filename := filepath.Join(t.TempDir(), name)
	f, err := os.Create(filename)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var contentTypes string
	var mainPart, kind string
	if strings.HasSuffix(name, ".docx") {
		mainPart, kind = "word/document.xml", "wordprocessingml.document"
	} else {
		mainPart, kind = "xl/workbook.xml", "spreadsheetml.sheet"
		contentTypes = "<Override PartName='/xl/worksheets/odd.xml' ContentType='application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml'/>" +
			"<Override PartName='/xl/worksheets/empty.xml' ContentType='application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml'/>" +
			"<Override PartName='/xl/strings.xml' ContentType='application/vnd.openxmlformats-officedocument.spreadsheetml.sharedStrings+xml'/>"
	}
	parts["[Content_Types].xml"] = "<Types xmlns='http://schemas.openxmlformats.org/package/2006/content-types'>" +
		"<Default Extension='rels' ContentType='application/vnd.openxmlformats-package.relationships+xml'/>" +
		"<Default Extension='xml' ContentType='application/xml'/>" +
		"<Override PartName='/" + mainPart + "' ContentType='application/vnd.openxmlformats-officedocument." + kind +
		".main+xml'/>" + contentTypes + "</Types>"
	parts["_rels/.rels"] = "<Relationships xmlns='http://schemas.openxmlformats.org/package/2006/relationships'>" +
		"<Relationship Id='rId1' Type='" + relNS + "/officeDocument' Target='" + mainPart + "'/></Relationships>"
	z := zip.NewWriter(f)
	for name, content := range parts {
		entry, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	return filename
}

func jsonResult(t *testing.T, sp Spec) fields {
	t.Helper()
	var out bytes.Buffer
	if err := runNative(context.Background(), sp, &out); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	var result fields
	if err := json.Unmarshal(out.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if result["schema"] != "mcpshka.doc/v1" || result["trust"] != "UNTRUSTED" || result["state"] != "done" {
		t.Fatalf("unexpected result: %v", result)
	}
	return result
}

func TestNativeDOCXAppend(t *testing.T) {
	doc := officeFixture(t, "input.docx", map[string]string{
		"word/document.xml": "<w:document xmlns:w='" + wordNS + "'><w:body>" +
			"<w:p><w:pPr><w:pStyle w:val='Heading1'/></w:pPr><w:r><w:t>Начало</w:t></w:r></w:p>" +
			"<w:tbl><w:tr><w:tc><w:p><w:r><w:t>Таблица</w:t></w:r></w:p></w:tc></w:tr></w:tbl>" +
			"<w:sectPr/></w:body></w:document>",
		"custom.xml": "<custom/>",
	})
	original, err := os.ReadFile(doc)
	if err != nil {
		t.Fatal(err)
	}
	sp := spec("edit")
	sp.Path, sp.Output = doc, filepath.Join(t.TempDir(), "output.docx")
	sp.Ops = []fields{{"op": "paragraph", "text": "A & B\tC\nД"}}
	res := jsonResult(t, sp)
	text := res["text"].(fields)
	paras := text["paragraphs"].([]any)
	if res["kind"] != "writer" || text["tables"] != float64(1) || len(paras) != 3 ||
		paras[0].(fields)["style"] != "Heading 1" || paras[1].(fields)["table"] != "Table1" ||
		paras[2].(fields)["text"] != "A & B\tC\nД" {
		t.Fatalf("unexpected paragraphs: %v", text)
	}
	got, err := os.ReadFile(doc)
	if err != nil || !bytes.Equal(got, original) {
		t.Fatal("source document changed")
	}
	z, err := zip.OpenReader(sp.Output)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	custom, err := z.Open("custom.xml")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := boundedRead(custom)
	custom.Close()
	if err != nil || string(raw) != "<custom/>" {
		t.Fatalf("unrelated package part changed: %q, %v", raw, err)
	}
	hash, size, err := fileDigest(sp.Output)
	output := res["output"].(fields)
	if err != nil || output["path"] != sp.Output || output["sha256"] != hash || output["size"] != float64(size) {
		t.Fatalf("invalid output metadata: %v, %v", output, err)
	}
	sp = spec("inspect")
	sp.Path = output["path"].(string)
	jsonResult(t, sp)
}

func TestNativeXLSXInspect(t *testing.T) {
	book := officeFixture(t, "input.xlsx", map[string]string{
		"xl/workbook.xml": "<workbook xmlns='" + sheetNS + "' xmlns:r='" + relNS + "'><sheets>" +
			"<sheet name='Лист 1' sheetId='1' r:id='r1'/><sheet name='Other' sheetId='2' r:id='r2'/></sheets></workbook>",
		"xl/_rels/workbook.xml.rels": "<Relationships xmlns='http://schemas.openxmlformats.org/package/2006/relationships'>" +
			"<Relationship Id='r1' Target='worksheets/odd.xml' Type='" + relNS + "/worksheet'/>" +
			"<Relationship Id='r2' Target='/xl/worksheets/empty.xml' Type='" + relNS + "/worksheet'/>" +
			"<Relationship Id='r3' Target='strings.xml' Type='" + relNS + "/sharedStrings'/></Relationships>",
		"xl/strings.xml": "<sst xmlns='" + sheetNS + "'><si><r><t>число</t></r><r><t>!</t></r></si></sst>",
		"xl/worksheets/odd.xml": "<worksheet xmlns='" + sheetNS + "'><sheetData>" +
			"<row r='1'><c r='A1' t='s'><v>0</v></c><c r='B1'><f>2+3</f><v>5</v></c></row>" +
			"<row r='60'><c r='D60' t='inlineStr'><is><t>last</t></is></c></row></sheetData></worksheet>",
		"xl/worksheets/empty.xml": "<worksheet xmlns='" + sheetNS + "'><sheetData/></worksheet>",
	})
	sp := spec("inspect")
	sp.Path, sp.Sheet, sp.Range, sp.MaxCells = book, "Лист 1", "A1:B1", 2
	res := jsonResult(t, sp)
	sheets := res["sheets"].([]any)
	first, other := sheets[0].(fields), sheets[1].(fields)
	cells := first["cells"].([]any)
	if res["kind"] != "calc" || first["used"] != "A1:D60" || first["truncated"] != true ||
		len(cells) != 2 || cells[0].(fields)["v"] != "число!" || cells[1].(fields)["v"] != float64(5) ||
		cells[1].(fields)["f"] != "=2+3" || other["cells"] != nil {
		t.Fatalf("unexpected sheets: %v", sheets)
	}
}

func TestNativeFailureEnvelope(t *testing.T) {
	sp := spec("inspect")
	sp.Path = "sample.odt"
	var out bytes.Buffer
	if err := runNative(context.Background(), sp, &out); !errors.Is(err, errLegacy) || !strings.Contains(out.String(), "\"state\":\"failed\"") {
		t.Fatalf("unexpected failure: %v, %s", err, out.String())
	}
	out.Reset()
	called := false
	legacy := func(_ context.Context, got Spec, _ []byte, w io.Writer) error {
		called = got.Path == sp.Path
		_, err := w.Write([]byte("{\"state\":\"done\",\"via\":\"uno\"}\n"))
		return err
	}
	if err := runAuto(context.Background(), sp, nil, &out, legacy); err != nil || !called || strings.Contains(out.String(), "failed") {
		t.Fatalf("refused native run did not fall back to UNO alone: %v %q", err, out.String())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out.Reset()
	if err := runNative(ctx, sp, &out); !errors.Is(err, context.Canceled) {
		t.Fatalf("unexpected cancellation: %v", err)
	}
}
