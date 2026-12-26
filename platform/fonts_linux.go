package platform

import (
	"unsafe"

	"github.com/ebitengine/purego"
)

const fcMono = 90

type fcFontSet struct {
	nfont, sfont int32
	fonts        unsafe.Pointer
}

func InstalledFonts() []FontFace {
	lib, err := purego.Dlopen("libfontconfig.so.1", purego.RTLD_NOW|purego.RTLD_GLOBAL)
	if err != nil {
		return nil
	}
	defer purego.Dlclose(lib)
	var (
		patternCreate    func() unsafe.Pointer
		patternDestroy   func(unsafe.Pointer)
		objectSetCreate  func() unsafe.Pointer
		objectSetAdd     func(unsafe.Pointer, string) int32
		objectSetDestroy func(unsafe.Pointer)
		fontList         func(unsafe.Pointer, unsafe.Pointer, unsafe.Pointer) unsafe.Pointer
		fontSetDestroy   func(unsafe.Pointer)
		getString        func(unsafe.Pointer, string, int32, *unsafe.Pointer) int32
		getInteger       func(unsafe.Pointer, string, int32, *int32) int32
	)
	purego.RegisterLibFunc(&patternCreate, lib, "FcPatternCreate")
	purego.RegisterLibFunc(&patternDestroy, lib, "FcPatternDestroy")
	purego.RegisterLibFunc(&objectSetCreate, lib, "FcObjectSetCreate")
	purego.RegisterLibFunc(&objectSetAdd, lib, "FcObjectSetAdd")
	purego.RegisterLibFunc(&objectSetDestroy, lib, "FcObjectSetDestroy")
	purego.RegisterLibFunc(&fontList, lib, "FcFontList")
	purego.RegisterLibFunc(&fontSetDestroy, lib, "FcFontSetDestroy")
	purego.RegisterLibFunc(&getString, lib, "FcPatternGetString")
	purego.RegisterLibFunc(&getInteger, lib, "FcPatternGetInteger")

	pat := patternCreate()
	defer patternDestroy(pat)
	objs := objectSetCreate()
	defer objectSetDestroy(objs)
	for _, o := range []string{"family", "file", "spacing"} {
		objectSetAdd(objs, o)
	}
	set := (*fcFontSet)(fontList(nil, pat, objs))
	if set == nil {
		return nil
	}
	defer fontSetDestroy(unsafe.Pointer(set))
	var out []FontFace
	for _, p := range unsafe.Slice((*unsafe.Pointer)(set.fonts), set.nfont) {
		var family, file unsafe.Pointer
		if getString(p, "family", 0, &family) != 0 || getString(p, "file", 0, &file) != 0 {
			continue
		}
		var spacing int32
		mono := getInteger(p, "spacing", 0, &spacing) == 0 && spacing >= fcMono
		out = append(out, FontFace{Family: goString(family), Path: goString(file), Mono: mono})
	}
	return out
}

func goString(p unsafe.Pointer) string {
	n := 0
	for *(*byte)(unsafe.Add(p, n)) != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(p), n))
}
