package platform

import (
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"github.com/go-text/typesetting/font/opentype/tables"
	"golang.org/x/sys/windows/registry"
)

const fontsKey = `SOFTWARE\Microsoft\Windows NT\CurrentVersion\Fonts`

func InstalledFonts() []FontFace {
	dir := filepath.Join(os.Getenv("WINDIR"), "Fonts")
	seen := map[string]bool{}
	var out []FontFace
	for _, root := range []registry.Key{registry.LOCAL_MACHINE, registry.CURRENT_USER} {
		k, err := registry.OpenKey(root, fontsKey, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		names, _ := k.ReadValueNames(0)
		for _, n := range names {
			path, _, err := k.GetStringValue(n)
			if err != nil {
				continue
			}
			if !filepath.IsAbs(path) {
				path = filepath.Join(dir, path)
			}
			ext := strings.ToLower(filepath.Ext(path))
			if seen[path] || !slices.Contains([]string{".ttf", ".otf", ".ttc", ".otc"}, ext) {
				continue
			}
			seen[path] = true
			out = append(out, describeFont(path)...)
		}
		k.Close()
	}
	return out
}

func describeFont(path string) []FontFace {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	lds, err := ot.NewLoaders(f)
	if err != nil {
		return nil
	}
	var out []FontFace
	for _, ld := range lds {
		d, _ := font.Describe(ld, nil)
		if d.Family == "" {
			continue
		}
		mono := false
		if raw, err := ld.RawTable(ot.MustNewTag("post")); err == nil {
			if p, _, err := tables.ParsePost(raw); err == nil {
				mono = p.IsFixedPitch != 0
			}
		}
		out = append(out, FontFace{Family: d.Family, Path: path, Mono: mono})
	}
	return out
}
