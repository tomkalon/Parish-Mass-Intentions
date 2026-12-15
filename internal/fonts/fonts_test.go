package fonts

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"unicode/utf16"
)

type nameRecord struct {
	platform, encoding, language, id uint16
	text                             string
}

type fontSpec struct {
	family      string
	names       []nameRecord
	weight      uint16
	fsType      uint16
	fsSelection uint16
	runes       string
	rangeOffset bool
	skipTable   string
	version     uint32
}

func buildFont(spec fontSpec) []byte {
	if spec.version == 0 {
		spec.version = 0x00010000
	}
	if spec.weight == 0 {
		spec.weight = 400
	}
	if spec.runes == "" {
		spec.runes = RequiredRunes + "abc"
	}
	names := spec.names
	if names == nil {
		names = []nameRecord{{platform: 3, encoding: 1, language: 0x0409, id: 1, text: spec.family}}
	}

	os2 := make([]byte, 96)
	binary.BigEndian.PutUint16(os2[4:], spec.weight)
	binary.BigEndian.PutUint16(os2[8:], spec.fsType)
	binary.BigEndian.PutUint16(os2[62:], spec.fsSelection)

	tables := map[string][]byte{
		"head": make([]byte, 54),
		"hhea": make([]byte, 36),
		"maxp": make([]byte, 6),
		"hmtx": make([]byte, 4),
		"post": make([]byte, 32),
		"loca": make([]byte, 4),
		"glyf": make([]byte, 4),
		"OS/2": os2,
		"name": buildName(names),
		"cmap": buildCmap(spec.runes, spec.rangeOffset),
	}
	delete(tables, spec.skipTable)

	tags := make([]string, 0, len(tables))
	for tag := range tables {
		tags = append(tags, tag)
	}
	slices.Sort(tags)

	var out bytes.Buffer
	header := make([]byte, 12)
	binary.BigEndian.PutUint32(header, spec.version)
	binary.BigEndian.PutUint16(header[4:], uint16(len(tags)))
	out.Write(header)

	offset := 12 + 16*len(tags)
	var body bytes.Buffer
	for _, tag := range tags {
		rec := make([]byte, 16)
		copy(rec, tag)
		binary.BigEndian.PutUint32(rec[8:], uint32(offset+body.Len()))
		binary.BigEndian.PutUint32(rec[12:], uint32(len(tables[tag])))
		out.Write(rec)
		body.Write(tables[tag])
	}
	out.Write(body.Bytes())

	return out.Bytes()
}

func buildName(records []nameRecord) []byte {
	var storage bytes.Buffer
	head := make([]byte, 6+12*len(records))
	binary.BigEndian.PutUint16(head[2:], uint16(len(records)))
	binary.BigEndian.PutUint16(head[4:], uint16(len(head)))
	for i, r := range records {
		var raw []byte
		if r.platform == 1 {
			raw = []byte(r.text)
		} else {
			for _, u := range utf16.Encode([]rune(r.text)) {
				raw = binary.BigEndian.AppendUint16(raw, u)
			}
		}
		rec := head[6+12*i:]
		binary.BigEndian.PutUint16(rec, r.platform)
		binary.BigEndian.PutUint16(rec[2:], r.encoding)
		binary.BigEndian.PutUint16(rec[4:], r.language)
		binary.BigEndian.PutUint16(rec[6:], r.id)
		binary.BigEndian.PutUint16(rec[8:], uint16(len(raw)))
		binary.BigEndian.PutUint16(rec[10:], uint16(storage.Len()))
		storage.Write(raw)
	}

	return append(head, storage.Bytes()...)
}

func buildCmap(runes string, rangeOffset bool) []byte {
	codes := []uint16{}
	for _, r := range runes {
		codes = append(codes, uint16(r))
	}
	slices.Sort(codes)
	codes = slices.Compact(codes)
	codes = append(codes, 0xffff)

	segments := len(codes)
	var sub []byte
	u16 := func(v uint16) { sub = binary.BigEndian.AppendUint16(sub, v) }
	u16(4)
	u16(0)
	u16(0)
	u16(uint16(2 * segments))
	u16(0)
	u16(0)
	u16(0)
	for _, c := range codes {
		u16(c)
	}
	u16(0)
	for _, c := range codes {
		u16(c)
	}
	for i, c := range codes {
		switch {
		case c == 0xffff:
			u16(1)
		case rangeOffset:
			u16(0)
		default:
			u16(uint16(i+1) - c)
		}
	}
	for _, c := range codes {
		if !rangeOffset || c == 0xffff {
			u16(0)
			continue
		}
		u16(uint16(2 * segments))
	}
	if rangeOffset {
		for i := range codes[:len(codes)-1] {
			u16(uint16(i + 1))
		}
	}
	binary.BigEndian.PutUint16(sub[2:], uint16(len(sub)))

	head := make([]byte, 12)
	binary.BigEndian.PutUint16(head[2:], 1)
	binary.BigEndian.PutUint16(head[4:], 3)
	binary.BigEndian.PutUint16(head[6:], 1)
	binary.BigEndian.PutUint32(head[8:], 12)

	return append(head, sub...)
}

func writeFont(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestScanFindsBundledLiberationSerif(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"LiberationSerif-Regular.ttf", "LiberationSerif-Bold.ttf", "LiberationSerif-Italic.ttf"} {
		data, err := os.ReadFile(filepath.Join("..", "web", "fonts", name))
		if err != nil {
			t.Fatal(err)
		}
		writeFont(t, dir, name, data)
	}

	families := Scan(dir)
	if len(families) != 1 {
		t.Fatalf("families = %+v, want one", families)
	}
	got := families[0]
	want := Family{
		Name:    "Liberation Serif",
		Regular: filepath.Join(dir, "LiberationSerif-Regular.ttf"),
		Bold:    filepath.Join(dir, "LiberationSerif-Bold.ttf"),
		Italic:  filepath.Join(dir, "LiberationSerif-Italic.ttf"),
	}
	if got != want {
		t.Fatalf("family = %+v, want %+v", got, want)
	}

	faces, err := got.Load()
	if err != nil {
		t.Fatal(err)
	}
	if len(faces.Regular) == 0 || bytes.Equal(faces.Regular, faces.Bold) || bytes.Equal(faces.Regular, faces.Italic) {
		t.Fatal("Load did not return three different faces")
	}
}

func TestScanGroupsStylesOfAFamily(t *testing.T) {
	dir := t.TempDir()
	writeFont(t, dir, "light.ttf", buildFont(fontSpec{family: "Parish", weight: 300}))
	writeFont(t, dir, "regular.ttf", buildFont(fontSpec{family: "Parish", weight: 400}))
	writeFont(t, dir, "semibold.ttf", buildFont(fontSpec{family: "Parish", weight: 600}))
	writeFont(t, dir, "bold.ttf", buildFont(fontSpec{family: "Parish", weight: 700, fsSelection: 0x20}))
	writeFont(t, dir, "black.ttf", buildFont(fontSpec{family: "Parish", weight: 900}))
	writeFont(t, dir, "sub/italic.TTF", buildFont(fontSpec{family: "Parish", weight: 400, fsSelection: 0x01}))
	writeFont(t, dir, "bolditalic.ttf", buildFont(fontSpec{family: "Parish", weight: 700, fsSelection: 0x21}))

	got := Scan(dir)
	want := []Family{{
		Name:    "Parish",
		Regular: filepath.Join(dir, "regular.ttf"),
		Bold:    filepath.Join(dir, "bold.ttf"),
		Italic:  filepath.Join(dir, "sub", "italic.TTF"),
	}}
	if !slices.Equal(got, want) {
		t.Fatalf("Scan = %+v, want %+v", got, want)
	}
}

func TestScanFallsBackToRegularForMissingStyles(t *testing.T) {
	dir := t.TempDir()
	regular := writeFont(t, dir, "only.ttf", buildFont(fontSpec{family: "Single"}))

	got := Scan(dir)
	want := []Family{{Name: "Single", Regular: regular, Bold: regular, Italic: regular}}
	if !slices.Equal(got, want) {
		t.Fatalf("Scan = %+v, want %+v", got, want)
	}
}

func TestScanSkipsFamiliesWithoutRegularWeight(t *testing.T) {
	dir := t.TempDir()
	writeFont(t, dir, "bold.ttf", buildFont(fontSpec{family: "OnlyBold", weight: 700, fsSelection: 0x20}))
	writeFont(t, dir, "italic.ttf", buildFont(fontSpec{family: "OnlyItalic", fsSelection: 0x01}))

	if got := Scan(dir); len(got) != 0 {
		t.Fatalf("Scan = %+v, want none", got)
	}
}

func TestScanSkipsUnusableFonts(t *testing.T) {
	dir := t.TempDir()
	writeFont(t, dir, "good.ttf", buildFont(fontSpec{family: "Good"}))
	writeFont(t, dir, "restricted.ttf", buildFont(fontSpec{family: "Restricted", fsType: 0x0002}))
	writeFont(t, dir, "bitmap.ttf", buildFont(fontSpec{family: "Bitmap", fsType: 0x0200}))
	writeFont(t, dir, "english.ttf", buildFont(fontSpec{family: "English", runes: "abcdefgh"}))
	writeFont(t, dir, "cff.ttf", buildFont(fontSpec{family: "Cff", version: 0x4f54544f}))
	writeFont(t, dir, "noglyf.ttf", buildFont(fontSpec{family: "NoGlyf", skipTable: "glyf"}))
	writeFont(t, dir, "noname.ttf", buildFont(fontSpec{family: "NoName", skipTable: "name"}))
	writeFont(t, dir, "short.ttf", []byte{0, 1, 0, 0, 0, 9})
	writeFont(t, dir, "empty.ttf", nil)
	writeFont(t, dir, "other.otf", buildFont(fontSpec{family: "Otf"}))
	writeFont(t, dir, "collection.ttc", buildFont(fontSpec{family: "Ttc"}))
	writeFont(t, dir, "readme.txt", []byte("hello"))

	got := Scan(dir, filepath.Join(dir, "missing"))
	if len(got) != 1 || got[0].Name != "Good" {
		t.Fatalf("Scan = %+v, want only Good", got)
	}
}

func TestEditableEmbeddingIsAllowed(t *testing.T) {
	dir := t.TempDir()
	writeFont(t, dir, "editable.ttf", buildFont(fontSpec{family: "Editable", fsType: 0x0008}))
	writeFont(t, dir, "preview.ttf", buildFont(fontSpec{family: "Preview", fsType: 0x0004}))

	if got := Scan(dir); len(got) != 2 {
		t.Fatalf("Scan = %+v, want both fonts", got)
	}
}

func TestFamilyNamePreference(t *testing.T) {
	tests := []struct {
		name  string
		names []nameRecord
		want  string
	}{
		{
			name: "typographic family wins over legacy family",
			names: []nameRecord{
				{platform: 3, encoding: 1, language: 0x0409, id: 1, text: "Parish Semibold"},
				{platform: 3, encoding: 1, language: 0x0409, id: 16, text: "Parish"},
			},
			want: "Parish",
		},
		{
			name: "english windows name wins over other languages",
			names: []nameRecord{
				{platform: 3, encoding: 1, language: 0x0415, id: 1, text: "Parafia"},
				{platform: 3, encoding: 1, language: 0x0409, id: 1, text: "Parish"},
			},
			want: "Parish",
		},
		{
			name:  "mac roman name is used when nothing else exists",
			names: []nameRecord{{platform: 1, encoding: 0, id: 1, text: "Old Mac"}},
			want:  "Old Mac",
		},
		{
			name:  "unicode platform name with polish letters",
			names: []nameRecord{{platform: 0, encoding: 3, id: 1, text: "Łódź Serif"}},
			want:  "Łódź Serif",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := inspect(bytes.NewReader(buildFont(fontSpec{names: tt.names})))
			if err != nil {
				t.Fatal(err)
			}
			if f.family != tt.want {
				t.Fatalf("family = %q, want %q", f.family, tt.want)
			}
		})
	}
}

func TestInspectReadsCmapWithGlyphArray(t *testing.T) {
	f, err := inspect(bytes.NewReader(buildFont(fontSpec{family: "Indexed", rangeOffset: true})))
	if err != nil {
		t.Fatalf("inspect: %v", err)
	}
	if f.family != "Indexed" {
		t.Fatalf("family = %q", f.family)
	}

	_, err = inspect(bytes.NewReader(buildFont(fontSpec{family: "Indexed", rangeOffset: true, runes: "ąćę"})))
	if err == nil {
		t.Fatal("font without ł accepted")
	}
}

func TestCatalogScansOnceAndFinds(t *testing.T) {
	dir := t.TempDir()
	writeFont(t, dir, "a.ttf", buildFont(fontSpec{family: "Beta"}))
	writeFont(t, dir, "b.ttf", buildFont(fontSpec{family: "alpha"}))

	catalog := NewCatalog(dir)
	names := func() []string {
		var list []string
		for _, f := range catalog.Families() {
			list = append(list, f.Name)
		}
		return list
	}
	if got := names(); !slices.Equal(got, []string{"alpha", "Beta"}) {
		t.Fatalf("families = %v", got)
	}

	writeFont(t, dir, "c.ttf", buildFont(fontSpec{family: "Gamma"}))
	if got := names(); len(got) != 2 {
		t.Fatalf("catalog scanned again: %v", got)
	}

	if f, ok := catalog.Find("Beta"); !ok || f.Regular != filepath.Join(dir, "a.ttf") {
		t.Fatalf("Find(Beta) = %+v, %v", f, ok)
	}
	if _, ok := catalog.Find("Gamma"); ok {
		t.Fatal("Find(Gamma) found a font added after the scan")
	}

	var empty *Catalog
	if empty.Families() != nil {
		t.Fatal("nil catalog has families")
	}
	if _, ok := empty.Find("Beta"); ok {
		t.Fatal("nil catalog found a font")
	}
}

func TestLoadReportsMissingFile(t *testing.T) {
	_, err := Family{Name: "Gone", Regular: filepath.Join(t.TempDir(), "gone.ttf")}.Load()
	if err == nil {
		t.Fatal("Load of a missing file succeeded")
	}
}

func TestSystemDirsAreAbsolute(t *testing.T) {
	dirs := SystemDirs()
	if len(dirs) == 0 {
		t.Fatal("no system font directories")
	}
	for _, dir := range dirs {
		if !filepath.IsAbs(dir) {
			t.Fatalf("%q is not absolute", dir)
		}
	}
}
