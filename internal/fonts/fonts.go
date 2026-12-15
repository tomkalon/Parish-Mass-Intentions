package fonts

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"unicode/utf16"
)

const RequiredRunes = "ąćęłńóśźżĄĆĘŁŃÓŚŹŻ–—·"

var requiredTables = []string{"head", "hhea", "maxp", "hmtx", "cmap", "name", "OS/2", "post", "loca", "glyf"}

type Family struct {
	Name    string
	Regular string
	Bold    string
	Italic  string
}

type Faces struct {
	Regular []byte
	Bold    []byte
	Italic  []byte
}

func (f Family) Load() (Faces, error) {
	read := map[string][]byte{}
	load := func(path string) ([]byte, error) {
		if data, ok := read[path]; ok {
			return data, nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		read[path] = data
		return data, nil
	}

	var faces Faces
	var err error
	if faces.Regular, err = load(f.Regular); err != nil {
		return Faces{}, err
	}
	if faces.Bold, err = load(f.Bold); err != nil {
		return Faces{}, err
	}
	if faces.Italic, err = load(f.Italic); err != nil {
		return Faces{}, err
	}

	return faces, nil
}

func SystemDirs() []string {
	home, _ := os.UserHomeDir()

	switch runtime.GOOS {
	case "windows":
		dirs := []string{filepath.Join(cmp.Or(os.Getenv("WINDIR"), `C:\Windows`), "Fonts")}
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			dirs = append(dirs, filepath.Join(local, "Microsoft", "Windows", "Fonts"))
		}
		return dirs
	case "darwin":
		return []string{"/System/Library/Fonts", "/Library/Fonts", filepath.Join(home, "Library", "Fonts")}
	default:
		return []string{"/usr/share/fonts", "/usr/local/share/fonts", filepath.Join(home, ".local", "share", "fonts"), filepath.Join(home, ".fonts")}
	}
}

type Catalog struct {
	dirs     []string
	once     sync.Once
	families []Family
}

func NewCatalog(dirs ...string) *Catalog {
	return &Catalog{dirs: dirs}
}

func (c *Catalog) Families() []Family {
	if c == nil {
		return nil
	}
	c.once.Do(func() {
		c.families = Scan(c.dirs...)
	})

	return c.families
}

func (c *Catalog) Find(name string) (Family, bool) {
	for _, f := range c.Families() {
		if f.Name == name {
			return f, true
		}
	}

	return Family{}, false
}

type face struct {
	path   string
	family string
	weight int
	italic bool
}

func Scan(dirs ...string) []Family {
	var faces []face
	for _, dir := range dirs {
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if d != nil && d.IsDir() && path != dir {
					return fs.SkipDir
				}
				return nil
			}
			if d.IsDir() || !strings.EqualFold(filepath.Ext(path), ".ttf") {
				return nil
			}
			if f, err := inspectFile(path); err == nil {
				faces = append(faces, f)
			}
			return nil
		})
	}

	return group(faces)
}

func group(faces []face) []Family {
	byName := map[string][]face{}
	var names []string
	for _, f := range faces {
		key := strings.ToLower(f.family)
		if _, ok := byName[key]; !ok {
			names = append(names, key)
		}
		byName[key] = append(byName[key], f)
	}

	var families []Family
	for _, key := range names {
		if family, ok := pick(byName[key]); ok {
			families = append(families, family)
		}
	}
	slices.SortFunc(families, func(a, b Family) int {
		return cmp.Or(cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.Name, b.Name))
	})

	return families
}

func pick(faces []face) (Family, bool) {
	closest := func(target int, keep func(face) bool) (face, bool) {
		var best face
		found := false
		for _, f := range faces {
			if !keep(f) {
				continue
			}
			if !found || distance(f.weight, target) < distance(best.weight, target) {
				best, found = f, true
			}
		}
		return best, found
	}

	regular, ok := closest(400, func(f face) bool { return !f.italic && f.weight < 600 })
	if !ok {
		return Family{}, false
	}
	family := Family{Name: regular.family, Regular: regular.path, Bold: regular.path, Italic: regular.path}
	if bold, ok := closest(700, func(f face) bool { return !f.italic && f.weight >= 600 && f.weight > regular.weight }); ok {
		family.Bold = bold.path
	}
	if italic, ok := closest(regular.weight, func(f face) bool { return f.italic && f.weight < 600 }); ok {
		family.Italic = italic.path
	}

	return family, true
}

func distance(a, b int) int {
	if a > b {
		return a - b
	}

	return b - a
}

var (
	errFormat     = errors.New("not a TrueType font")
	errRestricted = errors.New("font license does not allow embedding")
	errGlyphs     = errors.New("font lacks Polish letters")
)

type table struct {
	offset uint32
	length uint32
}

type fontFile struct {
	r      io.ReaderAt
	tables map[string]table
}

func inspectFile(path string) (face, error) {
	file, err := os.Open(path)
	if err != nil {
		return face{}, err
	}
	defer func() { _ = file.Close() }()

	f, err := inspect(file)
	if err != nil {
		return face{}, fmt.Errorf("%s: %w", path, err)
	}
	f.path = path

	return f, nil
}

func inspect(r io.ReaderAt) (face, error) {
	header := make([]byte, 12)
	if _, err := r.ReadAt(header, 0); err != nil {
		return face{}, errFormat
	}
	if binary.BigEndian.Uint32(header) != 0x00010000 {
		return face{}, errFormat
	}

	count := int(binary.BigEndian.Uint16(header[4:]))
	records := make([]byte, 16*count)
	if _, err := r.ReadAt(records, 12); err != nil {
		return face{}, errFormat
	}
	file := fontFile{r: r, tables: map[string]table{}}
	for i := range count {
		rec := records[16*i:]
		file.tables[string(rec[:4])] = table{offset: binary.BigEndian.Uint32(rec[8:]), length: binary.BigEndian.Uint32(rec[12:])}
	}
	for _, tag := range requiredTables {
		if _, ok := file.tables[tag]; !ok {
			return face{}, errFormat
		}
	}

	os2, err := file.read("OS/2")
	if err != nil || len(os2) < 64 {
		return face{}, errFormat
	}
	fsType := binary.BigEndian.Uint16(os2[8:])
	if fsType&0x000f == 0x0002 || fsType&0x0200 != 0 {
		return face{}, errRestricted
	}
	fsSelection := binary.BigEndian.Uint16(os2[62:])
	weight := int(binary.BigEndian.Uint16(os2[4:]))
	if fsSelection&0x20 != 0 && weight < 600 {
		weight = 700
	}

	family, err := file.familyName()
	if err != nil {
		return face{}, err
	}

	cmap, err := file.read("cmap")
	if err != nil {
		return face{}, errFormat
	}
	if !coversAll(cmap, RequiredRunes) {
		return face{}, errGlyphs
	}

	return face{family: family, weight: weight, italic: fsSelection&0x0201 != 0}, nil
}

func (f fontFile) read(tag string) ([]byte, error) {
	t := f.tables[tag]
	if t.length > 16<<20 {
		return nil, errFormat
	}
	data := make([]byte, t.length)
	if _, err := f.r.ReadAt(data, int64(t.offset)); err != nil {
		return nil, errFormat
	}

	return data, nil
}

func (f fontFile) familyName() (string, error) {
	data, err := f.read("name")
	if err != nil || len(data) < 6 {
		return "", errFormat
	}

	count := int(binary.BigEndian.Uint16(data[2:]))
	storage := int(binary.BigEndian.Uint16(data[4:]))
	best := map[uint16]string{}
	bestRank := map[uint16]int{}
	for i := range count {
		rec := 6 + 12*i
		if rec+12 > len(data) {
			break
		}
		platform := binary.BigEndian.Uint16(data[rec:])
		encoding := binary.BigEndian.Uint16(data[rec+2:])
		language := binary.BigEndian.Uint16(data[rec+4:])
		id := binary.BigEndian.Uint16(data[rec+6:])
		length := int(binary.BigEndian.Uint16(data[rec+8:]))
		offset := storage + int(binary.BigEndian.Uint16(data[rec+10:]))
		if (id != 1 && id != 16) || offset+length > len(data) {
			continue
		}

		raw := data[offset : offset+length]
		var text string
		rank := 0
		switch {
		case platform == 3 && (encoding == 1 || encoding == 10):
			text = decodeUTF16(raw)
			rank = 2
			if language == 0x0409 {
				rank = 3
			}
		case platform == 0:
			text = decodeUTF16(raw)
			rank = 2
		case platform == 1 && encoding == 0:
			text = string(raw)
			rank = 1
		default:
			continue
		}
		text = strings.TrimSpace(text)
		if text != "" && rank > bestRank[id] {
			best[id], bestRank[id] = text, rank
		}
	}

	name := cmp.Or(best[16], best[1])
	if name == "" {
		return "", errFormat
	}

	return name, nil
}

func decodeUTF16(raw []byte) string {
	units := make([]uint16, len(raw)/2)
	for i := range units {
		units[i] = binary.BigEndian.Uint16(raw[2*i:])
	}

	return string(utf16.Decode(units))
}

func coversAll(cmap []byte, runes string) bool {
	sub := unicodeSubtable(cmap)
	if sub == nil {
		return false
	}
	for _, r := range runes {
		if glyph4(sub, r) == 0 {
			return false
		}
	}

	return true
}

func unicodeSubtable(cmap []byte) []byte {
	if len(cmap) < 4 {
		return nil
	}
	count := int(binary.BigEndian.Uint16(cmap[2:]))
	for i := range count {
		rec := 4 + 8*i
		if rec+8 > len(cmap) {
			return nil
		}
		platform := binary.BigEndian.Uint16(cmap[rec:])
		encoding := binary.BigEndian.Uint16(cmap[rec+2:])
		offset := int(binary.BigEndian.Uint32(cmap[rec+4:]))
		if platform != 3 || encoding != 1 || offset+4 > len(cmap) {
			continue
		}
		if binary.BigEndian.Uint16(cmap[offset:]) != 4 {
			return nil
		}
		length := int(binary.BigEndian.Uint16(cmap[offset+2:]))
		if offset+length > len(cmap) || length < 16 {
			return nil
		}
		return cmap[offset : offset+length]
	}

	return nil
}

func glyph4(sub []byte, r rune) uint16 {
	if r > 0xffff {
		return 0
	}
	c := uint16(r)
	segments := int(binary.BigEndian.Uint16(sub[6:])) / 2
	ends := 14
	starts := ends + 2*segments + 2
	deltas := starts + 2*segments
	ranges := deltas + 2*segments
	if ranges+2*segments > len(sub) {
		return 0
	}

	for i := range segments {
		end := binary.BigEndian.Uint16(sub[ends+2*i:])
		if c > end {
			continue
		}
		start := binary.BigEndian.Uint16(sub[starts+2*i:])
		if c < start {
			return 0
		}
		delta := binary.BigEndian.Uint16(sub[deltas+2*i:])
		rangeOffset := int(binary.BigEndian.Uint16(sub[ranges+2*i:]))
		if rangeOffset == 0 {
			return c + delta
		}
		at := ranges + 2*i + rangeOffset + 2*int(c-start)
		if at+2 > len(sub) {
			return 0
		}
		glyph := binary.BigEndian.Uint16(sub[at:])
		if glyph == 0 {
			return 0
		}
		return glyph + delta
	}

	return 0
}
